/*
 * Custom GATT service next to HID, for MiRC Receiver.
 * One notify characteristic; each notification starts with a type byte:
 *   0x01 + 8 bytes   raw key report from the remote
 *   0x02 + 1 byte    voice key, 01 start / 00 end
 *   0x03 + N×60      N raw audio frames (status, H2, mSBC), as many as fit the ATT MTU (4 at MTU 247)
 *   0x04             keyboard takeover acknowledged over the notification path
 *   0x05 + id,status persistent HID mapping write result
 *   0x06 + 1 byte    remote battery percentage or 0xff if unavailable
 *
 * Audio is dropped when the stack has no buffer. Key and voice messages are queued and
 * resent before any further audio, so the receiver does not miss a key release or a voice end.
 */
#include <string.h>
#include "esp_log.h"
#include "host/ble_hs.h"
#include "nimble/nimble_port.h"
#include "hid.h"
#include "battery.h"
#include "hid_keymap.h"
#include "relay.h"

static const char *TAG = "mirc-relay";

/* E6A10001-7B3C-4F5E-9A1D-2C4B6E8F0A12 service, ...0002 data characteristic. */
static const ble_uuid128_t svc_uuid =
    BLE_UUID128_INIT(0x12, 0x0A, 0x8F, 0x6E, 0x4B, 0x2C, 0x1D, 0x9A, 0x5E, 0x4F, 0x3C, 0x7B, 0x01, 0x00, 0xA1, 0xE6);
static const ble_uuid128_t data_uuid =
    BLE_UUID128_INIT(0x12, 0x0A, 0x8F, 0x6E, 0x4B, 0x2C, 0x1D, 0x9A, 0x5E, 0x4F, 0x3C, 0x7B, 0x02, 0x00, 0xA1, 0xE6);

#define FRAME 60
#define MAX_FRAMES 4
#define MAX_PENDING 4

static uint16_t data_handle;
static uint16_t sub_conn = BLE_HS_CONN_HANDLE_NONE;
static bool receiver_keys;
static uint8_t batch[1 + MAX_FRAMES * FRAME];
static int batched;
static uint32_t sent_frames, dropped_frames;

/* Control messages not sent yet, oldest first. */
static uint8_t pending[MAX_PENDING][9];
static uint8_t pending_len[MAX_PENDING];
static int pending_n;
static struct ble_npl_callout retry_timer; /* runs in the host task, like everything else here */
static bool send(const uint8_t *p, int n);
static void send_control(const uint8_t *p, int n);

static int access(uint16_t conn, uint16_t attr, struct ble_gatt_access_ctxt *ctxt, void *arg)
{
    /* A saved CCCD can be restored before the receiver even starts. Only an
     * explicit write from the subscribed app should silence the HID keyboard. */
    if (ctxt->op != BLE_GATT_ACCESS_OP_WRITE_CHR || conn != sub_conn) return BLE_ATT_ERR_WRITE_NOT_PERMITTED;
    if (receiver_keys && OS_MBUF_PKTLEN(ctxt->om) == HID_MAP_SIZE) {
        struct ble_gap_conn_desc desc;
        if (ble_gap_conn_find(conn, &desc) != 0 || !desc.sec_state.bonded || !desc.sec_state.encrypted) {
            return BLE_ATT_ERR_INSUFFICIENT_AUTHEN;
        }
        uint8_t request[HID_MAP_SIZE];
        if (os_mbuf_copydata(ctxt->om, 0, sizeof(request), request) != 0 || request[0] != HID_MAP_WRITE) {
            return BLE_ATT_ERR_WRITE_NOT_PERMITTED;
        }
        uint8_t result[] = {HID_MAP_WRITE, request[1], hid_keymap_write(request)};
        send_control(result, sizeof(result));
        return 0;
    }
    uint8_t mode;
    if (OS_MBUF_PKTLEN(ctxt->om) != 1 || os_mbuf_copydata(ctxt->om, 0, 1, &mode) != 0 || mode != 1) {
        return BLE_ATT_ERR_INVALID_ATTR_VALUE_LEN;
    }
    const uint8_t ack = 0x04;
    if (!send(&ack, 1)) return BLE_ATT_ERR_INSUFFICIENT_RES;
    static const uint8_t released[8] = {0};
    hid_send_keys(released);
    receiver_keys = true;
    relay_battery(hid_battery_level());
    ESP_LOGI(TAG, "接收端接管按键");
    return 0;
}

static const struct ble_gatt_svc_def services[] = {
    {
        .type = BLE_GATT_SVC_TYPE_PRIMARY,
        .uuid = &svc_uuid.u,
        .characteristics = (struct ble_gatt_chr_def[]){
            {.uuid = &data_uuid.u, .access_cb = access, .val_handle = &data_handle,
             .flags = BLE_GATT_CHR_F_NOTIFY | BLE_GATT_CHR_F_NOTIFY_INDICATE_ENC |
                      BLE_GATT_CHR_F_WRITE | BLE_GATT_CHR_F_WRITE_ENC},
            {0},
        },
    },
    {0},
};

static bool send(const uint8_t *p, int n)
{
    uint16_t c = sub_conn;
    if (c == BLE_HS_CONN_HANDLE_NONE) return false;
    struct os_mbuf *om = ble_hs_mbuf_from_flat(p, n);
    if (om == NULL) return false;
    return ble_gatts_notify_custom(c, data_handle, om) == 0;
}

static void drop_oldest(void)
{
    pending_n--;
    memmove(pending[0], pending[1], sizeof(pending[0]) * pending_n);
    memmove(pending_len, pending_len + 1, pending_n);
}

/* Sends queued control messages in order; true when none are left. */
static bool flush_pending(void)
{
    while (pending_n > 0) {
        if (!send(pending[0], pending_len[0])) {
            ble_npl_callout_reset(&retry_timer, ble_npl_time_ms_to_ticks32(20));
            return false;
        }
        drop_oldest();
    }
    return true;
}

static void retry(struct ble_npl_event *ev)
{
    flush_pending();
}

static void send_control(const uint8_t *p, int n)
{
    if (sub_conn == BLE_HS_CONN_HANDLE_NONE) return;
    if (pending_n == MAX_PENDING) drop_oldest();
    memcpy(pending[pending_n], p, n);
    pending_len[pending_n++] = n;
    flush_pending();
}

static void flush_audio(void)
{
    if (batched == 0) return;
    batch[0] = 0x03;
    if (flush_pending() && send(batch, 1 + batched * FRAME)) sent_frames += batched;
    else dropped_frames += batched;
    batched = 0;
}

void relay_init(void)
{
    int rc = ble_gatts_count_cfg(services);
    if (rc == 0) rc = ble_gatts_add_svcs(services);
    if (rc != 0) ESP_LOGE(TAG, "注册自定义服务失败 rc=%d", rc);
    ble_npl_callout_init(&retry_timer, nimble_port_get_dflt_eventq(), retry, NULL);
}

void relay_battery(uint8_t level)
{
    if (!receiver_keys) return;
    uint8_t packet[] = {BATTERY_MESSAGE, level};
    send_control(packet, sizeof(packet));
}

void relay_key(const uint8_t report[8])
{
    if (!receiver_keys) hid_send_keys(report);
    uint8_t m[9] = {0x01};
    memcpy(m + 1, report, 8);
    send_control(m, sizeof(m));
}

void relay_voice(bool on)
{
    if (on) {
        batched = 0;
        sent_frames = dropped_frames = 0;
    } else {
        flush_audio();
    }
    uint8_t m[2] = {0x02, on ? 1 : 0};
    send_control(m, sizeof(m));
    if (!on && sub_conn != BLE_HS_CONN_HANDLE_NONE) {
        ESP_LOGI(TAG, "转发音频：发出 %lu 帧，丢弃 %lu 帧", (unsigned long)sent_frames, (unsigned long)dropped_frames);
    }
}

void relay_audio(const uint8_t frame[60])
{
    uint16_t c = sub_conn;
    if (c == BLE_HS_CONN_HANDLE_NONE) return;
    int fit = (ble_att_mtu(c) - 3 - 1) / FRAME;
    if (fit > MAX_FRAMES) fit = MAX_FRAMES;
    if (fit < 1) {
        dropped_frames++;
        return;
    }
    memcpy(batch + 1 + batched * FRAME, frame, FRAME);
    if (++batched >= fit) flush_audio();
}

bool relay_on_subscribe(const struct ble_gap_event *event)
{
    if (event->subscribe.attr_handle != data_handle) return false;
    if (!event->subscribe.cur_notify) receiver_keys = false;
    sub_conn = event->subscribe.cur_notify ? event->subscribe.conn_handle : BLE_HS_CONN_HANDLE_NONE;
    batched = pending_n = 0;
    ESP_LOGI(TAG, "接收端%s自定义服务", event->subscribe.cur_notify ? "订阅了" : "取消订阅");
    return true;
}

void relay_on_disconnect(uint16_t conn)
{
    if (conn != sub_conn) return;
    receiver_keys = false;
    sub_conn = BLE_HS_CONN_HANDLE_NONE;
    batched = pending_n = 0;
}
