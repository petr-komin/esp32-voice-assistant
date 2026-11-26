idf_component_register(SRCS "main.c" "app_common.c" "echo.c" "voice_client.c"
                       INCLUDE_DIRS "."
                       EMBED_FILES "clips/battery_empty.pcm"
                       PRIV_REQUIRES audio dsp vad status_led power battery protocol device_config wifi_sta
                                     espressif__esp_websocket_client mbedtls esp_ringbuf
                                     esp_app_format esp_system esp_wifi)

target_compile_options(${COMPONENT_LIB} PRIVATE ${VT_STRICT_WARNINGS})
