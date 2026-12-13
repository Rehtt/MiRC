#pragma once
#include <stdbool.h>
#include <stdint.h>
#include "esp_hf_client_api.h"
#include "battery.h"

void remote_init(void);
void battery_update(uint8_t level);
void receiver_battery(uint8_t level);
void send_keys(const uint8_t keys[8]);
void audio_init(void);
void audio_state(const esp_hf_client_cb_param_t *param);
void audio_press(bool down);
void audio_frame(const uint8_t report[60]);

void receiver_init(void);
bool receiver_send(uint8_t type, const uint8_t *data, uint8_t len);
