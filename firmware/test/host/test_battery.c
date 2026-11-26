#include "battery_level.h"
#include "unity.h"

void setUp(void) {}
void tearDown(void) {}

static void test_lipo_clamps_and_interpolates(void)
{
    TEST_ASSERT_EQUAL_INT(100, battery_percent(BATTERY_LIPO, 4200));
    TEST_ASSERT_EQUAL_INT(100, battery_percent(BATTERY_LIPO, 4350)); /* still charging */
    TEST_ASSERT_EQUAL_INT(50, battery_percent(BATTERY_LIPO, 3800));
    TEST_ASSERT_EQUAL_INT(85, battery_percent(BATTERY_LIPO, 4050));
    TEST_ASSERT_EQUAL_INT(0, battery_percent(BATTERY_LIPO, 3300));
    TEST_ASSERT_EQUAL_INT(0, battery_percent(BATTERY_LIPO, -1));
}

static void test_lifepo4_clamps_and_interpolates(void)
{
    TEST_ASSERT_EQUAL_INT(100, battery_percent(BATTERY_LIFEPO4, 3600)); /* charging */
    TEST_ASSERT_EQUAL_INT(100, battery_percent(BATTERY_LIFEPO4, 3400));
    TEST_ASSERT_EQUAL_INT(70, battery_percent(BATTERY_LIFEPO4, 3300));
    TEST_ASSERT_EQUAL_INT(63, battery_percent(BATTERY_LIFEPO4, 3280));
    TEST_ASSERT_EQUAL_INT(15, battery_percent(BATTERY_LIFEPO4, 3100));
    TEST_ASSERT_EQUAL_INT(0, battery_percent(BATTERY_LIFEPO4, 2800));
    TEST_ASSERT_EQUAL_INT(0, battery_percent(BATTERY_LIFEPO4, 2500));
}

static void check_monotonic(battery_chem_t chem)
{
    int prev = battery_percent(chem, 2000);
    for (int mv = 2001; mv <= 4400; mv++) {
        const int pct = battery_percent(chem, mv);
        TEST_ASSERT_GREATER_OR_EQUAL_INT(prev, pct);
        TEST_ASSERT_LESS_OR_EQUAL_INT(100, pct);
        prev = pct;
    }
}

static void test_never_decreases_with_voltage(void)
{
    check_monotonic(BATTERY_LIPO);
    check_monotonic(BATTERY_LIFEPO4);
}

int main(void)
{
    UNITY_BEGIN();
    RUN_TEST(test_lipo_clamps_and_interpolates);
    RUN_TEST(test_lifepo4_clamps_and_interpolates);
    RUN_TEST(test_never_decreases_with_voltage);
    return UNITY_END();
}
