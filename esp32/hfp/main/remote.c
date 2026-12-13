#include <string.h>
#include "esp_gap_ble_api.h"
#include "esp_gattc_api.h"
#include "esp_gatt_common_api.h"
#include "esp_log.h"
#include "esp_timer.h"
#include "bridge.h"

static const char *TAG = "remote";
static esp_gatt_if_t client;
static esp_bd_addr_t remote;
static bool bonded, opening, connected, encrypted, discovered, subscribing;
static uint16_t conn;
static const uint16_t reports[] = {0x34, 0x42, 0x46, 0x4a, 0x4e};
static unsigned next_report;
static int64_t battery_due;

static void read_battery(void)
{
    battery_due = esp_timer_get_time() + BATTERY_REFRESH_US;
    if (esp_ble_gattc_read_char(client, conn, BATTERY_HANDLE, ESP_GATT_AUTH_REQ_NONE) != ESP_OK) {
        ESP_LOGW(TAG, "battery read not queued");
    }
}

static void set_battery(const uint8_t *data, int len)
{
    if (len != 1 || data[0] > 100) {
        battery_update(BATTERY_UNKNOWN);
        return;
    }
    ESP_LOGI(TAG, "battery=%u%%", data[0]);
    battery_update(data[0]);
}
static bool mic_wanted, mic_open, mic_pending, mic_sent;
static unsigned mic_retries;
static esp_ble_scan_params_t scan = {
    .scan_type = BLE_SCAN_TYPE_PASSIVE,
    .own_addr_type = BLE_ADDR_TYPE_PUBLIC,
    .scan_filter_policy = BLE_SCAN_FILTER_ALLOW_ALL,
    .scan_interval = 0x60, .scan_window = 0x30,
    .scan_duplicate = BLE_SCAN_DUPLICATE_DISABLE,
};

static void disconnect(void)
{
    if (connected) esp_ble_gap_disconnect(remote);
}

static void update_interval(void)
{
    // 10 ms, no slave latency. The remote periodically asks for latency 299.
    esp_ble_conn_update_params_t params = {
        .min_int = 8, .max_int = 8, .latency = 0, .timeout = 400,
    };
    memcpy(params.bda, remote, sizeof(remote));
    esp_ble_gap_update_conn_params(&params);
}

static void subscribe(void)
{
    if (next_report == sizeof(reports) / sizeof(reports[0])) {
        ESP_LOGI(TAG, "ready");
        // Battery is optional. Never tear down HID or voice on a failed subscription.
        if (esp_ble_gattc_register_for_notify(client, remote, BATTERY_HANDLE) != ESP_OK) read_battery();
        return;
    }
    if (esp_ble_gattc_register_for_notify(client, remote, reports[next_report]) != ESP_OK) {
        disconnect();
    }
}

static void start_reports(void)
{
    if (encrypted && discovered && !subscribing) {
        subscribing = true;
        next_report = 0;
        subscribe();
    }
}

static bool matches(struct ble_scan_result_evt_param *ad)
{
    if (ad->search_evt != ESP_GAP_SEARCH_INQ_RES_EVT || ad->ble_evt_type > 1) return false;
    if (bonded) return !memcmp(remote, ad->bda, sizeof(remote));
    uint8_t len = 0;
    uint8_t *name = esp_ble_resolve_adv_data_by_type(ad->ble_adv, ad->adv_data_len,
                                                     ESP_BLE_AD_TYPE_NAME_CMPL, &len);
    if (!name || !len || len > ESP_BLE_ADV_DATA_LEN_MAX) return false;
    char text[ESP_BLE_ADV_DATA_LEN_MAX + 1] = {0};
    memcpy(text, name, len);
    return strstr(text, "MI RC") || strstr(text, "Mi RC") || strstr(text, "Xiaomi RC") || strstr(text, "遥控器");
}

static void gap_event(esp_gap_ble_cb_event_t event, esp_ble_gap_cb_param_t *p)
{
    switch (event) {
    case ESP_GAP_BLE_SCAN_PARAM_SET_COMPLETE_EVT:
        esp_ble_gap_start_scanning(0);
        break;
    case ESP_GAP_BLE_SCAN_RESULT_EVT: {
        if (opening || connected || !matches(&p->scan_rst)) break;
        opening = true;
        esp_ble_gap_stop_scanning();
        memcpy(remote, p->scan_rst.bda, sizeof(remote));
        esp_ble_gatt_creat_conn_params_t args = {
            .remote_addr_type = p->scan_rst.ble_addr_type,
            .own_addr_type = BLE_ADDR_TYPE_PUBLIC, .is_direct = true,
        };
        memcpy(args.remote_bda, remote, sizeof(remote));
        if (esp_ble_gattc_enh_open(client, &args) != ESP_OK) {
            opening = false;
            esp_ble_gap_start_scanning(0);
        }
        break;
    }
    case ESP_GAP_BLE_SEC_REQ_EVT:
        esp_ble_gap_security_rsp(p->ble_security.ble_req.bd_addr,
                                 !memcmp(remote, p->ble_security.ble_req.bd_addr, sizeof(remote)));
        break;
    case ESP_GAP_BLE_AUTH_CMPL_EVT:
        if (!connected || memcmp(remote, p->ble_security.auth_cmpl.bd_addr, sizeof(remote))) break;
        encrypted = p->ble_security.auth_cmpl.success;
        if (!encrypted) {
            ESP_LOGW(TAG, "authentication failed: %x", p->ble_security.auth_cmpl.fail_reason);
            disconnect();
            break;
        }
        bonded = true;
        start_reports();
        break;
    case ESP_GAP_BLE_UPDATE_CONN_PARAMS_EVT:
        ESP_LOGI(TAG, "interval=%u latency=%u", p->update_conn_params.conn_int, p->update_conn_params.latency);
        if (connected && p->update_conn_params.status == ESP_BT_STATUS_SUCCESS &&
            p->update_conn_params.latency > 0) update_interval();
        break;
    default:
        break;
    }
}

static void sync_mic(void)
{
    if (!connected || mic_pending || mic_open == mic_wanted) return;
    uint8_t cmd[20] = {0, 0, 0, 0x80, mic_wanted};
    mic_sent = mic_wanted;
    mic_pending = esp_ble_gattc_write_char(client, conn, 0x3f, sizeof(cmd), cmd,
                                          ESP_GATT_WRITE_TYPE_RSP, ESP_GATT_AUTH_REQ_NONE) == ESP_OK;
    if (!mic_pending) disconnect();
}

static void notify(uint16_t handle, uint8_t *data, int len)
{
    if (handle == 0x34 && len == 8) {
        ESP_LOGI(TAG, "key=%02x", data[2]);
        if (!receiver_send(1, data, 8)) send_keys(data);
        if (battery_due && esp_timer_get_time() >= battery_due && !mic_wanted) read_battery();
    } else if (handle == BATTERY_HANDLE) {
        set_battery(data, len);
    } else if (handle == 0x42 && len == 20 && data[0] <= 1) {
        mic_wanted = data[0] == 1;
        receiver_send(2, data, 1);
        audio_press(mic_wanted);
        sync_mic();
    } else if ((handle == 0x46 || handle == 0x4a || handle == 0x4e) && len == 60) {
        if (mic_wanted) receiver_send(3, data, 60);
        audio_frame(data);
    }
}

static void gatt_event(esp_gattc_cb_event_t event, esp_gatt_if_t iface, esp_ble_gattc_cb_param_t *p)
{
    switch (event) {
    case ESP_GATTC_REG_EVT:
        client = iface;
        ESP_ERROR_CHECK(esp_ble_gap_set_scan_params(&scan));
        break;
    case ESP_GATTC_OPEN_EVT:
        if (p->open.status && opening && !connected) {
            opening = false;
            esp_ble_gap_start_scanning(0);
        }
        break;
    case ESP_GATTC_CONNECT_EVT:
        connected = true;
        conn = p->connect.conn_id;
        esp_ble_set_encryption(remote, ESP_BLE_SEC_ENCRYPT);
        esp_ble_gattc_send_mtu_req(client, conn);
        update_interval();
        break;
    case ESP_GATTC_DIS_SRVC_CMPL_EVT:
        if (p->dis_srvc_cmpl.status != ESP_GATT_OK) {
            disconnect();
            break;
        }
        discovered = true;
        start_reports();
        break;
    case ESP_GATTC_REG_FOR_NOTIFY_EVT: {
        uint8_t enable[2] = {1, 0};
        if (p->reg_for_notify.status != ESP_GATT_OK ||
            esp_ble_gattc_write_char_descr(client, conn, p->reg_for_notify.handle + 1, 2, enable,
                                           ESP_GATT_WRITE_TYPE_RSP, ESP_GATT_AUTH_REQ_NONE) != ESP_OK) {
            if (p->reg_for_notify.handle == BATTERY_HANDLE) read_battery();
            else disconnect();
        }
        break;
    }
    case ESP_GATTC_WRITE_DESCR_EVT:
        if (p->write.handle == BATTERY_CCCD) {
            if (encrypted && conn == p->write.conn_id) read_battery();
            break;
        }
        if (p->write.status != ESP_GATT_OK) {
            ESP_LOGW(TAG, "subscription failed: %x", p->write.status);
            disconnect();
            break;
        }
        next_report++;
        subscribe();
        break;
    case ESP_GATTC_READ_CHAR_EVT:
        if (encrypted && conn == p->read.conn_id && p->read.handle == BATTERY_HANDLE) {
            if (p->read.status == ESP_GATT_OK) set_battery(p->read.value, p->read.value_len);
            else battery_update(BATTERY_UNKNOWN);
        }
        break;
    case ESP_GATTC_WRITE_CHAR_EVT:
        mic_pending = false;
        if (p->write.status == ESP_GATT_OK) {
            mic_open = mic_sent;
            mic_retries = 0;
        } else if (++mic_retries >= 3) {
            disconnect();
            break;
        }
        sync_mic();
        break;
    case ESP_GATTC_NOTIFY_EVT:
        if (encrypted && conn == p->notify.conn_id) {
            notify(p->notify.handle, p->notify.value, p->notify.value_len);
        }
        break;
    case ESP_GATTC_DISCONNECT_EVT:
        ESP_LOGI(TAG, "disconnected reason=%x", p->disconnect.reason);
        battery_due = 0;
        battery_update(BATTERY_UNKNOWN);
        receiver_send(1, (uint8_t[8]){0}, 8);
        if (mic_wanted) receiver_send(2, (uint8_t[1]){0}, 1);
        send_keys((uint8_t[8]){0});
        audio_press(false);
        connected = opening = encrypted = discovered = subscribing = false;
        mic_wanted = mic_open = mic_pending = false;
        mic_retries = 0;
        esp_ble_gap_start_scanning(0);
        break;
    default:
        break;
    }
}

void remote_init(void)
{
    esp_ble_bond_dev_t peer;
    int count = 1;
    if (esp_ble_get_bond_device_list(&count, &peer) == ESP_OK && count == 1) {
        memcpy(remote, peer.bd_addr, sizeof(remote));
        bonded = true;
    }
    ESP_LOGI(TAG, "saved remote=%d", bonded);
    ESP_ERROR_CHECK(esp_ble_gap_register_callback(gap_event));
    ESP_ERROR_CHECK(esp_ble_gattc_register_callback(gatt_event));
    ESP_ERROR_CHECK(esp_ble_gatt_set_local_mtu(247));
    esp_ble_auth_req_t auth = ESP_LE_AUTH_BOND;
    esp_ble_io_cap_t cap = ESP_IO_CAP_NONE;
    ESP_ERROR_CHECK(esp_ble_gap_set_security_param(ESP_BLE_SM_AUTHEN_REQ_MODE, &auth, 1));
    ESP_ERROR_CHECK(esp_ble_gap_set_security_param(ESP_BLE_SM_IOCAP_MODE, &cap, 1));
    ESP_ERROR_CHECK(esp_ble_gattc_app_register(0));
}
