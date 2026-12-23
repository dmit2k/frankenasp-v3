#include "../launcher/state_env.h"

#include <assert.h>

int main(void)
{
    static const char *const refused[] = {"", "0", "11", "1 ", " 1", "01", "true", "1\nLD_PRELOAD=/x"};
    assert(strcmp(asp_state_env("1"), "TECHO5_ASP_STATE=1") == 0);
    assert(asp_state_env(NULL) == NULL);
    for (size_t i = 0; i < sizeof refused / sizeof refused[0]; ++i)
        assert(asp_state_env(refused[i]) == NULL);
    return 0;
}
