#include "protocol.h"

#include <stdlib.h>
#include <string.h>

#include "cJSON.h"

static void copy_string(char *dst, size_t size, const cJSON *item)
{
    dst[0] = '\0';
    if (cJSON_IsString(item) && item->valuestring != NULL) {
        strncpy(dst, item->valuestring, size - 1);
        dst[size - 1] = '\0';
    }
}

bool proto_parse(const char *json, size_t len, proto_msg_t *out)
{
    memset(out, 0, sizeof(*out));
    if (json == NULL) {
        return false;
    }

    cJSON *root = cJSON_ParseWithLength(json, len);
    if (root == NULL) {
        return false;
    }

    bool ok = false;
    const cJSON *type = cJSON_GetObjectItemCaseSensitive(root, "type");
    if (cJSON_IsObject(root) && cJSON_IsString(type) && type->valuestring != NULL) {
        static const struct {
            const char *name;
            proto_msg_type_t type;
        } TYPES[] = {
            {"ack", PROTO_MSG_ACK},
            {"thinking", PROTO_MSG_THINKING},
            {"audio_start", PROTO_MSG_AUDIO_START},
            {"done", PROTO_MSG_DONE},
            {"error", PROTO_MSG_ERROR},
            {"ready", PROTO_MSG_READY},
        };
        out->type = PROTO_MSG_UNKNOWN;
        for (size_t i = 0; i < sizeof(TYPES) / sizeof(TYPES[0]); i++) {
            if (strcmp(type->valuestring, TYPES[i].name) == 0) {
                out->type = TYPES[i].type;
                break;
            }
        }

        copy_string(out->code, sizeof(out->code), cJSON_GetObjectItemCaseSensitive(root, "code"));
        copy_string(out->format, sizeof(out->format),
                    cJSON_GetObjectItemCaseSensitive(root, "format"));
        const cJSON *action = cJSON_GetObjectItemCaseSensitive(root, "action");
        if (cJSON_IsObject(action)) {
            copy_string(out->action, sizeof(out->action),
                        cJSON_GetObjectItemCaseSensitive(action, "name"));
        }
        const cJSON *rate = cJSON_GetObjectItemCaseSensitive(root, "rate");
        if (cJSON_IsNumber(rate) && rate->valueint > 0) {
            out->rate = rate->valueint;
        }
        ok = true;
    }

    cJSON_Delete(root);
    return ok;
}

proto_rx_result_t proto_rx_feed(proto_rx_t *rx, const char *data, size_t len, size_t offset,
                                size_t total)
{
    if (offset == 0) {
        rx->len = 0;
    }
    if (total > sizeof(rx->buf) || offset != rx->len || len > total - offset) {
        rx->len = 0;
        return PROTO_RX_INVALID;
    }
    if (len > 0) {
        memcpy(&rx->buf[offset], data, len);
        rx->len += len;
    }
    return rx->len == total ? PROTO_RX_COMPLETE : PROTO_RX_PARTIAL;
}

/* Serialise and free obj; copy into buf if it fits. */
static int finish(cJSON *obj, char *buf, size_t size)
{
    int result = -1;
    if (obj != NULL && buf != NULL && size > 0) {
        char *text = cJSON_PrintUnformatted(obj);
        if (text != NULL) {
            const size_t len = strlen(text);
            if (len < size) {
                memcpy(buf, text, len + 1);
                result = (int)len;
            }
            cJSON_free(text);
        }
    }
    cJSON_Delete(obj);
    return result;
}

/* Add battery_mv and battery_pct; false if adding failed. */
static bool add_battery(cJSON *obj, const proto_battery_t *battery)
{
    if (battery == NULL || battery->mv < 0) {
        return true;
    }
    return cJSON_AddNumberToObject(obj, "battery_mv", battery->mv) != NULL &&
           cJSON_AddNumberToObject(obj, "battery_pct", battery->pct) != NULL;
}

static cJSON *new_message(const char *type)
{
    cJSON *obj = cJSON_CreateObject();
    if (obj != NULL && cJSON_AddStringToObject(obj, "type", type) == NULL) {
        cJSON_Delete(obj);
        obj = NULL;
    }
    return obj;
}

int proto_build_hello(char *buf, size_t size, const char *device, const char *token, const char *fw,
                      const proto_battery_t *battery)
{
    if (device == NULL || token == NULL || fw == NULL) {
        return -1;
    }
    cJSON *obj = new_message("hello");
    if (obj != NULL &&
        (cJSON_AddStringToObject(obj, "device", device) == NULL ||
         cJSON_AddStringToObject(obj, "token", token) == NULL ||
         cJSON_AddStringToObject(obj, "fw", fw) == NULL || !add_battery(obj, battery))) {
        cJSON_Delete(obj);
        obj = NULL;
    }
    return finish(obj, buf, size);
}

int proto_build_start(char *buf, size_t size, int rate, const proto_battery_t *battery)
{
    if (rate <= 0) {
        return -1;
    }
    cJSON *obj = new_message("start");
    if (obj != NULL &&
        (cJSON_AddStringToObject(obj, "format", PROTO_AUDIO_FORMAT) == NULL ||
         cJSON_AddNumberToObject(obj, "rate", rate) == NULL || !add_battery(obj, battery))) {
        cJSON_Delete(obj);
        obj = NULL;
    }
    return finish(obj, buf, size);
}

int proto_build_end(char *buf, size_t size)
{
    return finish(new_message("end"), buf, size);
}

int proto_build_sleep(char *buf, size_t size)
{
    return finish(new_message("sleep"), buf, size);
}
