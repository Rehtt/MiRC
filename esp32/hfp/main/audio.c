// BLE carries one 57-byte mSBC frame per report. Bluedroid supplies the new H2
// sequence number and padding. Pace the uplink from the SCO receive callback.
#include <stdatomic.h>
#include <string.h>
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "esp_log.h"
#include "esp_timer.h"
#include "bridge.h"

static const char *TAG = "audio";
static const uint8_t silence[ESP_HF_MSBC_ENCODED_FRAME_SIZE] = {
    0xad, 0, 0, 0xc5, 0, 0, 0, 0, 0x77, 0x6d, 0xb6, 0xdd,
    0xdb, 0x6d, 0xb7, 0x76, 0xdb, 0x6d, 0xdd, 0xb6, 0xdb, 0x77,
    0x6d, 0xb6, 0xdd, 0xdb, 0x6d, 0xb7, 0x76, 0xdb, 0x6d, 0xdd,
    0xb6, 0xdb, 0x77, 0x6d, 0xb6, 0xdd, 0xdb, 0x6d, 0xb7, 0x76,
    0xdb, 0x6d, 0xdd, 0xb6, 0xdb, 0x77, 0x6d, 0xb6, 0xdd, 0xdb,
    0x6d, 0xb7, 0x76, 0xdb, 0x6c
};
static QueueHandle_t frames;
static atomic_bool streaming, playing, held;
static atomic_uint sent, underruns, failures;
static unsigned received, gaps, dropped;
static int last_seq;
static int64_t pressed_at;

void audio_init(void)
{
    frames = xQueueCreate(48, sizeof(silence));
    ESP_ERROR_CHECK(frames ? ESP_OK : ESP_ERR_NO_MEM);
}

static void sco(esp_hf_sync_conn_hdl_t handle, esp_hf_audio_buff_t *in, bool bad)
{
    // Discard speaker audio, including bad packets. Each callback is a clock tick.
    esp_hf_client_audio_buff_free(in);
    if (!streaming) return;
    esp_hf_audio_buff_t *out = esp_hf_client_audio_buff_alloc(sizeof(silence));
    if (!out) {
        failures++;
        return;
    }
    out->data_len = sizeof(silence);
    bool voice = playing && xQueueReceive(frames, out->data, 0);
    if (!voice) {
        if (held && playing) underruns++;
        memcpy(out->data, silence, sizeof(silence));
    }
    if (esp_hf_client_audio_data_send(handle, out) != ESP_OK) {
        failures++;
        esp_hf_client_audio_buff_free(out);
    } else if (voice) {
        sent++;
    }
}

void audio_state(const esp_hf_client_cb_param_t *p)
{
    streaming = false;
    playing = false;
    xQueueReset(frames);
    if (p->audio_stat.state == ESP_HF_CLIENT_AUDIO_STATE_CONNECTED_MSBC &&
        p->audio_stat.preferred_frame_size == sizeof(silence)) {
        streaming = esp_hf_client_register_audio_data_callback(sco) == ESP_OK;
        ESP_LOGI(TAG, "mSBC 16 kHz, ready=%d", (int)streaming);
    } else if (p->audio_stat.state == ESP_HF_CLIENT_AUDIO_STATE_CONNECTED) {
        ESP_LOGW(TAG, "CVSD unsupported, select a wideband HFP input");
    } else if (p->audio_stat.state == ESP_HF_CLIENT_AUDIO_STATE_DISCONNECTED) {
        ESP_LOGI(TAG, "SCO closed, sent=%u errors=%u", (unsigned)sent, (unsigned)failures);
    }
}

void audio_press(bool down)
{
    if (held == down) return;
    held = down;
    if (down) {
        playing = false;
        xQueueReset(frames);
        sent = underruns = failures = 0;
        received = gaps = dropped = 0;
        last_seq = -1;
        pressed_at = esp_timer_get_time();
        ESP_LOGI(TAG, "press, HFP input active=%d", (int)streaming);
    } else {
        playing = true; // Drain short utterances too.
        ESP_LOGI(TAG, "release %lld ms, BLE=%u gaps=%u dropped=%u sent=%u pending=%u underruns=%u errors=%u",
                 (esp_timer_get_time() - pressed_at) / 1000, received, gaps, dropped,
                 (unsigned)sent, uxQueueMessagesWaiting(frames), (unsigned)underruns, (unsigned)failures);
    }
}

void audio_frame(const uint8_t report[60])
{
    if (!held) return;
    received++;
    int seq = ((report[1] >> 6) & 2) | ((report[1] >> 4) & 1);
    if (last_seq >= 0) gaps += (seq - last_seq + 3) & 3;
    last_seq = seq;
    if (!streaming) return;
    if (report[0] != 1 || report[2] != 0xad || !xQueueSend(frames, report + 2, 0)) {
        dropped++;
        return;
    }
    // Buffer 120 ms to absorb bursts while BLE and eSCO share the controller.
    if (!playing && uxQueueMessagesWaiting(frames) >= 16) playing = true;
}
