#include <string.h>

#include "protocol.h"
#include "unity.h"

void setUp(void) {}
void tearDown(void) {}

#define PARSE(text, msg) proto_parse((text), strlen(text), (msg))

static void test_parses_known_types(void)
{
    proto_msg_t msg;
    TEST_ASSERT_TRUE(PARSE("{\"type\":\"ack\"}", &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_ACK, msg.type);
    TEST_ASSERT_TRUE(PARSE("{\"type\":\"thinking\"}", &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_THINKING, msg.type);
    TEST_ASSERT_TRUE(PARSE("{\"type\":\"done\",\"action\":{\"name\":\"echo\"}}", &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_DONE, msg.type);
}

static void test_parses_audio_start(void)
{
    proto_msg_t msg;
    TEST_ASSERT_TRUE(PARSE("{\"type\":\"audio_start\",\"format\":\"pcm16\",\"rate\":16000}", &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_AUDIO_START, msg.type);
    TEST_ASSERT_EQUAL_STRING("pcm16", msg.format);
    TEST_ASSERT_EQUAL_INT(16000, msg.rate);
}

static void test_parses_error_code(void)
{
    proto_msg_t msg;
    TEST_ASSERT_TRUE(PARSE("{\"type\":\"error\",\"code\":\"auth\"}", &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_ERROR, msg.type);
    TEST_ASSERT_EQUAL_STRING("auth", msg.code);
}

static void test_truncates_long_strings(void)
{
    proto_msg_t msg;
    TEST_ASSERT_TRUE(
        PARSE("{\"type\":\"error\",\"code\":\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"}", &msg));
    TEST_ASSERT_EQUAL_size_t(sizeof(msg.code) - 1, strlen(msg.code));
}

static void test_unknown_type_is_not_an_error(void)
{
    proto_msg_t msg;
    TEST_ASSERT_TRUE(PARSE("{\"type\":\"future_feature\"}", &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_UNKNOWN, msg.type);
}

static void test_rejects_malformed_input(void)
{
    proto_msg_t msg;
    TEST_ASSERT_FALSE(PARSE("", &msg));
    TEST_ASSERT_FALSE(PARSE("{\"type\":", &msg));
    TEST_ASSERT_FALSE(PARSE("[\"ack\"]", &msg));
    TEST_ASSERT_FALSE(PARSE("{\"type\":42}", &msg));
    TEST_ASSERT_FALSE(PARSE("{\"kind\":\"ack\"}", &msg));
    TEST_ASSERT_FALSE(proto_parse(NULL, 0, &msg));
}

static void test_parse_respects_length(void)
{
    /* Only the first 14 bytes are the message; the rest must not be read. */
    const char text[] = "{\"type\":\"ack\"}garbage";
    proto_msg_t msg;
    TEST_ASSERT_TRUE(proto_parse(text, 14, &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_ACK, msg.type);
}

static void test_builds_hello_with_escaping(void)
{
    char buf[128];
    const int len = proto_build_hello(buf, sizeof(buf), "box\"1", "tok\\en", "1.0", NULL);
    TEST_ASSERT_GREATER_THAN(0, len);
    TEST_ASSERT_EQUAL_STRING(
        "{\"type\":\"hello\",\"device\":\"box\\\"1\",\"token\":\"tok\\\\en\",\"fw\":\"1.0\"}", buf);
    TEST_ASSERT_EQUAL_INT((int)strlen(buf), len);
}

static void test_hello_carries_battery_voltage(void)
{
    char buf[128];
    const proto_battery_t battery = {.mv = 3280, .pct = 63};
    TEST_ASSERT_GREATER_THAN(0, proto_build_hello(buf, sizeof(buf), "box", "t", "1", &battery));
    TEST_ASSERT_EQUAL_STRING("{\"type\":\"hello\",\"device\":\"box\",\"token\":\"t\",\"fw\":\"1\","
                             "\"battery_mv\":3280,\"battery_pct\":63}",
                             buf);

    TEST_ASSERT_GREATER_THAN(0, proto_build_start(buf, sizeof(buf), 16000, &battery));
    TEST_ASSERT_EQUAL_STRING("{\"type\":\"start\",\"format\":\"pcm16\",\"rate\":16000,"
                             "\"battery_mv\":3280,\"battery_pct\":63}",
                             buf);

    /* USB power: no battery fields at all. */
    const proto_battery_t none = {.mv = -1, .pct = 0};
    TEST_ASSERT_GREATER_THAN(0, proto_build_start(buf, sizeof(buf), 16000, &none));
    TEST_ASSERT_EQUAL_STRING("{\"type\":\"start\",\"format\":\"pcm16\",\"rate\":16000}", buf);
}

static void test_parses_done_action(void)
{
    proto_msg_t msg;
    const char *text = "{\"type\":\"done\",\"action\":{\"name\":\"sleep\",\"bytes\":3200}}";
    TEST_ASSERT_TRUE(proto_parse(text, strlen(text), &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_DONE, msg.type);
    TEST_ASSERT_EQUAL_STRING("sleep", msg.action);

    const char *bare = "{\"type\":\"done\",\"action\":\"sleep\"}"; /* not an object */
    TEST_ASSERT_TRUE(proto_parse(bare, strlen(bare), &msg));
    TEST_ASSERT_EQUAL_STRING("", msg.action);
}

static void test_parses_ready(void)
{
    proto_msg_t msg;
    const char *text = "{\"type\":\"ready\"}";
    TEST_ASSERT_TRUE(proto_parse(text, strlen(text), &msg));
    TEST_ASSERT_EQUAL(PROTO_MSG_READY, msg.type);
}

/* Every split of a message must give the same result as one piece. */
static void test_reassembles_split_message(void)
{
    const char *text = "{\"type\":\"done\",\"action\":{\"bytes\":204480,\"name\":\"answer\"}}";
    const size_t total = strlen(text);
    static proto_rx_t rx;
    for (size_t cut = 1; cut < total; cut++) {
        proto_msg_t msg;
        TEST_ASSERT_EQUAL(PROTO_RX_PARTIAL, proto_rx_feed(&rx, text, cut, 0, total));
        TEST_ASSERT_EQUAL(PROTO_RX_PARTIAL, proto_rx_feed(&rx, NULL, 0, cut, total));
        TEST_ASSERT_EQUAL(PROTO_RX_COMPLETE,
                          proto_rx_feed(&rx, text + cut, total - cut, cut, total));
        TEST_ASSERT_TRUE(proto_parse(rx.buf, rx.len, &msg));
        TEST_ASSERT_EQUAL(PROTO_MSG_DONE, msg.type);
        TEST_ASSERT_EQUAL_STRING("answer", msg.action);
    }
}

static void test_reassembly_drops_bad_pieces(void)
{
    static proto_rx_t rx;
    static const char big[PROTO_RX_MAX + 1];
    TEST_ASSERT_EQUAL(PROTO_RX_COMPLETE, proto_rx_feed(&rx, big, PROTO_RX_MAX, 0, PROTO_RX_MAX));
    TEST_ASSERT_EQUAL(PROTO_RX_INVALID, proto_rx_feed(&rx, big, sizeof(big), 0, sizeof(big)));
    /* A tail without its beginning, and more data than announced. */
    TEST_ASSERT_EQUAL(PROTO_RX_INVALID, proto_rx_feed(&rx, "}", 1, 5, 6));
    TEST_ASSERT_EQUAL(PROTO_RX_INVALID, proto_rx_feed(&rx, "abc", 3, 0, 2));
    /* An unfinished message does not spoil the next one. */
    TEST_ASSERT_EQUAL(PROTO_RX_PARTIAL, proto_rx_feed(&rx, "ab", 2, 0, 4));
    TEST_ASSERT_EQUAL(PROTO_RX_COMPLETE, proto_rx_feed(&rx, "{}", 2, 0, 2));
}

static void test_builds_start_and_end(void)
{
    char buf[64];
    TEST_ASSERT_GREATER_THAN(0, proto_build_start(buf, sizeof(buf), 16000, NULL));
    TEST_ASSERT_EQUAL_STRING("{\"type\":\"start\",\"format\":\"pcm16\",\"rate\":16000}", buf);
    TEST_ASSERT_GREATER_THAN(0, proto_build_end(buf, sizeof(buf)));
    TEST_ASSERT_EQUAL_STRING("{\"type\":\"end\"}", buf);
    TEST_ASSERT_GREATER_THAN(0, proto_build_sleep(buf, sizeof(buf)));
    TEST_ASSERT_EQUAL_STRING("{\"type\":\"sleep\"}", buf);
}

static void test_builder_reports_small_buffer(void)
{
    char buf[8];
    TEST_ASSERT_EQUAL_INT(-1, proto_build_end(buf, sizeof(buf)));
    TEST_ASSERT_EQUAL_INT(-1, proto_build_start(buf, sizeof(buf), 16000, NULL));
    TEST_ASSERT_EQUAL_INT(-1, proto_build_start(buf, 0, 16000, NULL));
}

static void test_builder_rejects_invalid_arguments(void)
{
    char buf[128];
    TEST_ASSERT_EQUAL_INT(-1, proto_build_hello(buf, sizeof(buf), NULL, "t", "1", NULL));
    TEST_ASSERT_EQUAL_INT(-1, proto_build_start(buf, sizeof(buf), 0, NULL));
}

int main(void)
{
    UNITY_BEGIN();
    RUN_TEST(test_parses_known_types);
    RUN_TEST(test_parses_audio_start);
    RUN_TEST(test_parses_error_code);
    RUN_TEST(test_truncates_long_strings);
    RUN_TEST(test_unknown_type_is_not_an_error);
    RUN_TEST(test_rejects_malformed_input);
    RUN_TEST(test_parse_respects_length);
    RUN_TEST(test_builds_hello_with_escaping);
    RUN_TEST(test_hello_carries_battery_voltage);
    RUN_TEST(test_parses_ready);
    RUN_TEST(test_parses_done_action);
    RUN_TEST(test_reassembles_split_message);
    RUN_TEST(test_reassembly_drops_bad_pieces);
    RUN_TEST(test_builds_start_and_end);
    RUN_TEST(test_builder_reports_small_buffer);
    RUN_TEST(test_builder_rejects_invalid_arguments);
    return UNITY_END();
}
