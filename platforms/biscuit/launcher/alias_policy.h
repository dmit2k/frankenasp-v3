#ifndef ASP1_ALIAS_POLICY_H
#define ASP1_ALIAS_POLICY_H
#include <stddef.h>
/* Biscuit: seven microphones, /proc/device-tree/idme/miccal.0 .. .6 (the same values as /proc/idme). */
#define ASP_MICCAL_COUNT 7
int asp_alias_paths(unsigned index, char name[24], char target[80]);
int asp_alias_exact(unsigned index, const char *link, size_t length);
#endif
