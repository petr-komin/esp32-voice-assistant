/*
 * Per-device configuration provisioned into the NVS partition by
 * scripts/provision.sh. Nothing secret is compiled into the firmware image.
 */
#pragma once

#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

#define DEVICE_CONFIG_NAMESPACE "vt"

typedef struct {
    char wifi_ssid[33];     /**< 802.11 SSID, max 32 bytes */
    char wifi_password[65]; /**< WPA2 passphrase, max 64 */
    char server_uri[128];   /**< ws:// or wss:// URI of the voice service */
    char device_id[33];
    char token[65];
} device_config_t;

/**
 * Initialise NVS and load the configuration.
 *
 * @return ESP_OK; ESP_ERR_NOT_FOUND if the device has not been provisioned;
 *         another error if NVS is damaged.
 */
esp_err_t device_config_load(device_config_t *cfg);

#ifdef __cplusplus
}
#endif
