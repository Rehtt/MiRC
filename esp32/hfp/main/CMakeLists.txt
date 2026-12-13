idf_component_register(SRCS "main.c" "remote.c" "audio.c" "receiver.c" "../../main/hid_keymap.c"
                       INCLUDE_DIRS "." "../../main"
                       PRIV_REQUIRES bt nvs_flash esp_timer)
