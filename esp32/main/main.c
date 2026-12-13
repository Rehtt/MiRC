/*
 * MiRC ESP32 relay: connect to the Xiaomi remote as a BLE central,
 * pair, subscribe to the HID notifications, open the mic while the voice key is held,
 * and relay the reports to the Mac via HID and a custom GATT service.
 *
 * Remote protocol (verified on Android, see docs/research.md):
 *   0x0034  8-byte keyboard report
 *   0x0042  20-byte voice control, byte0 01 start / 00 end
 *   0x003F  Report ID 4, write 00 00 00 80 01 (open) / 00 00 00 80 00 (close), 20 bytes
 *   0x0046 / 0x004A / 0x004E  60-byte audio: byte0 status, byte1 H2 seq, byte2..58 mSBC
 */
#include <stdio.h>
#include <string.h>
#include "esp_log.h"
#include "esp_timer.h"
#include "nvs_flash.h"
#include "nvs.h"
#include "nimble/nimble_port.h"
#include "nimble/nimble_port_freertos.h"
#include "host/ble_hs.h"
#include "host/util/util.h"
#include "services/gap/ble_svc_gap.h"
#include "hid.h"
#include "battery.h"
#include "hid_keymap.h"
#include "relay.h"

static const char *TAG = "mirc";

#define KEY_HANDLE 0x0034
#define MIC_SWITCH_HANDLE 0x003F
#define VOICE_CONTROL_HANDLE 0x0042
#define HID_FIRST_HANDLE 0x0030
#define HID_LAST_HANDLE 0x0050
#define MAX_CCCDS 12

void ble_store_config_init(void);

static uint8_t own_addr_type;
static uint16_t conn = BLE_HS_CONN_HANDLE_NONE;
static uint16_t cccds[MAX_CCCDS];
static int cccd_count, cccd_next;
static bool ready;
static int64_t battery_due;

/* Mic state: one write in flight at a time, like the Android bridge. */
static bool mic_wanted, mic_open, mic_writing, mic_sent_value;

/* Audio statistics for the current voice session. */
static uint32_t frames, bad_sync, bad_status, seq_gaps, per_handle[3];
static int last_seq = -1;
static int64_t voice_started_us;

static void scan(void);
static void subscribe_next(void);
static void sync_mic(void);
static struct ble_npl_callout mic_retry;
static int mic_tries;

static void log_hex(const char *what, const uint8_t *p, int n)
{
    char buf[3 * 64 + 1];
    int len = 0;
    for (int i = 0; i < n && i < 64; i++) len += sprintf(buf + len, "%02X ", p[i]);
    buf[len ? len - 1 : 0] = 0;
    ESP_LOGI(TAG, "%s %s", what, buf);
}

static bool bonded(const ble_addr_t *addr)
{
    struct ble_store_key_sec key = {.peer_addr = *addr};
    struct ble_store_value_sec value;
    return ble_store_read_peer_sec(&key, &value) == 0;
}

static int bond_count(void)
{
    int n = 0;
    ble_store_util_count(BLE_STORE_OBJ_TYPE_PEER_SEC, &n);
    return n;
}

/*
 * On the ESP32-S3 the controller resolves addresses itself. Once the remote is bonded, NimBLE puts
 * its IRK in the controller's resolving list, and from then on the S3 receives none of the remote's
 * advertisements (seen with a bond stored; after erasing flash they show up at once). The remote
 * always advertises with its public address, so it needs no resolving: take it off the list.
 * Not in NimBLE's public headers. The list can only change while nothing is scanning,
 * advertising or connecting.
 */
int ble_hs_pvcy_remove_entry(uint8_t addr_type, const uint8_t *addr);

static void unresolve_remote(const ble_addr_t *a)
{
    int rc = ble_hs_pvcy_remove_entry(a->type, a->val);
    ESP_LOGI(TAG, "把遥控器移出地址解析列表 rc=%d", rc);
}

static bool have_remote;

/* The bonded remote's address, kept in NVS so the Mac's bond is never mistaken for it. */
static ble_addr_t remote_addr;

static void load_remote(void)
{
    nvs_handle_t h;
    size_t n = sizeof(remote_addr);
    if (nvs_open("mirc", NVS_READONLY, &h) != ESP_OK) return;
    have_remote = nvs_get_blob(h, "remote", &remote_addr, &n) == ESP_OK && n == sizeof(remote_addr) &&
                  bonded(&remote_addr);
    nvs_close(h);
}

static void save_remote(const ble_addr_t *a)
{
    nvs_handle_t h;
    remote_addr = *a;
    have_remote = true;
    if (nvs_open("mirc", NVS_READWRITE, &h) != ESP_OK) return;
    nvs_set_blob(h, "remote", a, sizeof(*a));
    nvs_commit(h);
    nvs_close(h);
}

/* The bonded remote, or before that any advertiser named like the remote. */
static bool wanted(const struct ble_gap_disc_desc *d)
{
    if (d->event_type != BLE_HCI_ADV_RPT_EVTYPE_ADV_IND && d->event_type != BLE_HCI_ADV_RPT_EVTYPE_DIR_IND) {
        return false;
    }
    if (have_remote) return ble_addr_cmp(&d->addr, &remote_addr) == 0;

    struct ble_hs_adv_fields f;
    if (ble_hs_adv_parse_fields(&f, d->data, d->length_data) != 0) return false;
    char name[32] = {0};
    if (f.name != NULL) memcpy(name, f.name, f.name_len < sizeof(name) - 1 ? f.name_len : sizeof(name) - 1);
    /* Same names the Android bridge accepts. */
    bool match = strstr(name, "遥控器") || strstr(name, "Xiaomi RC") || strstr(name, "MI RC") || strstr(name, "Mi RC");
    if (match) {
        ESP_LOGI(TAG, "发现候选设备 %02X:%02X:%02X:%02X:%02X:%02X 名称=\"%s\" RSSI=%d",
                 d->addr.val[5], d->addr.val[4], d->addr.val[3], d->addr.val[2], d->addr.val[1],
                 d->addr.val[0], name, d->rssi);
    }
    return match;
}

static void reset_session(void)
{
    frames = bad_sync = bad_status = seq_gaps = 0;
    memset(per_handle, 0, sizeof(per_handle));
    last_seq = -1;
    voice_started_us = esp_timer_get_time();
}

static void print_session(void)
{
    int64_t ms = (esp_timer_get_time() - voice_started_us) / 1000;
    ESP_LOGI(TAG, "语音结束：%lu 帧（%lu ms 音频，按住 %lld ms），0x0046/4A/4E = %lu/%lu/%lu，"
             "H2 缺口 %lu，同步字节错误 %lu，状态字节异常 %lu",
             (unsigned long)frames, (unsigned long)(frames * 15 / 2), ms, (unsigned long)per_handle[0],
             (unsigned long)per_handle[1], (unsigned long)per_handle[2], (unsigned long)seq_gaps,
             (unsigned long)bad_sync, (unsigned long)bad_status);
}

static void on_audio(int idx, const uint8_t *p)
{
    static const uint8_t h2[4] = {0x08, 0x38, 0xC8, 0xF8};
    frames++;
    per_handle[idx]++;
    if (p[2] != 0xAD) bad_sync++;
    if (p[0] != 0x01) bad_status++;
    int seq = -1;
    for (int i = 0; i < 4; i++) {
        if (p[1] == h2[i]) seq = i;
    }
    if (seq < 0) {
        seq_gaps++;
    } else {
        /* Counts missing frames modulo 4, so a gap of 4k frames goes unnoticed. */
        if (last_seq >= 0) seq_gaps += (seq - last_seq + 3) & 3;
        last_seq = seq;
    }
}

static int on_mic_written(uint16_t c, const struct ble_gatt_error *err, struct ble_gatt_attr *attr, void *arg)
{
    mic_writing = false;
    if (err->status == 0) {
        mic_open = mic_sent_value;
        mic_tries = 0;
        ESP_LOGI(TAG, "%s成功", mic_open ? "开麦" : "关麦");
    } else {
        ESP_LOGW(TAG, "开麦写入失败 status=%d", err->status);
        if (ready && mic_tries++ < 20) ble_npl_callout_reset(&mic_retry, ble_npl_time_ms_to_ticks32(50));
        return 0;
    }
    sync_mic();
    return 0;
}

static void on_mic_retry(struct ble_npl_event *ev)
{
    sync_mic();
}

static void sync_mic(void)
{
    if (!ready || mic_writing || mic_wanted == mic_open) return;
    uint8_t pkt[20] = {0};
    pkt[3] = 0x80;
    pkt[4] = mic_wanted ? 1 : 0;
    mic_sent_value = mic_wanted;
    int rc = ble_gattc_write_flat(conn, MIC_SWITCH_HANDLE, pkt, sizeof(pkt), on_mic_written, NULL);
    mic_writing = rc == 0;
    /* Out of buffers while audio is flowing: try again shortly, so the mic is not left open. */
    if (rc == BLE_HS_ENOMEM && mic_tries++ < 20) ble_npl_callout_reset(&mic_retry, ble_npl_time_ms_to_ticks32(50));
    else if (rc != 0) ESP_LOGW(TAG, "开麦写入请求未发出 rc=%d", rc);
}

static void set_battery(const uint8_t *p, int n)
{
    if (n != 1 || p[0] > 100) {
        hid_battery(BATTERY_UNKNOWN);
        return;
    }
    ESP_LOGI(TAG, "遥控器电量 %u%%", p[0]);
    hid_battery(p[0]);
}

static int on_battery(uint16_t c, const struct ble_gatt_error *err, struct ble_gatt_attr *attr, void *arg)
{
    if (c != conn || !ready) return 0;
    if (err->status == 0 && OS_MBUF_PKTLEN(attr->om) == 1) {
        set_battery(attr->om->om_data, 1);
    } else {
        hid_battery(BATTERY_UNKNOWN);
    }
    return 0;
}

static void read_battery(void)
{
    battery_due = esp_timer_get_time() + BATTERY_REFRESH_US;
    int rc = ble_gattc_read(conn, BATTERY_HANDLE, on_battery, NULL);
    if (rc != 0) ESP_LOGW(TAG, "读取电量请求未发出 rc=%d", rc);
}

static void on_notify(uint16_t handle, const uint8_t *p, int n)
{
    if (handle == KEY_HANDLE && n == 8) {
        log_hex("按键", p, n);
        relay_key(p);
        if (battery_due && esp_timer_get_time() >= battery_due && !mic_wanted) read_battery();
    } else if (handle == BATTERY_HANDLE) {
        set_battery(p, n);
    } else if (handle == VOICE_CONTROL_HANDLE && n == 20) {
        bool on = p[0] == 1;
        if (on) {
            ESP_LOGI(TAG, "语音开始");
            reset_session();
        } else {
            print_session();
        }
        mic_wanted = on;
        relay_voice(on);
        sync_mic();
    } else if (n == 60 && (handle == 0x0046 || handle == 0x004A || handle == 0x004E)) {
        on_audio((handle - 0x0046) / 4, p);
        relay_audio(p);
    } else {
        char what[24];
        snprintf(what, sizeof(what), "其他通知 0x%04X", handle);
        log_hex(what, p, n);
    }
}

static int on_cccd_written(uint16_t c, const struct ble_gatt_error *err, struct ble_gatt_attr *attr, void *arg)
{
    if (err->status != 0) ESP_LOGW(TAG, "订阅 0x%04X 失败 status=%d", cccds[cccd_next - 1], err->status);
    subscribe_next();
    return 0;
}

static void subscribe_next(void)
{
    if (cccd_next >= cccd_count) {
        ready = true;
        ESP_LOGI(TAG, "遥控器就绪，已订阅 %d 个通知", cccd_count);
        read_battery();
        return;
    }
    static const uint8_t enable[2] = {0x01, 0x00};
    uint16_t h = cccds[cccd_next++];
    if (ble_gattc_write_flat(conn, h, enable, sizeof(enable), on_cccd_written, NULL) != 0) {
        ESP_LOGW(TAG, "订阅请求未发出 0x%04X", h);
        subscribe_next();
    }
}

/* Find every CCCD in the HID report range instead of hard-coding them. */
static int on_dsc(uint16_t c, const struct ble_gatt_error *err, uint16_t chr_val_handle,
                  const struct ble_gatt_dsc *dsc, void *arg)
{
    if (err->status == 0) {
        if (ble_uuid_u16(&dsc->uuid.u) == BLE_GATT_DSC_CLT_CFG_UUID16 && cccd_count < MAX_CCCDS) {
            cccds[cccd_count++] = dsc->handle;
        }
        return 0;
    }
    if (err->status != BLE_HS_EDONE) {
        ESP_LOGE(TAG, "查找描述符失败 status=%d", err->status);
        return 0;
    }
    char list[MAX_CCCDS * 7 + 1] = {0};
    for (int i = 0; i < cccd_count; i++) sprintf(list + i * 7, "0x%04X ", cccds[i]);
    ESP_LOGI(TAG, "找到 CCCD：%s", list);
    if (cccd_count < MAX_CCCDS) cccds[cccd_count++] = BATTERY_CCCD;
    cccd_next = 0;
    subscribe_next();
    return 0;
}

static bool discovering;

/* Runs once per connection, after the MTU exchange or if it cannot be started. */
static void discover(void)
{
    if (discovering) return;
    discovering = true;
    cccd_count = 0;
    int rc = ble_gattc_disc_all_dscs(conn, HID_FIRST_HANDLE, HID_LAST_HANDLE, on_dsc, NULL);
    if (rc != 0) ESP_LOGE(TAG, "查找描述符请求未发出 rc=%d", rc);
}

static esp_timer_handle_t discover_timer;

static void on_discover_timeout(void *arg)
{
    if (conn != BLE_HS_CONN_HANDLE_NONE && !discovering) {
        ESP_LOGW(TAG, "MTU 交换 2 秒未完成，当前 MTU %u，直接开始订阅", ble_att_mtu(conn));
        discover();
    }
}

static int on_mtu(uint16_t c, const struct ble_gatt_error *err, uint16_t mtu, void *arg)
{
    ESP_LOGI(TAG, "MTU %u（status=%d）", mtu, err->status);
    discover();
    return 0;
}

static int gap_event(struct ble_gap_event *event, void *arg)
{
    struct ble_gap_conn_desc desc;

    switch (event->type) {
    case BLE_GAP_EVENT_DISC:
        if (!wanted(&event->disc)) return 0;
        ble_gap_disc_cancel();
        {
            /* 15 ms connection interval (12 x 1.25 ms), as on Android. */
            struct ble_gap_conn_params p = {
                .scan_itvl = 0x0010, .scan_window = 0x0010,
                .itvl_min = 12, .itvl_max = 12, .latency = 0,
                .supervision_timeout = 400, .min_ce_len = 0, .max_ce_len = 0,
            };
            int rc = ble_gap_connect(own_addr_type, &event->disc.addr, 10000, &p, gap_event, NULL);
            if (rc != 0) {
                ESP_LOGE(TAG, "连接请求失败 rc=%d", rc);
                scan();
            } else {
                ESP_LOGI(TAG, "连接遥控器…");
            }
        }
        return 0;

    case BLE_GAP_EVENT_CONNECT:
        if (event->connect.status != 0) {
            ESP_LOGW(TAG, "连接失败 status=%d", event->connect.status);
            scan();
            return 0;
        }
        conn = event->connect.conn_handle;
        ble_gap_conn_find(conn, &desc);
        ESP_LOGI(TAG, "已连接，间隔 %.2f ms，%s", desc.conn_itvl * 1.25,
                 bonded(&desc.peer_id_addr) ? "用已保存的密钥加密" : "首次配对");
        /* Encrypts with the stored LTK if bonded, otherwise starts Just Works pairing. */
        if (ble_gap_security_initiate(conn) != 0) {
            ESP_LOGE(TAG, "发起配对失败");
            ble_gap_terminate(conn, BLE_ERR_REM_USER_CONN_TERM);
        }
        return 0;

    case BLE_GAP_EVENT_ENC_CHANGE:
        ble_gap_conn_find(event->enc_change.conn_handle, &desc);
        if (event->enc_change.status != 0) {
            ESP_LOGW(TAG, "加密失败 status=%d，删除旧密钥，请让遥控器重新进入配对模式（Home+菜单）",
                     event->enc_change.status);
            ble_store_util_delete_peer(&desc.peer_id_addr);
            ble_gap_terminate(event->enc_change.conn_handle, BLE_ERR_REM_USER_CONN_TERM);
            return 0;
        }
        ESP_LOGI(TAG, "已加密，已配对=%d", desc.sec_state.bonded);
        if (desc.sec_state.bonded && (!have_remote || ble_addr_cmp(&remote_addr, &desc.peer_id_addr) != 0)) {
            save_remote(&desc.peer_id_addr);
            /* Advertising for the Mac must pause while the list changes. */
            bool adv = ble_gap_adv_active();
            if (adv) ble_gap_adv_stop();
            unresolve_remote(&desc.peer_id_addr);
            if (adv) hid_start(own_addr_type);
        }
        discovering = false;
        esp_timer_start_once(discover_timer, 2000 * 1000);
        {
            int rc = ble_gattc_exchange_mtu(conn, on_mtu, NULL);
            if (rc != 0) {
                ESP_LOGI(TAG, "MTU 交换未发出 rc=%d，当前 MTU %u", rc, ble_att_mtu(conn));
                discover();
            }
        }
        return 0;

    case BLE_GAP_EVENT_MTU:
        ESP_LOGI(TAG, "MTU 更新为 %u", event->mtu.value);
        /* The remote may start the exchange itself; ours then never completes. */
        if (ble_gap_conn_find(event->mtu.conn_handle, &desc) == 0 && desc.sec_state.encrypted) discover();
        return 0;

    case BLE_GAP_EVENT_REPEAT_PAIRING:
        /* The remote forgot us and pairs again: drop the old keys and accept. */
        ble_gap_conn_find(event->repeat_pairing.conn_handle, &desc);
        ble_store_util_delete_peer(&desc.peer_id_addr);
        return BLE_GAP_REPEAT_PAIRING_RETRY;

    case BLE_GAP_EVENT_NOTIFY_RX: {
        static uint8_t buf[256];
        int n = OS_MBUF_PKTLEN(event->notify_rx.om);
        if (n > (int)sizeof(buf)) n = sizeof(buf);
        os_mbuf_copydata(event->notify_rx.om, 0, n, buf);
        on_notify(event->notify_rx.attr_handle, buf, n);
        return 0;
    }

    case BLE_GAP_EVENT_L2CAP_UPDATE_REQ: {
        const struct ble_gap_upd_params *p = event->conn_update_req.peer_params;
        /* The remote requests 7.5 ms / latency 299 every 10 s. Keep our
         * 15 ms audio link instead of submitting a request the S3 rejects. */
        if (p->itvl_min == 6 && p->itvl_max == 6 && p->latency == 299) return BLE_ERR_CONN_PARMS;
        return 0;
    }

    case BLE_GAP_EVENT_CONN_UPDATE:
        ble_gap_conn_find(event->conn_update.conn_handle, &desc);
        ESP_LOGI(TAG, "连接参数更新，间隔 %.2f ms，延迟 %d", desc.conn_itvl * 1.25, desc.conn_latency);
        return 0;

    case BLE_GAP_EVENT_DISCONNECT:
        ESP_LOGW(TAG, "遥控器断开 reason=0x%03X，等待重新连接（按任意键唤醒）", event->disconnect.reason);
        if (mic_wanted) {
            print_session();
            relay_voice(false);
        }
        {
            static const uint8_t released[8] = {0};
            relay_key(released);
        }
        conn = BLE_HS_CONN_HANDLE_NONE;
        battery_due = 0;
        hid_battery(BATTERY_UNKNOWN);
        ready = mic_wanted = mic_open = mic_writing = false;
        mic_tries = 0;
        ble_npl_callout_stop(&mic_retry);
        scan();
        return 0;

    case BLE_GAP_EVENT_DISC_COMPLETE:
        return 0;
    }
    return 0;
}

static void scan(void)
{
    struct ble_gap_disc_params p = {
        .filter_duplicates = 1,
        .passive = 0, /* active scan so the name in the scan response is seen */
        .itvl = 0, .window = 0, .filter_policy = 0, .limited = 0,
    };
    int rc = ble_gap_disc(own_addr_type, BLE_HS_FOREVER, &p, gap_event, NULL);
    if (rc != 0) ESP_LOGE(TAG, "扫描失败 rc=%d", rc);
}

static ble_store_read_fn *store_read;

/*
 * On the original ESP32 NimBLE forces host-based privacy. When it resolves one of the
 * Mac's RPA advertisements while scanning, ble_hs_resolv_rpa_addr() overwrites the
 * resolving-list entry's identity type with the RPA's type (random). Later lookups for
 * the Mac then use "random" for its public identity address and miss the bond. Retry a
 * missed lookup as public; NimBLE still checks EDIV/RAND and the key itself.
 */
static int fixed_read(int type, const union ble_store_key *key, union ble_store_value *dst)
{
    int rc = store_read(type, key, dst);
    if (rc == BLE_HS_ENOENT && (type == BLE_STORE_OBJ_TYPE_OUR_SEC || type == BLE_STORE_OBJ_TYPE_PEER_SEC) &&
        key->sec.peer_addr.type == BLE_ADDR_RANDOM) {
        union ble_store_key k = *key;
        k.sec.peer_addr.type = BLE_ADDR_PUBLIC;
        rc = store_read(type, &k, dst);
    } else if (rc == BLE_HS_ENOENT && type == BLE_STORE_OBJ_TYPE_CCCD &&
               key->cccd.peer_addr.type == BLE_ADDR_RANDOM) {
        union ble_store_key k = *key;
        k.cccd.peer_addr.type = BLE_ADDR_PUBLIC;
        rc = store_read(type, &k, dst);
    }
    return rc;
}

/*
 * NimBLE's NVS backend only writes a security entry when the entry count grows, so
 * re-pairing an already bonded peer updates the key in RAM but leaves the old key in
 * flash. After a reboot the Mac's LTK request then fails (EDIV mismatch) and macOS
 * reports "Peer removed pairing information". Delete the old entry first so the
 * write always reaches NVS.
 */
static ble_store_write_fn *store_write;

static int replacing_write(int type, const union ble_store_value *val)
{
    if (type == BLE_STORE_OBJ_TYPE_OUR_SEC || type == BLE_STORE_OBJ_TYPE_PEER_SEC) {
        union ble_store_key key;
        ble_store_key_from_value(type, &key, val);
        ble_hs_cfg.store_delete_cb(type, &key); /* ENOENT for a new peer is fine */
    }
    return store_write(type, val);
}

static void on_sync(void)
{
    ble_hs_util_ensure_addr(0);
    ble_hs_id_infer_auto(0, &own_addr_type);
    uint8_t addr[6] = {0};
    ble_hs_id_copy_addr(own_addr_type, addr, NULL);
    ESP_LOGI(TAG, "本机地址 %02X:%02X:%02X:%02X:%02X:%02X，已保存 %d 个配对", addr[5], addr[4], addr[3],
             addr[2], addr[1], addr[0], bond_count());
    /* ble_store_config_init() sets the callbacks during host start, so wrap them here. */
    if (ble_hs_cfg.store_write_cb != replacing_write) {
        store_write = ble_hs_cfg.store_write_cb;
        ble_hs_cfg.store_write_cb = replacing_write;
    }
    if (ble_hs_cfg.store_read_cb != fixed_read) {
        store_read = ble_hs_cfg.store_read_cb;
        ble_hs_cfg.store_read_cb = fixed_read;
    }
    load_remote();
    if (have_remote) unresolve_remote(&remote_addr);
    if (!have_remote) ESP_LOGI(TAG, "没有遥控器的配对记录：同时按住遥控器 Home 和菜单键约 3 秒进入配对模式");
    scan();
    hid_start(own_addr_type);
}

static void on_reset(int reason)
{
    ESP_LOGE(TAG, "协议栈复位 reason=%d", reason);
}

static void host_task(void *param)
{
    nimble_port_run();
    nimble_port_freertos_deinit();
}

void app_main(void)
{
    esp_err_t ret = nvs_flash_init();
    if (ret == ESP_ERR_NVS_NO_FREE_PAGES || ret == ESP_ERR_NVS_NEW_VERSION_FOUND) {
        ESP_ERROR_CHECK(nvs_flash_erase());
        ret = nvs_flash_init();
    }
    ESP_ERROR_CHECK(ret);
    hid_keymap_load();
    ESP_ERROR_CHECK(nimble_port_init());

    ble_hs_cfg.reset_cb = on_reset;
    ble_hs_cfg.sync_cb = on_sync;
    ble_hs_cfg.store_status_cb = ble_store_util_status_rr;
    /* The remote does LE Legacy Just Works (docs/research.md). */
    ble_hs_cfg.sm_io_cap = BLE_HS_IO_NO_INPUT_OUTPUT;
    ble_hs_cfg.sm_bonding = 1;
    ble_hs_cfg.sm_mitm = 0;
    ble_hs_cfg.sm_sc = 0;
    ble_hs_cfg.sm_our_key_dist = BLE_SM_PAIR_KEY_DIST_ENC | BLE_SM_PAIR_KEY_DIST_ID;
    ble_hs_cfg.sm_their_key_dist = BLE_SM_PAIR_KEY_DIST_ENC | BLE_SM_PAIR_KEY_DIST_ID;

    const esp_timer_create_args_t t = {.callback = on_discover_timeout, .name = "discover"};
    ESP_ERROR_CHECK(esp_timer_create(&t, &discover_timer));
    ble_npl_callout_init(&mic_retry, nimble_port_get_dflt_eventq(), on_mic_retry, NULL);
    hid_init();
    relay_init();
    ble_svc_gap_device_name_set("MiRC Relay");
    ble_store_config_init();
    nimble_port_freertos_init(host_task);
}
