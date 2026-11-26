idf_component_register(SRCS "battery.c" "battery_level.c"
                       INCLUDE_DIRS "include"
                       PRIV_REQUIRES esp_adc)

target_compile_options(${COMPONENT_LIB} PRIVATE ${VT_STRICT_WARNINGS})
