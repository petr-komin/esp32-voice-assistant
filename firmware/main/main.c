/*
 * Voice terminal firmware: entry point.
 *
 * Brings up the hardware and starts the application selected in menuconfig.
 * app_main() returns once the application tasks are running.
 */
#include "app_common.h"
#include "audio.h"
#include "battery.h"
#include "esp_app_desc.h"
#include "esp_check.h"
#include "esp_log.h"
#include "esp_system.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "power.h"
#include "sdkconfig.h"
#include "status_led.h"

#if CONFIG_VT_APP_VOICE_CLIENT
#include "device_config.h"
#include "voice_client.h"
#include "wifi_sta.h"
#else
#include "echo.h"
#endif

static const char *TAG = "main";

static esp_err_t init_hardware(void)
{
    const status_led_config_t led_cfg = {
        .green_gpio = CONFIG_VT_LED_GREEN_GPIO,
        .yellow_gpio = CONFIG_VT_LED_YELLOW_GPIO,
        .red_gpio = CONFIG_VT_LED_RED_GPIO,
    };
    ESP_RETURN_ON_ERROR(status_led_init(&led_cfg), TAG, "LEDs");
    status_led_set(STATUS_BOOTING);

    ESP_RETURN_ON_ERROR(power_init(CONFIG_VT_WAKE_GPIO), TAG, "wake switch");

    const audio_speaker_config_t speaker_cfg = {
        .bclk_gpio = CONFIG_VT_SPEAKER_BCLK_GPIO,
        .ws_gpio = CONFIG_VT_SPEAKER_WS_GPIO,
        .data_gpio = CONFIG_VT_SPEAKER_DATA_GPIO,
        .sd_gpio = CONFIG_VT_SPEAKER_SD_GPIO,
        .volume_pct = CONFIG_VT_SPEAKER_VOLUME_PCT,
    };
    ESP_RETURN_ON_ERROR(audio_speaker_init(&speaker_cfg), TAG, "speaker");

    const audio_mic_config_t mic_cfg = {
        .bclk_gpio = CONFIG_VT_MIC_BCLK_GPIO,
        .ws_gpio = CONFIG_VT_MIC_WS_GPIO,
        .data_gpio = CONFIG_VT_MIC_DATA_GPIO,
#ifdef CONFIG_VT_MIC_RIGHT_SLOT
        .right_slot = true,
#else
        .right_slot = false,
#endif
        .gain_shift = CONFIG_VT_MIC_GAIN_SHIFT,
    };
    ESP_RETURN_ON_ERROR(audio_mic_init(&mic_cfg), TAG, "microphone");

#if CONFIG_VT_BATTERY_GPIO >= 0
    ESP_RETURN_ON_ERROR(battery_init(CONFIG_VT_BATTERY_GPIO, CONFIG_VT_BATTERY_DIVIDER_X100), TAG,
                        "battery");
#endif
    return ESP_OK;
}

#if CONFIG_VT_APP_VOICE_CLIENT
static device_config_t s_config; /* referenced by the voice client for its lifetime */

static esp_err_t start_app(void)
{
    ESP_RETURN_ON_ERROR(device_config_load(&s_config), TAG, "configuration");
    ESP_RETURN_ON_ERROR(wifi_sta_start(s_config.wifi_ssid, s_config.wifi_password), TAG, "Wi-Fi");
    return voice_client_start(&s_config);
}
#else
static esp_err_t start_app(void)
{
    return echo_start();
}
#endif

void app_main(void)
{
    const esp_app_desc_t *app = esp_app_get_description();
    ESP_LOGI(TAG, "%s %s (ESP-IDF %s), reset reason %d", app->project_name, app->version,
             app->idf_ver, (int)esp_reset_reason());

    esp_err_t err = init_hardware();
    int battery_mv;
    int battery_pct;
    if (err == ESP_OK && app_battery_empty(&battery_mv, &battery_pct)) {
        /* Measured before Wi-Fi starts, so the cell is not under load yet. */
        ESP_LOGW(TAG, "battery empty (%d mV), back to sleep", battery_mv);
        app_play_battery_empty();
        status_led_set(STATUS_OFF);
        audio_sleep();
        power_deep_sleep();
    }
    if (err == ESP_OK) {
        err = start_app();
    }
    if (err != ESP_OK) {
        /* Leave the red LED on; restarting would not fix wiring or provisioning. */
        ESP_LOGE(TAG, "start-up failed: %s", esp_err_to_name(err));
        status_led_set(STATUS_ERROR);
    }
}
