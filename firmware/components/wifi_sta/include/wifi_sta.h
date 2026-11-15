/*
 * Wi-Fi station: connects to one access point and reconnects with
 * exponential back-off when the link drops.
 */
#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

/** Start Wi-Fi in station mode. Requires NVS to be initialised. */
esp_err_t wifi_sta_start(const char *ssid, const char *password);

/** Block until an IP address is assigned. @return true if connected in time. */
bool wifi_sta_wait_connected(uint32_t timeout_ms);

bool wifi_sta_is_connected(void);

#ifdef __cplusplus
}
#endif
