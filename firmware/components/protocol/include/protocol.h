/*
 * Device <-> server control messages (JSON in WebSocket text frames).
 * See docs/protocol.md.
 *
 * Depends only on cJSON, so it is unit-tested on the host.
 */
#pragma once

#include <stdbool.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

#define PROTO_AUDIO_FORMAT "pcm16"

typedef enum {
    PROTO_MSG_UNKNOWN,
    PROTO_MSG_ACK,
    PROTO_MSG_THINKING,
    PROTO_MSG_AUDIO_START,
    PROTO_MSG_DONE,
    PROTO_MSG_ERROR,
    PROTO_MSG_READY,
} proto_msg_type_t;

/** Battery state sent in hello and start; mv < 0 means no battery (USB power). */
typedef struct {
    int mv;
    int pct; /**< estimated charge, 0..100 */
} proto_battery_t;

typedef struct {
    proto_msg_type_t type;
    char code[24];   /**< error code (PROTO_MSG_ERROR), empty otherwise */
    char format[8];  /**< audio format (PROTO_MSG_AUDIO_START) */
    int rate;        /**< sample rate (PROTO_MSG_AUDIO_START), 0 if absent */
    char action[24]; /**< action.name of PROTO_MSG_DONE ("answer", "sleep", ...) */
} proto_msg_t;

/**
 * Parse a server message.
 *
 * @return false if the text is not a JSON object with a string "type";
 *         an unrecognised type parses as PROTO_MSG_UNKNOWN.
 */
bool proto_parse(const char *json, size_t len, proto_msg_t *out);

/** Longest control message the device accepts. */
#define PROTO_RX_MAX 256

/**
 * Collects a control message that arrives in pieces. A WebSocket frame is
 * delivered in parts whenever it crosses a TLS record boundary, however short
 * it is: behind a proxy even a 60-byte message can come in two reads.
 */
typedef struct {
    char buf[PROTO_RX_MAX];
    size_t len;
} proto_rx_t;

typedef enum {
    PROTO_RX_PARTIAL,  /**< more of the message is to come */
    PROTO_RX_COMPLETE, /**< rx->buf holds the whole message, rx->len bytes */
    PROTO_RX_INVALID,  /**< too long, or a piece is missing; message dropped */
} proto_rx_result_t;

/**
 * Add the piece that starts at @p offset of a message @p total bytes long.
 * Offset 0 starts a new message and discards an unfinished one.
 */
proto_rx_result_t proto_rx_feed(proto_rx_t *rx, const char *data, size_t len, size_t offset,
                                size_t total);

/*
 * Builders write a NUL-terminated JSON object into buf and return its length,
 * or -1 if it does not fit or an argument is invalid. String values are
 * escaped, so any device id or token is safe to pass.
 */
/* A NULL battery, or one with mv < 0, leaves the battery fields out. */
int proto_build_hello(char *buf, size_t size, const char *device, const char *token, const char *fw,
                      const proto_battery_t *battery);
int proto_build_start(char *buf, size_t size, int rate, const proto_battery_t *battery);
int proto_build_end(char *buf, size_t size);
/* The device is about to sleep; the server answers with a spoken goodbye. */
int proto_build_sleep(char *buf, size_t size);

#ifdef __cplusplus
}
#endif
