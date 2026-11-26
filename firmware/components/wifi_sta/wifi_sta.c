#include "wifi_sta.h"

#include <string.h>

#include "esp_check.h"
#include "esp_event.h"
#include "esp_log.h"
#include "esp_netif.h"
#include "esp_timer.h"
#include "esp_wifi.h"
#include "freertos/FreeRTOS.h"
#include "freertos/event_groups.h"

static const char *TAG = "wifi";

#define CONNECTED_BIT  BIT0
#define BACKOFF_MIN_MS 500
#define BACKOFF_MAX_MS 30000
#define SIGNAL_LOG_MS  10000

static EventGroupHandle_t s_events;
static esp_timer_handle_t s_retry_timer;
static esp_timer_handle_t s_signal_timer;
static uint32_t s_backoff_ms = BACKOFF_MIN_MS;

/* Rough guide for a voice link; below about -75 dBm retries and stalls become common. */
static const char *signal_quality(int rssi)
{
    if (rssi >= -55) {
        return "excellent";
    }
    if (rssi >= -67) {
        return "good";
    }
    if (rssi >= -75) {
        return "fair";
    }
    return "weak";
}

static const char *disconnect_reason(int reason)
{
    switch (reason) {
    case WIFI_REASON_NO_AP_FOUND:
        return "access point not found";
    case WIFI_REASON_AUTH_FAIL:
        return "authentication failed";
    case WIFI_REASON_ASSOC_FAIL:
        return "association failed";
    case WIFI_REASON_HANDSHAKE_TIMEOUT:
    case WIFI_REASON_4WAY_HANDSHAKE_TIMEOUT:
        return "handshake timeout (wrong password or weak signal)";
    case WIFI_REASON_BEACON_TIMEOUT:
        return "beacons lost (weak signal)";
    case WIFI_REASON_CONNECTION_FAIL:
        return "connection failed";
    default:
        return "see wifi_err_reason_t";
    }
}

bool wifi_sta_rssi(int *rssi_dbm)
{
    wifi_ap_record_t ap;
    if (!wifi_sta_is_connected() || esp_wifi_sta_get_ap_info(&ap) != ESP_OK) {
        return false;
    }
    *rssi_dbm = ap.rssi;
    return true;
}

static void log_signal(void *arg)
{
    (void)arg;
    wifi_ap_record_t ap;
    if (wifi_sta_is_connected() && esp_wifi_sta_get_ap_info(&ap) == ESP_OK) {
        ESP_LOGI(TAG, "signal %d dBm (%s), channel %d", ap.rssi, signal_quality(ap.rssi),
                 ap.primary);
    }
}

static volatile bool s_stopping;

static void retry_connect(void *arg)
{
    (void)arg;
    esp_wifi_connect();
}

static void on_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    (void)arg;
    if (base == WIFI_EVENT && id == WIFI_EVENT_STA_START) {
        esp_wifi_connect();
    } else if (base == WIFI_EVENT && id == WIFI_EVENT_STA_DISCONNECTED) {
        const wifi_event_sta_disconnected_t *ev = data;
        xEventGroupClearBits(s_events, CONNECTED_BIT);
        if (s_stopping) {
            return;
        }
        ESP_LOGW(TAG, "disconnected (reason %d: %s, signal %d dBm), retry in %lu ms", ev->reason,
                 disconnect_reason(ev->reason), ev->rssi, (unsigned long)s_backoff_ms);
        esp_timer_start_once(s_retry_timer, (uint64_t)s_backoff_ms * 1000);
        s_backoff_ms = s_backoff_ms * 2 > BACKOFF_MAX_MS ? BACKOFF_MAX_MS : s_backoff_ms * 2;
    } else if (base == IP_EVENT && id == IP_EVENT_STA_GOT_IP) {
        const ip_event_got_ip_t *ev = data;
        ESP_LOGI(TAG, "connected, IP " IPSTR, IP2STR(&ev->ip_info.ip));
        s_backoff_ms = BACKOFF_MIN_MS;
        xEventGroupSetBits(s_events, CONNECTED_BIT);
        log_signal(NULL);
    }
}

esp_err_t wifi_sta_start(const char *ssid, const char *password)
{
    ESP_RETURN_ON_FALSE(s_events == NULL, ESP_ERR_INVALID_STATE, TAG, "already started");
    ESP_RETURN_ON_FALSE(strlen(ssid) < sizeof(((wifi_sta_config_t *)0)->ssid) &&
                            strlen(password) < sizeof(((wifi_sta_config_t *)0)->password),
                        ESP_ERR_INVALID_ARG, TAG, "SSID or password too long");

    s_events = xEventGroupCreate();
    ESP_RETURN_ON_FALSE(s_events != NULL, ESP_ERR_NO_MEM, TAG, "event group");

    const esp_timer_create_args_t timer_args = {.callback = retry_connect, .name = "wifi_retry"};
    ESP_RETURN_ON_ERROR(esp_timer_create(&timer_args, &s_retry_timer), TAG, "timer");
    const esp_timer_create_args_t signal_args = {.callback = log_signal, .name = "wifi_signal"};
    ESP_RETURN_ON_ERROR(esp_timer_create(&signal_args, &s_signal_timer), TAG, "timer");
    ESP_RETURN_ON_ERROR(esp_timer_start_periodic(s_signal_timer, SIGNAL_LOG_MS * 1000ULL), TAG,
                        "timer start");

    ESP_RETURN_ON_ERROR(esp_netif_init(), TAG, "netif");
    esp_err_t err = esp_event_loop_create_default();
    ESP_RETURN_ON_FALSE(err == ESP_OK || err == ESP_ERR_INVALID_STATE, err, TAG, "event loop");
    esp_netif_create_default_wifi_sta();

    const wifi_init_config_t init_cfg = WIFI_INIT_CONFIG_DEFAULT();
    ESP_RETURN_ON_ERROR(esp_wifi_init(&init_cfg), TAG, "wifi init");
    ESP_RETURN_ON_ERROR(esp_event_handler_register(WIFI_EVENT, ESP_EVENT_ANY_ID, on_event, NULL),
                        TAG, "handler");
    ESP_RETURN_ON_ERROR(esp_event_handler_register(IP_EVENT, IP_EVENT_STA_GOT_IP, on_event, NULL),
                        TAG, "handler");

    wifi_config_t cfg = {
        .sta =
            {
                /* Refuse open and WEP/WPA1 networks. */
                .threshold.authmode = password[0] ? WIFI_AUTH_WPA2_PSK : WIFI_AUTH_OPEN,
                .pmf_cfg = {.capable = true, .required = false},
            },
    };
    memcpy(cfg.sta.ssid, ssid, strlen(ssid));
    memcpy(cfg.sta.password, password, strlen(password));

    /* Credentials come from provisioning; do not let the driver copy them into its own NVS. */
    ESP_RETURN_ON_ERROR(esp_wifi_set_storage(WIFI_STORAGE_RAM), TAG, "storage");
    ESP_RETURN_ON_ERROR(esp_wifi_set_mode(WIFI_MODE_STA), TAG, "mode");
    ESP_RETURN_ON_ERROR(esp_wifi_set_config(WIFI_IF_STA, &cfg), TAG, "config");
    ESP_RETURN_ON_ERROR(esp_wifi_start(), TAG, "start");
    /* Modem sleep adds up to ~100 ms latency per packet; streaming audio needs it off. */
    ESP_RETURN_ON_ERROR(esp_wifi_set_ps(WIFI_PS_NONE), TAG, "power save");

    ESP_LOGI(TAG, "connecting to '%s'", ssid);
    return ESP_OK;
}

bool wifi_sta_wait_connected(uint32_t timeout_ms)
{
    if (s_events == NULL) {
        return false;
    }
    const EventBits_t bits =
        xEventGroupWaitBits(s_events, CONNECTED_BIT, pdFALSE, pdTRUE, pdMS_TO_TICKS(timeout_ms));
    return (bits & CONNECTED_BIT) != 0;
}

bool wifi_sta_is_connected(void)
{
    return s_events != NULL && (xEventGroupGetBits(s_events) & CONNECTED_BIT) != 0;
}

void wifi_sta_stop(void)
{
    if (s_events == NULL) {
        return;
    }
    s_stopping = true;
    esp_timer_stop(s_retry_timer);
    esp_timer_stop(s_signal_timer);
    esp_wifi_disconnect();
    esp_wifi_stop();
    xEventGroupClearBits(s_events, CONNECTED_BIT);
    ESP_LOGI(TAG, "stopped");
}
