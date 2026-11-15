#include "device_config.h"

#include <string.h>

#include "esp_check.h"
#include "esp_log.h"
#include "nvs.h"
#include "nvs_flash.h"

static const char *TAG = "device_config";

static esp_err_t read_string(nvs_handle_t nvs, const char *key, char *dst, size_t size,
                             bool required)
{
    size_t len = size;
    esp_err_t err = nvs_get_str(nvs, key, dst, &len);
    if (err == ESP_ERR_NVS_NOT_FOUND && !required) {
        dst[0] = '\0';
        return ESP_OK;
    }
    if (err == ESP_ERR_NVS_NOT_FOUND) {
        ESP_LOGE(TAG, "missing key '%s'", key);
        return ESP_ERR_NOT_FOUND;
    }
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "key '%s': %s", key, esp_err_to_name(err));
    }
    return err;
}

esp_err_t device_config_load(device_config_t *cfg)
{
    memset(cfg, 0, sizeof(*cfg));

    /* Never erase NVS automatically: it holds the provisioning data. */
    esp_err_t err = nvs_flash_init();
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "NVS init failed (%s); re-run scripts/provision.sh", esp_err_to_name(err));
        return err;
    }

    nvs_handle_t nvs;
    err = nvs_open(DEVICE_CONFIG_NAMESPACE, NVS_READONLY, &nvs);
    if (err == ESP_ERR_NVS_NOT_FOUND) {
        ESP_LOGE(TAG, "device not provisioned; run scripts/provision.sh");
        return ESP_ERR_NOT_FOUND;
    }
    ESP_RETURN_ON_ERROR(err, TAG, "nvs_open");

    err = read_string(nvs, "wifi_ssid", cfg->wifi_ssid, sizeof(cfg->wifi_ssid), true);
    if (err == ESP_OK) {
        err = read_string(nvs, "wifi_pass", cfg->wifi_password, sizeof(cfg->wifi_password), false);
    }
    if (err == ESP_OK) {
        err = read_string(nvs, "server_uri", cfg->server_uri, sizeof(cfg->server_uri), true);
    }
    if (err == ESP_OK) {
        err = read_string(nvs, "device_id", cfg->device_id, sizeof(cfg->device_id), true);
    }
    if (err == ESP_OK) {
        err = read_string(nvs, "token", cfg->token, sizeof(cfg->token), true);
    }
    nvs_close(nvs);

    if (err == ESP_OK) {
        /* Never log the password or the token. */
        ESP_LOGI(TAG, "device '%s', Wi-Fi '%s', server %s", cfg->device_id, cfg->wifi_ssid,
                 cfg->server_uri);
    }
    return err;
}
