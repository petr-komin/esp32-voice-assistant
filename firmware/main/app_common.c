#include "app_common.h"

#include "battery.h"
#include "dsp.h"
#include "esp_log.h"
#include "esp_task_wdt.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "status_led.h"

#define SETTLE_MS          300
#define CALIBRATION_BLOCKS MS_TO_BLOCKS(500)

static const char *TAG = "app";

#if CONFIG_VT_BATTERY_LIFEPO4
#define BATTERY_CHEMISTRY BATTERY_LIFEPO4
#else
#define BATTERY_CHEMISTRY BATTERY_LIPO
#endif

bool app_battery_empty(int *mv, int *pct)
{
    *mv = -1;
    *pct = 0;
#if CONFIG_VT_BATTERY_GPIO >= 0
    int measured;
    const esp_err_t err = battery_read_mv(&measured);
    if (err == ESP_ERR_NOT_FOUND) {
        ESP_LOGD(TAG, "no battery (%d mV)", measured);
        return false;
    }
    if (err != ESP_OK) {
        return false;
    }
    *mv = measured;
    *pct = battery_percent(BATTERY_CHEMISTRY, measured);
    ESP_LOGI(TAG, "battery %d mV (~%d %%)", measured, *pct);
    return CONFIG_VT_BATTERY_CUTOFF_MV > 0 && measured < CONFIG_VT_BATTERY_CUTOFF_MV;
#else
    return false;
#endif
}

/* tts-clip output: 16 kHz 16-bit mono PCM, see server/cmd/tts-clip. */
/* Symbols the linker generates for EMBED_FILES. */
extern const uint8_t _binary_battery_empty_pcm_start[];
extern const uint8_t _binary_battery_empty_pcm_end[];

#define CLIP_CHUNK_SAMPLES (AUDIO_SAMPLE_RATE_HZ / 10)

void app_play_battery_empty(void)
{
    status_led_set(STATUS_ERROR);
    const int16_t *pcm = (const int16_t *)_binary_battery_empty_pcm_start;
    /* Start and end are separate linker symbols, so compare addresses, not pointers. */
    const uintptr_t bytes =
        (uintptr_t)_binary_battery_empty_pcm_end - (uintptr_t)_binary_battery_empty_pcm_start;
    size_t samples = bytes / sizeof(int16_t);
    /* main has no watchdog subscription; the voice task does. */
    const bool watched = esp_task_wdt_status(NULL) == ESP_OK;
    while (samples > 0) {
        const size_t n = samples < CLIP_CHUNK_SAMPLES ? samples : CLIP_CHUNK_SAMPLES;
        if (audio_speaker_write(pcm, n, IO_TIMEOUT_MS) != ESP_OK) {
            break;
        }
        if (watched) {
            esp_task_wdt_reset();
        }
        pcm += n;
        samples -= n;
    }
    vTaskDelay(pdMS_TO_TICKS(audio_speaker_drain_ms()));
    audio_speaker_idle();
}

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
