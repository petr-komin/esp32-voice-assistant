/*
 * Voice client: streams speech to the voice service and plays the reply.
 *
 * Tasks:
 *   app     microphone + VAD + protocol state machine (owns all state)
 *   ws      esp_websocket_client; parses control messages into a queue and
 *           pushes reply audio into the playback ring buffer
 *   player  ring buffer -> I2S speaker
 *
 * Protocol: docs/protocol.md.
 */
#pragma once

#include "device_config.h"
#include "esp_err.h"

/**
 * Start the client. Wi-Fi must already be started; @p cfg must stay valid.
 * Audio and LEDs must be initialised.
 */
esp_err_t voice_client_start(const device_config_t *cfg);
