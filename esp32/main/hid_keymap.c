// Both transports process key reports and mapping writes on their Bluetooth host task.
#include <stdbool.h>
#include <string.h>
#include "esp_log.h"
#include "nvs.h"
#include "hid_keymap.h"

typedef struct {
    uint8_t remote, modifiers, key, consumer;
} binding_t;

// Wire order matches remoteButtons in mac/keymap.go. Compiled defaults apply on first boot.
static binding_t bindings[] = {
    {0x52, 0, 0x52, 0}, {0x51, 0, 0x51, 0}, {0x50, 0, 0x50, 0}, {0x4F, 0, 0x4F, 0},
    {0x28, 0, 0x28, 0}, {0xF1, 0, 0x29, 0}, {0x4A, 0, 0x4A, 0}, {0x65, 0, 0, 0},
    {0x80, 0, 0, 0xE9}, {0x81, 0, 0, 0xEA}, {0x66, 0, 0, 0}, {0x3E, 0, 0, 0},
};
_Static_assert(sizeof(bindings) + 2 == HID_MAP_SIZE, "HID mapping packet size");
static const char *TAG = "hid-map";

static bool valid(const binding_t *map)
{
    for (size_t i = 0; i < sizeof(bindings) / sizeof(bindings[0]); i++) {
        binding_t b = map[i];
        if (b.remote != bindings[i].remote || (b.modifiers & 0xF0)) return false;
        if (b.key && (b.key < 4 || b.key > 0x65)) return false;
        switch (b.consumer) {
        case 0: break;
        case 0xB5: case 0xB6: case 0xCD: case 0xE2: case 0xE9: case 0xEA:
            if (b.key || b.modifiers) return false;
            break;
        default: return false;
        }
    }
    return true;
}

void hid_keymap_load(void)
{
    nvs_handle_t h;
    esp_err_t err = nvs_open("mirc", NVS_READONLY, &h);
    if (err == ESP_OK) {
        binding_t saved[sizeof(bindings) / sizeof(bindings[0])];
        size_t n = sizeof(saved);
        err = nvs_get_blob(h, "hid_v1", saved, &n);
        nvs_close(h);
        if (err == ESP_OK && n == sizeof(saved) && valid(saved)) {
            memcpy(bindings, saved, n);
            ESP_LOGI(TAG, "loaded from NVS");
            return;
        }
    }
    if (err != ESP_ERR_NVS_NOT_FOUND) ESP_LOGW(TAG, "using defaults, invalid or unreadable mapping");
}

uint8_t hid_keymap_write(const uint8_t request[HID_MAP_SIZE])
{
    binding_t next[sizeof(bindings) / sizeof(bindings[0])];
    memcpy(next, request + 2, sizeof(next));
    if (request[0] != HID_MAP_WRITE || !valid(next)) return 1;
    nvs_handle_t h;
    esp_err_t err = nvs_open("mirc", NVS_READWRITE, &h);
    if (err == ESP_OK) {
        err = nvs_set_blob(h, "hid_v1", next, sizeof(next));
        if (err == ESP_OK) err = nvs_commit(h);
        nvs_close(h);
    }
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "save failed: %s", esp_err_to_name(err));
        return 2;
    }
    memcpy(bindings, next, sizeof(next));
    ESP_LOGI(TAG, "saved to NVS");
    return 0;
}

void key_reports(const uint8_t remote[8], uint8_t kb[8], uint8_t cc[2])
{
    memset(kb, 0, 8);
    memset(cc, 0, 2);
    int n = 2;
    for (int i = 2; i < 8; i++) {
        if (!remote[i]) continue;
        for (size_t j = 0; j < sizeof(bindings) / sizeof(bindings[0]); j++) {
            binding_t b = bindings[j];
            if (b.remote != remote[i]) continue;
            kb[0] |= b.modifiers;
            if (b.key && !memchr(kb + 2, b.key, n - 2)) kb[n++] = b.key;
            if (!cc[0]) cc[0] = b.consumer;
            break;
        }
    }
}
