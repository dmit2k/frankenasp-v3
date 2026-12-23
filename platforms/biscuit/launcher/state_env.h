#ifndef BISCUIT_STATE_ENV_H
#define BISCUIT_STATE_ENV_H
#include <string.h>
/* The child's environment is fixed. TECHO5's state opt-in is the one variable let through, and only as TECHO5 sets it. */
static inline char *asp_state_env(const char *value)
{
    return value && strcmp(value, "1") == 0 ? "TECHO5_ASP_STATE=1" : NULL;
}
#endif
