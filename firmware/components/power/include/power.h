/*
 * Power management: deep sleep and wake-up by shaking.
 *
 * A vibration switch (normally open, e.g. SW-18010P) between an RTC-capable
 * GPIO and GND wakes the chip from deep sleep through ext0. The pin has a
 * pull-up, so a closed switch reads 0. While awake, every closure counts as
 * activity and postpones the next sleep.
 *
 * A tilt switch that stays closed works too: if the pin is still low when the
 * device goes to sleep, it wakes on the opposite level, i.e. on any change.
 */
#pragma once

#include <stdint.h>

#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

typedef enum {
    POWER_WAKE_POWER_ON, /**< power-up, reset button or a crash */
    POWER_WAKE_SHAKE,    /**< woken from deep sleep by the switch */
    POWER_WAKE_OTHER,
} power_wake_t;

/** Set up the wake-up pin (must be an RTC GPIO) and log why the chip started. */
esp_err_t power_init(int wake_gpio);

power_wake_t power_wake_cause(void);

/** Restart the idle timer, e.g. when the application changes state. */
void power_activity(void);

/** Milliseconds since the last switch closure or power_activity() call. */
uint32_t power_idle_ms(void);

/**
 * Enter deep sleep until the switch closes. Peripherals (Wi-Fi, audio, LEDs)
 * must be shut down by the caller first. Does not return: the chip boots
 * again from the start when it wakes.
 */
void power_deep_sleep(void) __attribute__((noreturn));

#ifdef __cplusplus
}
#endif
