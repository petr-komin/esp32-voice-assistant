#include "power.h"

#include <stdatomic.h>
#include <stdbool.h>

#include "driver/gpio.h"
#include "driver/rtc_io.h"
#include "esp_check.h"
#include "esp_log.h"
#include "esp_sleep.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

static const char *TAG = "power";

/* Before sleeping, give a bouncing switch this long to open again. */
#define SETTLE_MS      500
#define SETTLE_POLL_MS 10

/* Survives deep sleep: how many times the device has been woken by shaking. */
static RTC_DATA_ATTR uint32_t s_wake_count;

static int s_wake_gpio = -1;
static power_wake_t s_cause = POWER_WAKE_POWER_ON;
static _Atomic int64_t s_last_activity_us;

static void IRAM_ATTR on_switch(void *arg)
{
    (void)arg;
    atomic_store(&s_last_activity_us, esp_timer_get_time());
}

esp_err_t power_init(int wake_gpio)
{
    ESP_RETURN_ON_FALSE(s_wake_gpio < 0, ESP_ERR_INVALID_STATE, TAG, "already initialised");
    ESP_RETURN_ON_FALSE(rtc_gpio_is_valid_gpio(wake_gpio), ESP_ERR_INVALID_ARG, TAG,
                        "GPIO %d cannot wake from deep sleep (not an RTC GPIO)", wake_gpio);

    const uint32_t causes = esp_sleep_get_wakeup_causes();
    if (causes & (1UL << ESP_SLEEP_WAKEUP_EXT0)) {
        s_cause = POWER_WAKE_SHAKE;
        s_wake_count++;
    } else if (causes & ~(1UL << ESP_SLEEP_WAKEUP_UNDEFINED)) {
        s_cause = POWER_WAKE_OTHER;
    } else {
        s_cause = POWER_WAKE_POWER_ON;
        s_wake_count = 0;
    }

    /* After deep sleep the pin is still routed to the RTC domain. */
    ESP_RETURN_ON_ERROR(rtc_gpio_deinit(wake_gpio), TAG, "release RTC pin");
    const gpio_config_t io = {
        .pin_bit_mask = 1ULL << wake_gpio,
        .mode = GPIO_MODE_INPUT,
        .pull_up_en = GPIO_PULLUP_ENABLE,
        .intr_type = GPIO_INTR_NEGEDGE,
    };
    ESP_RETURN_ON_ERROR(gpio_config(&io), TAG, "wake pin");
    esp_err_t err = gpio_install_isr_service(0);
    ESP_RETURN_ON_FALSE(err == ESP_OK || err == ESP_ERR_INVALID_STATE, err, TAG, "ISR service");
    ESP_RETURN_ON_ERROR(gpio_isr_handler_add(wake_gpio, on_switch, NULL), TAG, "wake ISR");

    s_wake_gpio = wake_gpio;
    power_activity();
    ESP_LOGI(TAG, "wake switch on GPIO %d; started by %s (shake wake-ups since power-on: %lu)",
             wake_gpio,
             s_cause == POWER_WAKE_SHAKE    ? "shaking"
             : s_cause == POWER_WAKE_OTHER ? "other wake-up"
                                            : "power-on/reset",
             (unsigned long)s_wake_count);
    return ESP_OK;
}

power_wake_t power_wake_cause(void)
{
    return s_cause;
}

void power_activity(void)
{
    atomic_store(&s_last_activity_us, esp_timer_get_time());
}

uint32_t power_idle_ms(void)
{
    return (uint32_t)((esp_timer_get_time() - atomic_load(&s_last_activity_us)) / 1000);
}

void power_deep_sleep(void)
{
    if (s_wake_gpio < 0) {
        ESP_LOGE(TAG, "deep sleep without a wake pin; restarting instead");
        esp_restart();
    }
    gpio_isr_handler_remove(s_wake_gpio);

    /* A closed switch would wake the chip at once; wait for it to open. */
    int64_t waited = 0;
    while (gpio_get_level(s_wake_gpio) == 0 && waited < SETTLE_MS) {
        vTaskDelay(pdMS_TO_TICKS(SETTLE_POLL_MS));
        waited += SETTLE_POLL_MS;
    }
    /* Still closed: a tilt switch resting closed. Wake when it opens instead. */
    const int wake_level = gpio_get_level(s_wake_gpio) == 0 ? 1 : 0;

    ESP_ERROR_CHECK(rtc_gpio_init(s_wake_gpio));
    ESP_ERROR_CHECK(rtc_gpio_set_direction(s_wake_gpio, RTC_GPIO_MODE_INPUT_ONLY));
    /* ext0 keeps the RTC peripherals powered, so the internal pull-up stays on. */
    ESP_ERROR_CHECK(rtc_gpio_pullup_en(s_wake_gpio));
    ESP_ERROR_CHECK(rtc_gpio_pulldown_dis(s_wake_gpio));
    ESP_ERROR_CHECK(esp_sleep_enable_ext0_wakeup(s_wake_gpio, wake_level));

    ESP_LOGI(TAG, "deep sleep, wake on GPIO %d level %d", s_wake_gpio, wake_level);
    esp_deep_sleep_start();
}
