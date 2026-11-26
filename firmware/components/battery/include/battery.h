/*
 * Battery voltage, measured on an ADC1 pin through a resistor divider.
 *
 *   battery + ── R1 ──┬── GPIO (ADC1)
 *                      ├── 100 nF ── GND
 *                      └── R2 ──── GND
 *
 * With R1 = R2 = 1 MOhm the divider draws about 2 uA from the cell;
 * the capacitor supplies the ADC sampling current that the high-impedance
 * divider cannot. ADC2 is not used: it is unavailable while Wi-Fi runs.
 */
#pragma once

#include "battery_level.h"
#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

/* Below this the pin reads no battery (USB power only, divider to GND); well
 * under the 2.5 V at which a LiFePO4 protection circuit disconnects. */
#define BATTERY_ABSENT_MV 1500

/**
 * @param gpio          ADC1 pin (32-39 on the ESP32)
 * @param divider_x100  (R1 + R2) / R2 * 100, e.g. 200 for two equal resistors
 */
esp_err_t battery_init(int gpio, unsigned divider_x100);

/**
 * Battery voltage in millivolts, averaged over several samples.
 *
 * @return ESP_OK, ESP_ERR_NOT_FOUND if no battery is connected, or an ADC error.
 */
esp_err_t battery_read_mv(int *mv);

#ifdef __cplusplus
}
#endif
