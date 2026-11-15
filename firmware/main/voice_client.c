#include "voice_client.h"

#include <stdatomic.h>
#include <stdbool.h>
#include <string.h>

#include "app_common.h"
#include "dsp.h"
#include "esp_app_desc.h"
#include "esp_check.h"
#include "esp_crt_bundle.h"
#include "esp_log.h"
#include "esp_task_wdt.h"
#include "esp_websocket_client.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/ringbuf.h"
#include "freertos/task.h"
#include "protocol.h"
#include "status_led.h"
#include "vad.h"
#include "wifi_sta.h"

static const char *TAG = "voice";

/* Audio is sent in 100 ms frames; the pre-roll goes out as one larger first frame. */
#define FRAME_BLOCKS        5
#define FRAME_BUFFER_BLOCKS (PREROLL_BLOCKS > FRAME_BLOCKS ? PREROLL_BLOCKS : FRAME_BLOCKS)

/* Timeouts from docs/protocol.md. */
#define ACK_TIMEOUT_MS         3000
#define AUDIO_START_TIMEOUT_MS 15000
#define MAX_UTTERANCE_MS       30000
#define MAX_REPLY_MS           60000
#define ERROR_SHOW_MS          2000
#define WIFI_WAIT_MS           1000

#define WS_BUFFER_BYTES       4096 /* holds a whole 3200-byte audio frame */
#define WS_SEND_TIMEOUT_MS    1000
#define WS_RECONNECT_MS       3000
#define PLAYBACK_BUFFER_BYTES (16 * 1024) /* 0.5 s; the server is throttled by TCP */
#define PLAYBACK_CHUNK_BYTES  1600
#define CONTROL_MSG_MAX       256

#define APP_TASK_STACK    6144
#define APP_TASK_PRIO     5
#define PLAYER_TASK_STACK 4096
#define PLAYER_TASK_PRIO  7 /* above app: playback must not starve */
#define WS_TASK_STACK     6144
#define EVENT_QUEUE_LEN   8

/* WebSocket opcodes (RFC 6455). */
#define WS_OP_TEXT   0x1
#define WS_OP_BINARY 0x2

typedef enum { ST_OFFLINE, ST_IDLE, ST_RECORDING, ST_WAITING, ST_PLAYING } state_t;

typedef enum { EV_CONNECTED, EV_DISCONNECTED, EV_MESSAGE } event_kind_t;

typedef struct {
    event_kind_t kind;
    proto_msg_t msg;
} app_event_t;

static const device_config_t *s_cfg;
static esp_websocket_client_handle_t s_ws;
static QueueHandle_t s_events;
static RingbufHandle_t s_playback;

/* Reply audio accounting: written by the ws task, read by the app task. */
static atomic_uint s_bytes_received;
static atomic_uint s_bytes_played;

/* Owned by the app task. */
static state_t s_state = ST_OFFLINE;
static TickType_t s_state_since;
static TickType_t s_error_until;
static bool s_error_shown;
static bool s_ack;
static bool s_reply_complete;
static size_t s_bytes_sent;
static vad_t s_vad;
static vad_preroll_t s_preroll;
static int16_t s_preroll_storage[(PREROLL_BLOCKS > 0 ? PREROLL_BLOCKS : 1) * BLOCK_SAMPLES];
static int16_t s_block[BLOCK_SAMPLES];
static int16_t s_frame[FRAME_BUFFER_BLOCKS * BLOCK_SAMPLES];
static size_t s_frame_len; /* samples */

/* ------------------------------------------------------------------------ */
/* State and LEDs                                                            */

static const char *state_name(state_t st)
{
    static const char *const NAMES[] = {"offline", "idle", "recording", "waiting", "playing"};
    return NAMES[st];
}

static void show_state(void)
{
    static const status_t STATUS[] = {
        [ST_OFFLINE] = STATUS_OFFLINE,     [ST_IDLE] = STATUS_LISTENING,
        [ST_RECORDING] = STATUS_RECORDING, [ST_WAITING] = STATUS_BUSY,
        [ST_PLAYING] = STATUS_PLAYING,
    };
    if (!s_error_shown) {
        status_led_set(STATUS[s_state]);
    }
}

static void set_state(state_t st)
{
    if (st != s_state) {
        ESP_LOGD(TAG, "%s -> %s", state_name(s_state), state_name(st));
    }
    s_state = st;
    s_state_since = xTaskGetTickCount();
    show_state();
}

static uint32_t ms_in_state(void)
{
    return pdTICKS_TO_MS(xTaskGetTickCount() - s_state_since);
}

/* Show a fault on the red LED for a while; the state machine keeps running. */
static void show_error(const char *what)
{
    ESP_LOGE(TAG, "%s", what);
    s_error_shown = true;
    s_error_until = xTaskGetTickCount() + pdMS_TO_TICKS(ERROR_SHOW_MS);
    status_led_set(STATUS_ERROR);
}

static void update_error_display(void)
{
    if (s_error_shown && (int32_t)(xTaskGetTickCount() - s_error_until) >= 0) {
        s_error_shown = false;
        show_state();
    }
}

/* Drop the connection; esp_websocket_client reconnects on its own. */
static void restart_connection(void)
{
    set_state(ST_OFFLINE);
    esp_websocket_client_stop(s_ws);
    esp_websocket_client_start(s_ws);
}

static void go_idle(void)
{
    vTaskDelay(pdMS_TO_TICKS(audio_speaker_drain_ms()));
    audio_mic_discard();
    vad_reset(&s_vad);
    set_state(ST_IDLE);
}

/* ------------------------------------------------------------------------ */
/* Sending                                                                   */

static bool send_text(const char *text, int len)
{
    if (len < 0 ||
        esp_websocket_client_send_text(s_ws, text, len, pdMS_TO_TICKS(WS_SEND_TIMEOUT_MS)) != len) {
        show_error("send failed");
        restart_connection();
        return false;
    }
    return true;
}

static bool send_frame(void)
{
    if (s_frame_len == 0) {
        return true;
    }
    const int bytes = (int)(s_frame_len * sizeof(int16_t));
    const int sent = esp_websocket_client_send_bin(s_ws, (const char *)s_frame, bytes,
                                                   pdMS_TO_TICKS(WS_SEND_TIMEOUT_MS));
    s_frame_len = 0;
    if (sent != bytes) {
        show_error("audio send failed");
        restart_connection();
        return false;
    }
    s_bytes_sent += (size_t)bytes;
    return true;
}

static void send_hello(void)
{
    char buf[CONTROL_MSG_MAX];
    const int len = proto_build_hello(buf, sizeof(buf), s_cfg->device_id, s_cfg->token,
                                      esp_app_get_description()->version);
    send_text(buf, len);
}

static void start_utterance(void)
{
    char buf[CONTROL_MSG_MAX];
    if (!send_text(buf, proto_build_start(buf, sizeof(buf), AUDIO_SAMPLE_RATE_HZ))) {
        return;
    }
    s_ack = false;
    s_bytes_sent = 0;
    atomic_store(&s_bytes_received, 0);
    atomic_store(&s_bytes_played, 0);
    set_state(ST_RECORDING);
    ESP_LOGI(TAG, "speech (level %.0f), streaming", (double)s_vad.level);

    /* The first frame carries the audio from just before speech was detected. */
    s_frame_len = vad_preroll_drain(&s_preroll, s_frame, sizeof(s_frame) / sizeof(s_frame[0]));
    send_frame();
}

static void end_utterance(void)
{
    if (!send_frame()) {
        return;
    }
    char buf[CONTROL_MSG_MAX];
    if (send_text(buf, proto_build_end(buf, sizeof(buf)))) {
        ESP_LOGI(TAG, "sent %u ms of audio",
                 (unsigned)(s_bytes_sent / 2 * 1000 / AUDIO_SAMPLE_RATE_HZ));
        set_state(ST_WAITING);
    }
}

/* ------------------------------------------------------------------------ */
/* Events from the WebSocket task                                            */

static void handle_message(const proto_msg_t *msg)
{
    switch (msg->type) {
    case PROTO_MSG_ACK:
        if (s_state == ST_RECORDING && !s_ack) {
            s_ack = true;
            ESP_LOGI(TAG, "ack after %lu ms", (unsigned long)ms_in_state());
        }
        break;
    case PROTO_MSG_THINKING:
        ESP_LOGI(TAG, "server is processing");
        break;
    case PROTO_MSG_AUDIO_START:
        if (strcmp(msg->format, PROTO_AUDIO_FORMAT) != 0 || msg->rate != AUDIO_SAMPLE_RATE_HZ) {
            show_error("unsupported reply format");
            restart_connection();
            break;
        }
        ESP_LOGI(TAG, "reply after %lu ms", (unsigned long)ms_in_state());
        s_reply_complete = false;
        set_state(ST_PLAYING);
        break;
    case PROTO_MSG_DONE:
        s_reply_complete = true;
        if (s_state == ST_WAITING) { /* a reply without audio */
            go_idle();
        }
        break;
    case PROTO_MSG_ERROR:
        ESP_LOGE(TAG, "server error '%s'", msg->code);
        show_error("request failed");
        if (s_state != ST_OFFLINE) {
            go_idle();
        }
        break;
    case PROTO_MSG_UNKNOWN:
        ESP_LOGW(TAG, "ignoring unknown message");
        break;
    }
}

static void handle_event(const app_event_t *ev)
{
    switch (ev->kind) {
    case EV_CONNECTED:
        ESP_LOGI(TAG, "connected to server");
        send_hello();
        if (s_state == ST_OFFLINE) {
            go_idle();
            ESP_LOGI(TAG, "listening (noise %.0f, threshold %.0f)", (double)s_vad.noise,
                     (double)vad_start_threshold(&s_vad));
        }
        break;
    case EV_DISCONNECTED:
        if (s_state != ST_OFFLINE && s_state != ST_IDLE) {
            show_error("connection lost during a request");
        }
        if (s_state != ST_OFFLINE) {
            ESP_LOGW(TAG, "disconnected from server");
            set_state(ST_OFFLINE);
        }
        break;
    case EV_MESSAGE:
        handle_message(&ev->msg);
        break;
    }
}

/* Runs in the esp_websocket_client task. */
static void on_ws_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    (void)arg;
    (void)base;
    const esp_websocket_event_data_t *ev = data;
    app_event_t out = {0};

    switch (id) {
    case WEBSOCKET_EVENT_CONNECTED:
        out.kind = EV_CONNECTED;
        xQueueSend(s_events, &out, portMAX_DELAY);
        break;
    case WEBSOCKET_EVENT_DISCONNECTED:
    case WEBSOCKET_EVENT_CLOSED:
        out.kind = EV_DISCONNECTED;
        xQueueSend(s_events, &out, portMAX_DELAY);
        break;
    case WEBSOCKET_EVENT_DATA:
        if (ev->op_code == WS_OP_BINARY && ev->data_len > 0) {
            /* Blocks while the player catches up; TCP then slows the server down. */
            if (xRingbufferSend(s_playback, ev->data_ptr, (size_t)ev->data_len,
                                pdMS_TO_TICKS(2000)) == pdTRUE) {
                atomic_fetch_add(&s_bytes_received, (unsigned)ev->data_len);
            } else {
                ESP_LOGW(TAG, "playback buffer overrun, %d bytes dropped", ev->data_len);
            }
        } else if (ev->op_code == WS_OP_TEXT) {
            if (ev->payload_offset != 0 || ev->data_len != ev->payload_len) {
                ESP_LOGW(TAG, "fragmented control message ignored");
            } else if (proto_parse(ev->data_ptr, (size_t)ev->data_len, &out.msg)) {
                out.kind = EV_MESSAGE;
                xQueueSend(s_events, &out, portMAX_DELAY);
            } else {
                ESP_LOGW(TAG, "malformed control message ignored");
            }
        }
        break;
    case WEBSOCKET_EVENT_ERROR:
        ESP_LOGW(TAG, "websocket error");
        break;
    default:
        break;
    }
}

/* ------------------------------------------------------------------------ */
/* Tasks                                                                     */

static void player_task(void *arg)
{
    (void)arg;
    static int16_t pcm[PLAYBACK_CHUNK_BYTES / 2 + 1];
    uint8_t *const bytes = (uint8_t *)pcm;
    size_t pending = 0; /* an odd byte left from the previous chunk */

    for (;;) {
        size_t len = 0;
        uint8_t *data =
            xRingbufferReceiveUpTo(s_playback, &len, portMAX_DELAY, PLAYBACK_CHUNK_BYTES);
        if (data == NULL) {
            continue;
        }
        memcpy(&bytes[pending], data, len);
        vRingbufferReturnItem(s_playback, data);

        const size_t total = pending + len;
        const size_t even = total & ~(size_t)1;
        if (even > 0) {
            esp_err_t err = audio_speaker_write(pcm, even / 2, IO_TIMEOUT_MS);
            if (err != ESP_OK) {
                ESP_LOGE(TAG, "speaker: %s", esp_err_to_name(err));
            }
        }
        pending = total - even;
        if (pending) {
            bytes[0] = bytes[even];
        }
        atomic_fetch_add(&s_bytes_played, (unsigned)len);
    }
}

static void app_task(void *arg)
{
    (void)arg;
    status_led_set(STATUS_OFFLINE);
    while (!wifi_sta_wait_connected(WIFI_WAIT_MS)) {
    }
    ESP_ERROR_CHECK(esp_websocket_client_start(s_ws));

    ESP_ERROR_CHECK(esp_task_wdt_add(NULL));
    ESP_ERROR_CHECK(app_calibrate_noise(&s_vad, s_block));

    for (;;) {
        esp_task_wdt_reset();

        /* Reading the microphone paces the loop at 20 ms and keeps the noise floor current. */
        if (audio_mic_read(s_block, BLOCK_SAMPLES, IO_TIMEOUT_MS) != ESP_OK) {
            show_error("microphone read failed");
            continue;
        }
        const vad_event_t vad = vad_process(&s_vad, dsp_rms(s_block, BLOCK_SAMPLES));

        app_event_t ev;
        while (xQueueReceive(s_events, &ev, 0) == pdTRUE) {
            handle_event(&ev);
        }
        update_error_display();

        switch (s_state) {
        case ST_OFFLINE:
            break;

        case ST_IDLE:
            vad_preroll_push(&s_preroll, s_block);
            if (vad == VAD_START && ms_in_state() >= ECHO_GUARD_MS) {
                start_utterance();
            }
            break;

        case ST_RECORDING:
            memcpy(&s_frame[s_frame_len], s_block, sizeof(s_block));
            s_frame_len += BLOCK_SAMPLES;
            if (s_frame_len >= FRAME_BLOCKS * BLOCK_SAMPLES && !send_frame()) {
                break;
            }
            if (!s_ack && ms_in_state() > ACK_TIMEOUT_MS) {
                show_error("server did not acknowledge");
                restart_connection();
            } else if (vad == VAD_END || ms_in_state() > MAX_UTTERANCE_MS) {
                end_utterance();
            }
            break;

        case ST_WAITING:
            if (ms_in_state() > AUDIO_START_TIMEOUT_MS) {
                show_error("no reply from server");
                restart_connection();
            }
            break;

        case ST_PLAYING:
            if (s_reply_complete &&
                atomic_load(&s_bytes_played) == atomic_load(&s_bytes_received)) {
                ESP_LOGI(TAG, "reply played (%u bytes)", atomic_load(&s_bytes_played));
                go_idle();
            } else if (ms_in_state() > MAX_REPLY_MS) {
                show_error("reply too long");
                restart_connection();
            }
            break;
        }
    }
}

esp_err_t voice_client_start(const device_config_t *cfg)
{
    s_cfg = cfg;

#if !CONFIG_VT_ALLOW_PLAIN_WS
    ESP_RETURN_ON_FALSE(strncmp(cfg->server_uri, "wss://", 6) == 0, ESP_ERR_INVALID_ARG, TAG,
                        "server URI must use wss:// (plain ws:// is disabled)");
#endif

    const vad_config_t vad_cfg = app_vad_config();
    vad_init(&s_vad, &vad_cfg);
    vad_preroll_init(&s_preroll, s_preroll_storage, BLOCK_SAMPLES, PREROLL_BLOCKS);

    s_events = xQueueCreate(EVENT_QUEUE_LEN, sizeof(app_event_t));
    s_playback = xRingbufferCreate(PLAYBACK_BUFFER_BYTES, RINGBUF_TYPE_BYTEBUF);
    ESP_RETURN_ON_FALSE(s_events && s_playback, ESP_ERR_NO_MEM, TAG, "queue/ring buffer");

    const esp_websocket_client_config_t ws_cfg = {
        .uri = cfg->server_uri,
        .buffer_size = WS_BUFFER_BYTES,
        .task_stack = WS_TASK_STACK,
        .reconnect_timeout_ms = WS_RECONNECT_MS,
        .network_timeout_ms = 5000,
        /* Server certificate is verified against the ESP-IDF CA bundle (wss:// only). */
        .crt_bundle_attach = esp_crt_bundle_attach,
    };
    s_ws = esp_websocket_client_init(&ws_cfg);
    ESP_RETURN_ON_FALSE(s_ws != NULL, ESP_FAIL, TAG, "websocket init");
    ESP_RETURN_ON_ERROR(esp_websocket_register_events(s_ws, WEBSOCKET_EVENT_ANY, on_ws_event, NULL),
                        TAG, "websocket events");

    ESP_RETURN_ON_FALSE(xTaskCreate(player_task, "player", PLAYER_TASK_STACK, NULL,
                                    PLAYER_TASK_PRIO, NULL) == pdPASS,
                        ESP_ERR_NO_MEM, TAG, "player task");
    ESP_RETURN_ON_FALSE(xTaskCreate(app_task, "voice", APP_TASK_STACK, NULL, APP_TASK_PRIO, NULL) ==
                            pdPASS,
                        ESP_ERR_NO_MEM, TAG, "app task");
    return ESP_OK;
}
