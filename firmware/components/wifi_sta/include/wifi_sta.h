/*
 * Wi-Fi station: connects to one access point and reconnects with
 * exponential back-off when the link drops. While connected, the signal
 * strength is logged every few seconds.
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

/** Signal strength of the current access point. @return false if not connected. */
bool wifi_sta_rssi(int *rssi_dbm);

/** Disconnect and switch the radio off, e.g. before deep sleep. No reconnects follow. */
void wifi_sta_stop(void);

#ifdef __cplusplus
}
#endif
