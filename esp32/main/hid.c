/*
 * The ESP32 acts as a BLE keyboard until MiRC Receiver takes over.
 *
 * HID over GATT with a keyboard report (ID 1) and a consumer report (ID 2, volume).
 * The report map and reports require encryption: macOS only starts pairing when a
 * peripheral answers with Insufficient Encryption (docs/research.md, KB3 control test).
 * Remote keys go through a fixed default map matching mac/keymap.go defaultKeymap().
 */
#include <string.h>
#include "esp_log.h"
#include "host/ble_hs.h"
#include "nimble/nimble_port.h"
#include "services/gap/ble_svc_gap.h"
#include "services/gatt/ble_svc_gatt.h"
#include "hid.h"
#include "relay.h"

static const char *TAG = "mirc-hid";

static const uint8_t report_map[] = {
    /* Keyboard, report ID 1: modifiers, reserved, 6 keys. */
    0x05, 0x01, 0x09, 0x06, 0xA1, 0x01, 0x85, 0x01,
    0x05, 0x07, 0x19, 0xE0, 0x29, 0xE7, 0x15, 0x00, 0x25, 0x01, 0x75, 0x01, 0x95, 0x08, 0x81, 0x02,
    0x95, 0x01, 0x75, 0x08, 0x81, 0x01,
    0x95, 0x06, 0x75, 0x08, 0x15, 0x00, 0x25, 0x65, 0x05, 0x07, 0x19, 0x00, 0x29, 0x65, 0x81, 0x00,
    0xC0,
    /* Consumer control, report ID 2: one 16-bit usage. */
    0x05, 0x0C, 0x09, 0x01, 0xA1, 0x01, 0x85, 0x02,
    0x15, 0x00, 0x26, 0xFF, 0x03, 0x19, 0x00, 0x2A, 0xFF, 0x03, 0x75, 0x10, 0x95, 0x01, 0x81, 0x00,
    0xC0,
};
static const uint8_t hid_info[] = {0x11, 0x01, 0x00, 0x02}; /* HID 1.11, no country, normally connectable */
static const uint8_t pnp_id[] = {0x02, 0x3A, 0x30, 0x01, 0x00, 0x00, 0x01}; /* USB VID 0x303A, PID 1, v1.0 */
static const uint8_t battery_level[] = {100};
static const uint8_t kb_ref[] = {0x01, 0x01};  /* report ID 1, input */
static const uint8_t cc_ref[] = {0x02, 0x01};  /* report ID 2, input */
static uint8_t protocol_mode = 0x01;           /* report protocol */

static uint8_t kb_report[8];
static uint8_t cc_report[2];
static uint16_t kb_handle, cc_handle;

static uint16_t mac = BLE_HS_CONN_HANDLE_NONE;
static bool mac_encrypted, kb_subscribed, cc_subscribed;
static uint8_t own_addr_type;

struct blob {
    const void *data;
    uint16_t len;
};
static const struct blob b_report_map = {report_map, sizeof(report_map)};
static const struct blob b_hid_info = {hid_info, sizeof(hid_info)};
static const struct blob b_pnp_id = {pnp_id, sizeof(pnp_id)};
static const struct blob b_battery = {battery_level, sizeof(battery_level)};
static const struct blob b_kb_ref = {kb_ref, sizeof(kb_ref)};
static const struct blob b_cc_ref = {cc_ref, sizeof(cc_ref)};
static const struct blob b_kb = {kb_report, sizeof(kb_report)};
static const struct blob b_cc = {cc_report, sizeof(cc_report)};
static const struct blob b_mode = {&protocol_mode, 1};

static int access(uint16_t conn, uint16_t attr, struct ble_gatt_access_ctxt *ctxt, void *arg)
{
    const struct blob *b = arg;
    switch (ctxt->op) {
    case BLE_GATT_ACCESS_OP_READ_CHR:
    case BLE_GATT_ACCESS_OP_READ_DSC:
        if (b == NULL) return BLE_ATT_ERR_READ_NOT_PERMITTED;
        return os_mbuf_append(ctxt->om, b->data, b->len) == 0 ? 0 : BLE_ATT_ERR_INSUFFICIENT_RES;
    case BLE_GATT_ACCESS_OP_WRITE_CHR:
        /* Protocol Mode and HID Control Point: accept and ignore (we only do report mode). */
        return 0;
    default:
        return BLE_ATT_ERR_UNLIKELY;
    }
}

#define ENC_READ (BLE_GATT_CHR_F_READ | BLE_GATT_CHR_F_READ_ENC)
#define DSC_ENC_READ (BLE_ATT_F_READ | BLE_ATT_F_READ_ENC)

static const struct ble_gatt_svc_def services[] = {
    {
        .type = BLE_GATT_SVC_TYPE_PRIMARY,
        .uuid = BLE_UUID16_DECLARE(0x1812),
        .characteristics = (struct ble_gatt_chr_def[]){
            {.uuid = BLE_UUID16_DECLARE(0x2A4A), .access_cb = access, .arg = (void *)&b_hid_info,
             .flags = ENC_READ},
            {.uuid = BLE_UUID16_DECLARE(0x2A4B), .access_cb = access, .arg = (void *)&b_report_map,
             .flags = ENC_READ},
            {.uuid = BLE_UUID16_DECLARE(0x2A4C), .access_cb = access,
             .flags = BLE_GATT_CHR_F_WRITE_NO_RSP | BLE_GATT_CHR_F_WRITE_ENC},
            {.uuid = BLE_UUID16_DECLARE(0x2A4E), .access_cb = access, .arg = (void *)&b_mode,
             .flags = ENC_READ | BLE_GATT_CHR_F_WRITE_NO_RSP | BLE_GATT_CHR_F_WRITE_ENC},
            {.uuid = BLE_UUID16_DECLARE(0x2A4D), .access_cb = access, .arg = (void *)&b_kb,
             .val_handle = &kb_handle,
             .flags = ENC_READ | BLE_GATT_CHR_F_NOTIFY | BLE_GATT_CHR_F_NOTIFY_INDICATE_ENC,
             .descriptors = (struct ble_gatt_dsc_def[]){
                 {.uuid = BLE_UUID16_DECLARE(0x2908), .att_flags = DSC_ENC_READ, .access_cb = access,
                  .arg = (void *)&b_kb_ref},
                 {0},
             }},
            {.uuid = BLE_UUID16_DECLARE(0x2A4D), .access_cb = access, .arg = (void *)&b_cc,
             .val_handle = &cc_handle,
             .flags = ENC_READ | BLE_GATT_CHR_F_NOTIFY | BLE_GATT_CHR_F_NOTIFY_INDICATE_ENC,
             .descriptors = (struct ble_gatt_dsc_def[]){
                 {.uuid = BLE_UUID16_DECLARE(0x2908), .att_flags = DSC_ENC_READ, .access_cb = access,
                  .arg = (void *)&b_cc_ref},
                 {0},
             }},
            {0},
        },
    },
    {
        .type = BLE_GATT_SVC_TYPE_PRIMARY,
        .uuid = BLE_UUID16_DECLARE(0x180F),
        .characteristics = (struct ble_gatt_chr_def[]){
            {.uuid = BLE_UUID16_DECLARE(0x2A19), .access_cb = access, .arg = (void *)&b_battery,
             .flags = BLE_GATT_CHR_F_READ},
            {0},
        },
    },
    {
        .type = BLE_GATT_SVC_TYPE_PRIMARY,
        .uuid = BLE_UUID16_DECLARE(0x180A),
        .characteristics = (struct ble_gatt_chr_def[]){
            {.uuid = BLE_UUID16_DECLARE(0x2A50), .access_cb = access, .arg = (void *)&b_pnp_id,
             .flags = BLE_GATT_CHR_F_READ},
            {0},
        },
    },
    {0},
};

static int mac_event(struct ble_gap_event *event, void *arg);

/*
 * macOS picks slave latency 22, which can hold a key release back by ~330 ms and
 * trigger key repeat. Ask for no latency; a 15-30 ms interval fits Apple's rules.
 * macOS sometimes applies its own parameters right after ours, so ask again a
 * second later. Back off if it keeps reverting to a high latency.
 */
static struct ble_npl_callout param_timer;
static int param_tries;

static void request_params(struct ble_npl_event *ev)
{
    if (!mac_encrypted || mac == BLE_HS_CONN_HANDLE_NONE) return;
    struct ble_gap_upd_params p = {
        .itvl_min = 12, .itvl_max = 24, .latency = 0, .supervision_timeout = 400,
        .min_ce_len = 0, .max_ce_len = 0,
    };
    if (param_tries < 4) param_tries++;
    int rc = ble_gap_update_params(mac, &p);
    if (rc != 0) ESP_LOGW(TAG, "请求连接参数失败 rc=%d", rc);
    /* A failed request may produce no CONN_UPDATE event at all. */
    ble_npl_callout_reset(&param_timer, ble_npl_time_ms_to_ticks32(param_tries < 4 ? 2000 : 30000));
}

static void advertise(void)
{
    struct ble_hs_adv_fields f = {0};
    f.flags = BLE_HS_ADV_F_DISC_GEN | BLE_HS_ADV_F_BREDR_UNSUP;
    f.appearance = 0x03C1; /* keyboard */
    f.appearance_is_present = 1;
    f.uuids16 = (ble_uuid16_t[]){BLE_UUID16_INIT(0x1812)};
    f.num_uuids16 = 1;
    f.uuids16_is_complete = 1;
    const char *name = ble_svc_gap_device_name();
    f.name = (const uint8_t *)name;
    f.name_len = strlen(name);
    f.name_is_complete = 1;
    int rc = ble_gap_adv_set_fields(&f);
    if (rc != 0) {
        ESP_LOGE(TAG, "设置广播内容失败 rc=%d", rc);
        return;
    }
    struct ble_gap_adv_params p = {.conn_mode = BLE_GAP_CONN_MODE_UND, .disc_mode = BLE_GAP_DISC_MODE_GEN};
    rc = ble_gap_adv_start(own_addr_type, NULL, BLE_HS_FOREVER, &p, mac_event, NULL);
    if (rc == 0) ESP_LOGI(TAG, "开始广播，等待 Mac 连接");
    else if (rc != BLE_HS_EALREADY) ESP_LOGE(TAG, "开始广播失败 rc=%d", rc);
}

/* Reports the Mac has not received yet because the stack was out of buffers; resent from a
 * host-task callout so a release is never lost. */
static bool kb_dirty, cc_dirty;
static struct ble_npl_callout report_retry;

static bool notify(uint16_t handle, const uint8_t *data, uint16_t len)
{
    struct os_mbuf *om = ble_hs_mbuf_from_flat(data, len);
    if (om == NULL) return false;
    return ble_gatts_notify_custom(mac, handle, om) == 0;
}

static void send_reports(void)
{
    bool ready = mac != BLE_HS_CONN_HANDLE_NONE && mac_encrypted;
    bool kb_due = kb_dirty && ready && kb_subscribed, cc_due = cc_dirty && ready && cc_subscribed;
    if (kb_due) kb_dirty = !notify(kb_handle, kb_report, sizeof(kb_report));
    if (cc_due) cc_dirty = !notify(cc_handle, cc_report, sizeof(cc_report));
    /* Retry only a send that failed; an unsubscribed report waits for the next subscribe. */
    if ((kb_due && kb_dirty) || (cc_due && cc_dirty)) {
        ble_npl_callout_reset(&report_retry, ble_npl_time_ms_to_ticks32(10));
    }
}

static void on_report_retry(struct ble_npl_event *ev)
{
    send_reports();
}

static int mac_event(struct ble_gap_event *event, void *arg)
{
    struct ble_gap_conn_desc desc;

    switch (event->type) {
    case BLE_GAP_EVENT_CONNECT:
        if (event->connect.status != 0) {
            ESP_LOGW(TAG, "Mac 连接失败 status=%d", event->connect.status);
            advertise();
            return 0;
        }
        mac = event->connect.conn_handle;
        ble_gap_conn_find(mac, &desc);
        ESP_LOGI(TAG, "Mac 已连接 %02X:%02X:%02X:%02X:%02X:%02X，间隔 %.2f ms，%s", desc.peer_id_addr.val[5],
                 desc.peer_id_addr.val[4], desc.peer_id_addr.val[3], desc.peer_id_addr.val[2],
                 desc.peer_id_addr.val[1], desc.peer_id_addr.val[0], desc.conn_itvl * 1.25,
                 desc.sec_state.bonded ? "已配对" : "未配对");
        /* Audio needs about 8 KB/s. With 1M PHY the Mac schedules too few packets for that
         * (measured on the original ESP32); 2M PHY on the ESP32-S3 delivers every frame. */
        ble_gap_set_data_len(mac, 251, 2120);
        ble_gap_set_prefered_le_phy(mac, BLE_GAP_LE_PHY_2M_MASK, BLE_GAP_LE_PHY_2M_MASK, 0);
        return 0;

    case BLE_GAP_EVENT_DATA_LEN_CHG:
        ESP_LOGI(TAG, "Mac 数据长度 tx %u rx %u", event->data_len_chg.max_tx_octets, event->data_len_chg.max_rx_octets);
        return 0;

    case BLE_GAP_EVENT_ENC_CHANGE:
        /* With a stored key, encryption can finish before the connect event arrives. */
        mac = event->enc_change.conn_handle;
        ble_gap_conn_find(mac, &desc);
        mac_encrypted = event->enc_change.status == 0;
        ESP_LOGI(TAG, "Mac 加密 status=%d，已配对=%d", event->enc_change.status, desc.sec_state.bonded);
        if (mac_encrypted) {
            /* The Mac caches our GATT table; tell it once per boot that it may have changed. */
            static bool announced;
            if (!announced) {
                announced = true;
                ble_svc_gatt_changed(0x0001, 0xFFFF);
            }
            param_tries = 0;
            request_params(NULL);
        }
        return 0;

    case BLE_GAP_EVENT_REPEAT_PAIRING:
        ble_gap_conn_find(event->repeat_pairing.conn_handle, &desc);
        ble_store_util_delete_peer(&desc.peer_id_addr);
        return BLE_GAP_REPEAT_PAIRING_RETRY;

    case BLE_GAP_EVENT_SUBSCRIBE:
        if (relay_on_subscribe(event)) return 0;
        if (event->subscribe.attr_handle == kb_handle) kb_subscribed = event->subscribe.cur_notify;
        if (event->subscribe.attr_handle == cc_handle) cc_subscribed = event->subscribe.cur_notify;
        send_reports();
        ESP_LOGI(TAG, "Mac 订阅 0x%04X notify=%d", event->subscribe.attr_handle, event->subscribe.cur_notify);
        return 0;

    case BLE_GAP_EVENT_CONN_UPDATE:
        ble_gap_conn_find(event->conn_update.conn_handle, &desc);
        ESP_LOGI(TAG, "Mac 连接参数更新，间隔 %.2f ms，延迟 %d", desc.conn_itvl * 1.25, desc.conn_latency);
        if (desc.conn_latency == 0) {
            ble_npl_callout_stop(&param_timer);
        } else if (mac_encrypted) {
            ble_npl_callout_reset(&param_timer, ble_npl_time_ms_to_ticks32(param_tries < 4 ? 1000 : 30000));
        }
        return 0;

    case BLE_GAP_EVENT_DISCONNECT:
        ESP_LOGW(TAG, "Mac 断开 reason=0x%03X", event->disconnect.reason);
        relay_on_disconnect(event->disconnect.conn.conn_handle);
        mac = BLE_HS_CONN_HANDLE_NONE;
        mac_encrypted = kb_subscribed = cc_subscribed = false;
        memset(kb_report, 0, sizeof(kb_report));
        memset(cc_report, 0, sizeof(cc_report));
        kb_dirty = cc_dirty = false;
        ble_npl_callout_stop(&param_timer);
        ble_npl_callout_stop(&report_retry);
        advertise();
        return 0;

    case BLE_GAP_EVENT_ADV_COMPLETE:
        if (mac == BLE_HS_CONN_HANDLE_NONE) advertise();
        return 0;
    }
    return 0;
}

/* Default map, same as mac/keymap.go; menu, power and voice send nothing. */
static uint8_t keyboard_usage(uint8_t remote)
{
    switch (remote) {
    case 0x52: case 0x51: case 0x50: case 0x4F: /* arrows */
    case 0x28:                                  /* OK -> Return */
    case 0x4A:                                  /* Home -> Home */
        return remote;
    case 0xF1:
        return 0x29; /* Back -> Esc */
    default:
        return 0;
    }
}

static uint16_t consumer_usage(uint8_t remote)
{
    switch (remote) {
    case 0x80: return 0x00E9; /* volume up */
    case 0x81: return 0x00EA; /* volume down */
    default: return 0;
    }
}

void hid_send_keys(const uint8_t remote[8])
{
    uint8_t kb[8] = {0};
    uint8_t cc[2] = {0};
    int n = 2;
    for (int i = 2; i < 8; i++) {
        uint8_t k = keyboard_usage(remote[i]);
        if (k != 0) kb[n++] = k;
        uint16_t c = consumer_usage(remote[i]);
        if (c != 0 && cc[0] == 0) {
            cc[0] = c & 0xFF;
            cc[1] = c >> 8;
        }
    }
    if (memcmp(kb, kb_report, sizeof(kb)) != 0) {
        memcpy(kb_report, kb, sizeof(kb));
        kb_dirty = true;
    }
    if (memcmp(cc, cc_report, sizeof(cc)) != 0) {
        memcpy(cc_report, cc, sizeof(cc));
        cc_dirty = true;
    }
    send_reports();
}

void hid_init(void)
{
    ble_npl_callout_init(&param_timer, nimble_port_get_dflt_eventq(), request_params, NULL);
    ble_npl_callout_init(&report_retry, nimble_port_get_dflt_eventq(), on_report_retry, NULL);
    ble_svc_gap_init();
    ble_svc_gatt_init();
    ble_svc_gap_device_appearance_set(0x03C1);
    int rc = ble_gatts_count_cfg(services);
    if (rc == 0) rc = ble_gatts_add_svcs(services);
    if (rc != 0) ESP_LOGE(TAG, "注册 HID 服务失败 rc=%d", rc);
}

void hid_start(uint8_t addr_type)
{
    own_addr_type = addr_type;
    advertise();
}
