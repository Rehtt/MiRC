#pragma once
#include <stdint.h>

#define HID_MAP_WRITE 5
#define HID_MAP_SIZE (2 + 12 * 4) // command, request ID, 12 bindings

void hid_keymap_load(void);
uint8_t hid_keymap_write(const uint8_t request[HID_MAP_SIZE]);
void key_reports(const uint8_t remote[8], uint8_t kb[8], uint8_t cc[2]);
