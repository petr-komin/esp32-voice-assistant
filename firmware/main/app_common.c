#include "app_common.h"

#include "dsp.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

#define SETTLE_MS          300
#define CALIBRATION_BLOCKS MS_TO_BLOCKS(500)

vad_config_t app_vad_config(void)
{
    const vad_config_t cfg = {
        .start_factor = (float)CONFIG_VT_VAD_START_FACTOR_X10 / 10.0f,
        .stop_factor = (float)CONFIG_VT_VAD_STOP_FACTOR_X10 / 10.0f,
        .min_level = (float)CONFIG_VT_VAD_MIN_LEVEL,
        .start_blocks = MS_TO_BLOCKS(CONFIG_VT_VAD_START_MS),
        .hang_blocks = HANG_BLOCKS,
    };
    return cfg;
}

esp_err_t app_calibrate_noise(vad_t *vad, int16_t block[BLOCK_SAMPLES])
{
    for (int i = 0; i < MS_TO_BLOCKS(SETTLE_MS); i++) {
        esp_err_t err = audio_mic_read(block, BLOCK_SAMPLES, IO_TIMEOUT_MS);
        if (err != ESP_OK) {
            return err;
        }
    }
    for (int i = 0; i < CALIBRATION_BLOCKS; i++) {
        esp_err_t err = audio_mic_read(block, BLOCK_SAMPLES, IO_TIMEOUT_MS);
        if (err != ESP_OK) {
            return err;
        }
        vad_process(vad, dsp_rms(block, BLOCK_SAMPLES));
    }
    return ESP_OK;
}
