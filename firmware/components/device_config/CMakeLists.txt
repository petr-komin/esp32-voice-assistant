idf_component_register(SRCS "device_config.c"
                       INCLUDE_DIRS "include"
                       PRIV_REQUIRES nvs_flash)

target_compile_options(${COMPONENT_LIB} PRIVATE ${VT_STRICT_WARNINGS})
