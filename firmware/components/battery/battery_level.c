/* Hardware-independent part of the battery component (host-tested). */
#include "battery_level.h"

#include <stddef.h>

typedef struct {
    int mv;
    int pct;
} point_t;

/* Open-circuit voltage against state of charge, highest first. */
static const point_t LIPO[] = {
    {4200, 100}, {4100, 90}, {4000, 80}, {3900, 65}, {3800, 50}, {3750, 40},
    {3700, 30},  {3650, 20}, {3600, 12}, {3500, 5},  {3300, 0},
};

static const point_t LIFEPO4[] = {
    {3400, 100}, {3350, 90}, {3320, 80}, {3300, 70}, {3270, 60}, {3260, 50},
    {3250, 40},  {3220, 30}, {3200, 20}, {3000, 10}, {2800, 0},
};

static int interpolate(const point_t *curve, size_t n, int mv)
{
    if (mv >= curve[0].mv) {
        return 100;
    }
    for (size_t i = 1; i < n; i++) {
        if (mv >= curve[i].mv) {
            const int span_mv = curve[i - 1].mv - curve[i].mv;
            const int span_pct = curve[i - 1].pct - curve[i].pct;
            return curve[i].pct + (mv - curve[i].mv) * span_pct / span_mv;
        }
    }
    return 0;
}

int battery_percent(battery_chem_t chem, int mv)
{
    if (chem == BATTERY_LIFEPO4) {
        return interpolate(LIFEPO4, sizeof(LIFEPO4) / sizeof(LIFEPO4[0]), mv);
    }
    return interpolate(LIPO, sizeof(LIPO) / sizeof(LIPO[0]), mv);
}
