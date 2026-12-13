#pragma once
#include <stdint.h>

void hid_init(void);                        /* register GATT services, before the host starts */
void hid_battery(uint8_t level);
uint8_t hid_battery_level(void);
void hid_start(uint8_t own_addr_type);      /* start advertising to the Mac, from the sync callback */
void hid_send_keys(const uint8_t remote[8]); /* forward one 8-byte remote key report */
