idf_component_register(SRCS "protocol.c"
                       INCLUDE_DIRS "include"
                       PRIV_REQUIRES espressif__cjson)

target_compile_options(${COMPONENT_LIB} PRIVATE ${VT_STRICT_WARNINGS})
