#pragma once
#include <stdint.h>

// Xiaomi remote: Battery Service 0x180F, Battery Level 0x2A19, then its CCCD.
#define BATTERY_HANDLE 0x0010
#define BATTERY_CCCD (BATTERY_HANDLE + 1)
#define BATTERY_MESSAGE 6
#define BATTERY_UNKNOWN UINT8_MAX
#define BATTERY_REFRESH_US (300LL * 1000000)
