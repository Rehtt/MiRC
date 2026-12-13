idf_component_register(SRCS "main.c" "hid.c" "relay.c" "hid_keymap.c"
                       INCLUDE_DIRS "."
                       PRIV_REQUIRES bt nvs_flash esp_timer)
