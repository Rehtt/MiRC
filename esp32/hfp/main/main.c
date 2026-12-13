// One classic Bluetooth link to the Mac carries HID and HFP. The remote uses BLE.
#include <stdatomic.h>
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "freertos/semphr.h"
#include "esp_timer.h"
#include "esp_bt.h"
#include "esp_bt_main.h"
#include "esp_gap_bt_api.h"
#include "esp_hidd_api.h"
#include "esp_log.h"
#include "esp_mac.h"
#include "nvs_flash.h"
#include "key_reports.h"
#include "bridge.h"

#define DEVICE_NAME "MiRC HFP"
static const char *TAG = "mirc";
static atomic_bool hid_ready, hid_connected, hfp_connected;
static uint8_t keyboard[8], consumer[2];
static bool mic_active;
static SemaphoreHandle_t key_lock;
static esp_timer_handle_t key_timer;
static uint8_t held_keys[8];
static int64_t key_down_at;

static void report(uint8_t id, uint8_t *state, uint8_t *next, size_t len)
{
    if (!memcmp(state, next, len)) return;
    if (esp_bt_hid_device_send_report(ESP_HIDD_REPORT_TYPE_INTRDATA, id, len, next) == ESP_OK) {
        memcpy(state, next, len);
    } else {
        ESP_LOGW(TAG, "HID report %u not queued", id);
    }
}

// eSCO contention can stretch a short press past macOS's repeat threshold.
// While the input is open, send a short tap first. Resume a deliberate hold
// only if the remote still reports the same key after 400 ms.
static void key_timeout(void *arg)
{
    xSemaphoreTake(key_lock, portMAX_DELAY);
    int64_t elapsed = esp_timer_get_time() - key_down_at;
    if (hid_connected && held_keys[2] && elapsed >= 80000) {
        if (elapsed < 400000) {
            report(1, keyboard, (uint8_t[8]){0}, sizeof(keyboard));
            esp_timer_start_once(key_timer, 400000 - elapsed);
        } else {
            report(1, keyboard, held_keys, sizeof(keyboard));
        }
    }
    xSemaphoreGive(key_lock);
}

void send_keys(const uint8_t keys[8])
{
    if (!hid_connected) return;
    uint8_t kb[8], cc[2];
    key_reports(keys, kb, cc);
    xSemaphoreTake(key_lock, portMAX_DELAY);
    if (memcmp(held_keys, kb, sizeof(kb))) {
        esp_timer_stop(key_timer);
        memcpy(held_keys, kb, sizeof(kb));
        report(1, keyboard, kb, sizeof(kb));
        if (mic_active && kb[2] && !kb[0]) {
            key_down_at = esp_timer_get_time();
            esp_timer_start_once(key_timer, 80000);
        }
    }
    xSemaphoreGive(key_lock);
    report(2, consumer, cc, sizeof(cc));
}

static void hid_event(esp_hidd_cb_event_t event, esp_hidd_cb_param_t *p)
{
    static esp_hidd_app_param_t app = {
        .name = DEVICE_NAME, .description = "MiRC Keyboard", .provider = "MiRC",
        .subclass = ESP_HID_CLASS_KBD,
        .desc_list = (uint8_t *)report_map, .desc_list_len = sizeof(report_map),
    };
    static esp_hidd_qos_param_t qos;
    switch (event) {
    case ESP_HIDD_INIT_EVT:
        if (p->init.status == ESP_HIDD_SUCCESS) {
            ESP_ERROR_CHECK(esp_bt_hid_device_register_app(&app, &qos, &qos));
        }
        break;
    case ESP_HIDD_REGISTER_APP_EVT:
        hid_ready = p->register_app.status == ESP_HIDD_SUCCESS;
        ESP_LOGI(TAG, "HID registered=%d", (int)hid_ready);
        break;
    case ESP_HIDD_OPEN_EVT:
        ESP_LOGI(TAG, "HID open status=%d state=%d", p->open.status, p->open.conn_status);
        if (p->open.status == ESP_HIDD_SUCCESS && p->open.conn_status == ESP_HIDD_CONN_STATE_CONNECTED) {
            xSemaphoreTake(key_lock, portMAX_DELAY);
            memset(held_keys, 0, sizeof(held_keys));
            memset(keyboard, 0, sizeof(keyboard));
            memset(consumer, 0, sizeof(consumer));
            hid_connected = true;
            xSemaphoreGive(key_lock);
        }
        break;
    case ESP_HIDD_CLOSE_EVT:
    case ESP_HIDD_VC_UNPLUG_EVT:
        hid_connected = false;
        esp_timer_stop(key_timer);
        ESP_LOGI(TAG, "HID disconnected");
        break;
    case ESP_HIDD_GET_REPORT_EVT:
        if (p->get_report.report_type == ESP_HIDD_REPORT_TYPE_INPUT && p->get_report.report_id == 1) {
            xSemaphoreTake(key_lock, portMAX_DELAY);
            esp_bt_hid_device_send_report(ESP_HIDD_REPORT_TYPE_INPUT, 1, sizeof(keyboard), keyboard);
            xSemaphoreGive(key_lock);
        } else if (p->get_report.report_type == ESP_HIDD_REPORT_TYPE_INPUT && p->get_report.report_id == 2) {
            esp_bt_hid_device_send_report(ESP_HIDD_REPORT_TYPE_INPUT, 2, sizeof(consumer), consumer);
        } else {
            esp_bt_hid_device_report_error(ESP_HID_PAR_HANDSHAKE_RSP_ERR_INVALID_REP_ID);
        }
        break;
    case ESP_HIDD_SEND_REPORT_EVT:
        if (p->send_report.status != ESP_HIDD_SUCCESS) {
            ESP_LOGW(TAG, "HID send failed, status=%d reason=%d", p->send_report.status, p->send_report.reason);
        }
        break;
    default:
        break;
    }
}

static uint8_t battery = BATTERY_UNKNOWN;

static void report_battery(void)
{
    if (!hfp_connected || battery > 100) return;
    // Apple's HFP extension has ten steps. Keep the exact value for MiRC Receiver.
    unsigned step = battery ? (battery - 1) / 10 : 0;
    esp_err_t err = esp_hf_client_send_iphoneaccev(step, false);
    ESP_LOGI(TAG, "HFP battery step=%u queued=%d", step, err == ESP_OK);
}

void battery_update(uint8_t level)
{
    if (battery == level) return;
    battery = level;
    receiver_battery(level);
    report_battery();
}

static void hf_event(esp_hf_client_cb_event_t event, esp_hf_client_cb_param_t *p)
{
    if (event == ESP_HF_CLIENT_CONNECTION_STATE_EVT) {
        hfp_connected = p->conn_stat.state == ESP_HF_CLIENT_CONNECTION_STATE_SLC_CONNECTED;
        ESP_LOGI(TAG, "HFP state=%d", p->conn_stat.state);
        if (hfp_connected && esp_hf_client_send_xapl("303A-0001-0400",
                ESP_HF_CLIENT_XAPL_FEAT_BATTERY_REPORT) == ESP_OK) {
            report_battery();
        }
    } else if (event == ESP_HF_CLIENT_AT_RESPONSE_EVT) {
        ESP_LOGI(TAG, "HFP AT response=%d", p->at_response.code);
    } else if (event == ESP_HF_CLIENT_AUDIO_STATE_EVT) {
        mic_active = p->audio_stat.state == ESP_HF_CLIENT_AUDIO_STATE_CONNECTED_MSBC;
        audio_state(p);
    }
}

static void gap_event(esp_bt_gap_cb_event_t event, esp_bt_gap_cb_param_t *p)
{
    if (event == ESP_BT_GAP_CFM_REQ_EVT) {
        esp_bt_gap_ssp_confirm_reply(p->cfm_req.bda, esp_bt_gap_get_bond_device_num() == 0);
    } else if (event == ESP_BT_GAP_AUTH_CMPL_EVT) {
        ESP_LOGI(TAG, "Classic auth=%d", p->auth_cmpl.stat);
        if (p->auth_cmpl.stat == ESP_BT_STATUS_SUCCESS) {
            esp_bt_gap_set_scan_mode(ESP_BT_CONNECTABLE, ESP_BT_NON_DISCOVERABLE);
        }
    }
}

void app_main(void)
{
    ESP_ERROR_CHECK(nvs_flash_init());
    hid_keymap_load();
    // Keep this dual-mode device distinct from the same board running the BLE relay.
    uint8_t base[6];
    ESP_ERROR_CHECK(esp_efuse_mac_get_default(base));
    base[0] |= 2;
    ESP_ERROR_CHECK(esp_base_mac_addr_set(base));
    key_lock = xSemaphoreCreateMutex();
    ESP_ERROR_CHECK(key_lock ? ESP_OK : ESP_ERR_NO_MEM);
    esp_timer_create_args_t timer = {.callback = key_timeout, .name = "hid-key"};
    ESP_ERROR_CHECK(esp_timer_create(&timer, &key_timer));
    audio_init();
    esp_bt_controller_config_t ctl = BT_CONTROLLER_INIT_CONFIG_DEFAULT();
    ESP_ERROR_CHECK(esp_bt_controller_init(&ctl));
    ESP_ERROR_CHECK(esp_bt_controller_enable(ESP_BT_MODE_BTDM));
    esp_bluedroid_config_t stack = BT_BLUEDROID_INIT_CONFIG_DEFAULT();
    ESP_ERROR_CHECK(esp_bluedroid_init_with_cfg(&stack));
    ESP_ERROR_CHECK(esp_bluedroid_enable());

    ESP_ERROR_CHECK(esp_bt_gap_register_callback(gap_event));
    esp_bt_io_cap_t io = ESP_BT_IO_CAP_NONE;
    ESP_ERROR_CHECK(esp_bt_gap_set_security_param(ESP_BT_SP_IOCAP_MODE, &io, 1));
    ESP_ERROR_CHECK(esp_bt_gap_set_device_name(DEVICE_NAME));
    ESP_ERROR_CHECK(esp_hf_client_register_callback(hf_event));
    ESP_ERROR_CHECK(esp_hf_client_init());
    ESP_ERROR_CHECK(esp_bt_hid_device_register_callback(hid_event));
    ESP_ERROR_CHECK(esp_bt_hid_device_init());
    receiver_init();
    remote_init();

    vTaskDelay(pdMS_TO_TICKS(500));
    esp_bt_cod_t cod = {
        .major = ESP_BT_COD_MAJOR_DEV_AV, .minor = 1,
        .service = ESP_BT_COD_SRVC_AUDIO | ESP_BT_COD_SRVC_CAPTURING | ESP_BT_COD_SRVC_RENDERING,
    };
    ESP_ERROR_CHECK(esp_bt_gap_set_cod(cod, ESP_BT_SET_COD_ALL));
    bool discoverable = esp_bt_gap_get_bond_device_num() == 0;
    ESP_ERROR_CHECK(esp_bt_gap_set_scan_mode(ESP_BT_CONNECTABLE,
                    discoverable ? ESP_BT_GENERAL_DISCOVERABLE : ESP_BT_NON_DISCOVERABLE));

    // Give the host time to open its own channels before connecting a missing profile.
    vTaskDelay(pdMS_TO_TICKS(3500));
    for (;;) {
        int count = 1;
        esp_bd_addr_t mac;
        if (esp_bt_gap_get_bond_device_list(&count, &mac) == ESP_OK && count == 1) {
            discoverable = false;
            if (!hfp_connected) {
                esp_hf_client_connect(mac);
                vTaskDelay(pdMS_TO_TICKS(3000));
            }
            if (hid_ready && !hid_connected) esp_bt_hid_device_connect(mac);
        } else if (!discoverable) {
            esp_bt_gap_set_scan_mode(ESP_BT_CONNECTABLE, ESP_BT_GENERAL_DISCOVERABLE);
            discoverable = true;
        }
        vTaskDelay(pdMS_TO_TICKS(10000));
    }
}
