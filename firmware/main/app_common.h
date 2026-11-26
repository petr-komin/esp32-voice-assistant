/*
 * Audio framing and voice-activity settings shared by the applications.
 */
#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "audio.h"
#include "esp_err.h"
#include "sdkconfig.h"
#include "vad.h"

/* The microphone is processed in 20 ms blocks. */
#define BLOCK_MS         20
#define BLOCK_SAMPLES    (AUDIO_SAMPLE_RATE_HZ * BLOCK_MS / 1000)
#define MS_TO_BLOCKS(ms) (((ms) + BLOCK_MS - 1) / BLOCK_MS)

#define PREROLL_BLOCKS    MS_TO_BLOCKS(CONFIG_VT_VAD_PREROLL_MS)
#define MIN_SPEECH_BLOCKS MS_TO_BLOCKS(CONFIG_VT_VAD_MIN_SPEECH_MS)
#define HANG_BLOCKS       MS_TO_BLOCKS(CONFIG_VT_VAD_HANG_MS)

/* After playback the room still echoes; ignore the microphone for a moment. */
#define ECHO_GUARD_MS 300
#define IO_TIMEOUT_MS 1000

/**
 * Measure the battery and log it. @return true if a battery is fitted and
 * below the cut-off voltage from menuconfig; @p mv gets the voltage, or -1
 * without a battery, and @p pct the estimated charge. Always false when no
 * divider is configured.
 */
bool app_battery_empty(int *mv, int *pct);

/**
 * Say "my battery is empty" from a clip built into the firmware (no network
 * needed), with the red LED on. Blocks until the clip has played out.
 */
void app_play_battery_empty(void);

/** VAD settings from menuconfig. */
vad_config_t app_vad_config(void);

/**
 * Learn the room noise floor. The first 300 ms after power-up are discarded:
 * the microphone and the DC blocker are still settling and read far too loud.
 */
esp_err_t app_calibrate_noise(vad_t *vad, int16_t block[BLOCK_SAMPLES]);
