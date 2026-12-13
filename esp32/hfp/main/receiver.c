// Optional receiver channel on the Mac's existing classic Bluetooth link.
// GATTC and SPP callbacks run on Bluedroid's BTC task. Keep one write in flight.
#include <string.h>
#include "esp_gap_bt_api.h"
#include "esp_spp_api.h"
#include "esp_log.h"
#include "bridge.h"
#include "hid_keymap.h"

#define RECEIVER_CHANNEL 17
static const char *TAG = "receiver";
static const char hello[] = "MiRC/";
static bool battery_enabled;
static uint8_t battery = BATTERY_UNKNOWN;
static uint32_t channel;
static bool opened, active, busy, congested;
static size_t matched, pending;
static uint8_t buffer[4 * ESP_SPP_MAX_MTU];
static unsigned audio_frames, audio_dropped;
static uint8_t request[1 + HID_MAP_SIZE]; // RFCOMM length prefix + command
static size_t received;

static void close_receiver(void)
{
    active = false;
    opened = false;
    pending = matched = received = 0;
    busy = congested = false;
}

static void abort_receiver(void)
{
    close_receiver();
    esp_spp_disconnect(channel);
}

static void flush(void)
{
    if (!pending || busy || congested) return;
    // esp_spp_write copies the payload before returning.
    size_t n = pending > ESP_SPP_MAX_MTU ? ESP_SPP_MAX_MTU : pending;
    if (esp_spp_write(channel, n, buffer) != ESP_OK) {
        abort_receiver();
        return;
    }
    busy = true;
    pending -= n;
    memmove(buffer, buffer + n, pending);
}

// One length byte followed by the same messages as MiRC Relay over GATT.
bool receiver_send(uint8_t type, const uint8_t *data, uint8_t len)
{
    if (!active) return false;
    if (type == 2 && data[0]) audio_frames = audio_dropped = 0;
    if (type == 3) {
        audio_frames++;
        // Keep space for key reports and the end of speech during congestion.
        if (pending + 2 + len > sizeof(buffer) - 64) {
            audio_dropped++;
            return true;
        }
    }
    if (pending + 2 + len > sizeof(buffer)) {
        abort_receiver();
        return false;
    }
    buffer[pending++] = len + 1;
    buffer[pending++] = type;
    if (len) memcpy(buffer + pending, data, len);
    pending += len;
    // Batch up to four 7.5 ms reports. Control messages flush the tail.
    if (type != 3 || pending >= 4 * (60 + 2)) flush();
    if (type == 2 && !data[0]) {
        ESP_LOGI(TAG, "audio=%u dropped=%u pending=%u", audio_frames, audio_dropped, (unsigned)pending);
    }
    return active;
}

void receiver_battery(uint8_t level)
{
    battery = level;
    if (battery_enabled) receiver_send(BATTERY_MESSAGE, &battery, 1);
}

static void spp_event(esp_spp_cb_event_t event, esp_spp_cb_param_t *p)
{
    switch (event) {
    case ESP_SPP_INIT_EVT:
        if (p->init.status == ESP_SPP_SUCCESS) {
            esp_spp_start_srv(ESP_SPP_SEC_AUTHENTICATE | ESP_SPP_SEC_ENCRYPT,
                              ESP_SPP_ROLE_SLAVE, RECEIVER_CHANNEL, "MiRC Receiver");
        }
        break;
    case ESP_SPP_START_EVT:
        ESP_LOGI(TAG, "RFCOMM channel=%u status=%d", p->start.scn, p->start.status);
        break;
    case ESP_SPP_SRV_OPEN_EVT: {
        int count = 1;
        esp_bd_addr_t mac;
        if (opened || esp_bt_gap_get_bond_device_list(&count, &mac) != ESP_OK ||
            count != 1 || memcmp(p->srv_open.rem_bda, mac, sizeof(mac))) {
            esp_spp_disconnect(p->srv_open.handle);
            break;
        }
        channel = p->srv_open.handle;
        opened = true;
        break;
    }
    case ESP_SPP_DATA_IND_EVT:
        if (!opened || p->data_ind.handle != channel) break;
        for (int i = 0; i < p->data_ind.len; i++) {
            uint8_t byte = p->data_ind.data[i];
            if (active) {
                if (!received && byte != HID_MAP_SIZE) {
                    abort_receiver();
                    break;
                }
                request[received++] = byte;
                if (received == sizeof(request)) {
                    received = 0;
                    uint8_t result[] = {request[2], hid_keymap_write(request + 1)};
                    if (!receiver_send(HID_MAP_WRITE, result, sizeof(result))) break;
                }
                continue;
            }
            if (matched < sizeof(hello) - 1 && byte == hello[matched]) {
                matched++;
                continue;
            }
            if (matched != sizeof(hello) - 1 || (byte != '1' && byte != '2')) {
                abort_receiver();
                break;
            }
            send_keys((uint8_t[8]){0}); // Release HID before acknowledging takeover.
            active = true;
            if (!receiver_send(4, NULL, 0)) break;
            // Older receivers disconnect on unknown message types.
            battery_enabled = byte == '2';
            receiver_battery(battery);
            ESP_LOGI(TAG, "receiver active v%c", byte);
        }
        break;
    case ESP_SPP_WRITE_EVT:
        if (!opened || p->write.handle != channel) break;
        if (p->write.status != ESP_SPP_SUCCESS) {
            abort_receiver();
            break;
        }
        busy = false;
        congested = p->write.cong;
        flush();
        break;
    case ESP_SPP_CONG_EVT:
        if (!opened || p->cong.handle != channel) break;
        congested = p->cong.cong;
        flush();
        break;
    case ESP_SPP_CLOSE_EVT:
        if (opened && p->close.handle == channel) {
            close_receiver();
            ESP_LOGI(TAG, "HID restored");
        }
        break;
    default:
        break;
    }
}

void receiver_init(void)
{
    esp_spp_cfg_t config = {.mode = ESP_SPP_MODE_CB};
    ESP_ERROR_CHECK(esp_spp_register_callback(spp_event));
    ESP_ERROR_CHECK(esp_spp_enhanced_init(&config));
}
