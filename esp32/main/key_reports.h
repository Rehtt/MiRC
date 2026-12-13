#pragma once
#include <stdint.h>
#include <string.h>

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

static inline void key_reports(const uint8_t remote[8], uint8_t kb[8], uint8_t cc[2])
{
    memset(kb, 0, 8);
    memset(cc, 0, 2);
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
}
