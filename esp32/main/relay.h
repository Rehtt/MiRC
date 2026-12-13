#pragma once
#include <stdbool.h>
#include <stdint.h>
#include "host/ble_gap.h"

void relay_init(void);                                    /* register the custom service */
void relay_battery(uint8_t level);
void relay_key(const uint8_t report[8]);                  /* raw 8-byte key report */
void relay_voice(bool on);                                /* voice key start / end */
void relay_audio(const uint8_t frame[60]);                /* one raw 60-byte audio frame */
bool relay_on_subscribe(const struct ble_gap_event *event); /* true if the event was ours */
void relay_on_disconnect(uint16_t conn);
