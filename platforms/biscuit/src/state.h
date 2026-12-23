#ifndef BISCUIT_STATE_H
#define BISCUIT_STATE_H
#include "factory.h"
/* TECHO5's state header (docs/external-asp.md, "Knowing what the device is doing"): flags, then two reserved bytes. */
#define ASP_STATE_BYTES 4u
#define ASP_STATE_LISTENING 0x0004u
/* After three unsuccessful attempts the actual DSP state is uncertain. End the helper session, so TECHO5 can recover. */
#define ASP_STATE_MAX_FAILURES 3u
typedef struct {
 uint16_t applied;
 unsigned failures;
 unsigned uncertain;
} asp_state;
int asp_state_apply(asp_state*,factory_adapter*,const uint8_t header[ASP_STATE_BYTES]);
#endif
