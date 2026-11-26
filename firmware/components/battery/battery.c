#include "battery.h"

#include "esp_adc/adc_cali.h"
#include "esp_adc/adc_cali_scheme.h"
#include "esp_adc/adc_oneshot.h"
#include "esp_check.h"
#include "esp_log.h"

static const char *TAG = "battery";

#define SAMPLES 16

static adc_oneshot_unit_handle_t s_adc;
static adc_cali_handle_t s_cali;
static adc_channel_t s_channel;
static unsigned s_divider_x100;

esp_err_t battery_init(int gpio, unsigned divider_x100)
{
    ESP_RETURN_ON_FALSE(s_adc == NULL, ESP_ERR_INVALID_STATE, TAG, "already initialised");
    ESP_RETURN_ON_FALSE(divider_x100 >= 100, ESP_ERR_INVALID_ARG, TAG, "divider below 1");

    adc_unit_t unit;
    ESP_RETURN_ON_ERROR(adc_oneshot_io_to_channel(gpio, &unit, &s_channel), TAG,
                        "GPIO %d has no ADC", gpio);
    ESP_RETURN_ON_FALSE(unit == ADC_UNIT_1, ESP_ERR_INVALID_ARG, TAG,
                        "GPIO %d is on ADC2, which Wi-Fi blocks; use GPIO 32-39", gpio);

    const adc_oneshot_unit_init_cfg_t unit_cfg = {.unit_id = ADC_UNIT_1};
    ESP_RETURN_ON_ERROR(adc_oneshot_new_unit(&unit_cfg, &s_adc), TAG, "ADC unit");

    /* 12 dB attenuation measures up to about 3.1 V; a full cell gives 1.7-2.1 V. */
    const adc_oneshot_chan_cfg_t chan_cfg = {
        .atten = ADC_ATTEN_DB_12,
        .bitwidth = ADC_BITWIDTH_DEFAULT,
    };
    esp_err_t err = adc_oneshot_config_channel(s_adc, s_channel, &chan_cfg);
    if (err == ESP_OK) {
        /* Uses the reference voltage burned into eFuse at the factory. */
        const adc_cali_line_fitting_config_t cali_cfg = {
            .unit_id = ADC_UNIT_1,
            .atten = ADC_ATTEN_DB_12,
            .bitwidth = ADC_BITWIDTH_DEFAULT,
            .default_vref = 1100,
        };
        err = adc_cali_create_scheme_line_fitting(&cali_cfg, &s_cali);
    }
    if (err != ESP_OK) {
        adc_oneshot_del_unit(s_adc);
        s_adc = NULL;
        ESP_LOGE(TAG, "init failed: %s", esp_err_to_name(err));
        return err;
    }

    s_divider_x100 = divider_x100;
    ESP_LOGI(TAG, "GPIO %d (ADC1 channel %d), divider %u.%02u", gpio, (int)s_channel,
             divider_x100 / 100, divider_x100 % 100);
    return ESP_OK;
}

esp_err_t battery_read_mv(int *mv)
{
    ESP_RETURN_ON_FALSE(s_adc != NULL, ESP_ERR_INVALID_STATE, TAG, "not initialised");

    int sum = 0;
    for (int i = 0; i < SAMPLES; i++) {
        int raw;
        ESP_RETURN_ON_ERROR(adc_oneshot_read(s_adc, s_channel, &raw), TAG, "read");
        sum += raw;
    }
    int pin_mv;
    ESP_RETURN_ON_ERROR(adc_cali_raw_to_voltage(s_cali, sum / SAMPLES, &pin_mv), TAG,
                        "calibration");

    *mv = (int)((long)pin_mv * (long)s_divider_x100 / 100);
    return *mv < BATTERY_ABSENT_MV ? ESP_ERR_NOT_FOUND : ESP_OK;
}
