/* Battery charge estimate; hardware-independent, so it is unit-tested on the host. */
#pragma once

#ifdef __cplusplus
extern "C" {
#endif

typedef enum {
    BATTERY_LIPO,    /**< Li-ion / LiPo, 4.2 V full, 3.3 V empty */
    BATTERY_LIFEPO4, /**< LiFePO4, 3.4 V full at rest, 2.8 V empty, very flat curve */
} battery_chem_t;

/**
 * Approximate charge of a single cell at rest, 0..100 %. LiFePO4 stays within
 * about 3.2-3.3 V for most of its capacity, so its middle range is coarse.
 */
int battery_percent(battery_chem_t chem, int mv);

#ifdef __cplusplus
}
#endif
