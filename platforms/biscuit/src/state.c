#include "state.h"
#include "io.h"
#ifdef ASP_BIONIC
#include "bionic_compat.h"
#else
#include <string.h>
#endif

/* Verified against the qualified Biscuit 8146 library. Other command mappings
 * are intentionally not implemented until their semantics are validated. */
#define CMD_SET_LISTENING_MODE 146

/* A nonzero return from the vendor command is not proof that its state was
 * unchanged. Reassert the current desired state on the next exchange, even
 * after a reversal. Never continue indefinitely with an uncertain DSP state. */
int asp_state_apply(asp_state *s,factory_adapter *a,const uint8_t header[ASP_STATE_BYTES]) {
 uint16_t flags=(uint16_t)(header[0] | (uint16_t)((uint16_t)header[1]<<8));
 uint16_t desired=flags&ASP_STATE_LISTENING;
 if(!s->uncertain && desired==s->applied) return 0;
 if(!factory_command(a,CMD_SET_LISTENING_MODE,desired?1:0)) {
  s->applied=desired;s->failures=0;s->uncertain=0;
  return 0;
 }
 s->uncertain=1;
 if(++s->failures<ASP_STATE_MAX_FAILURES) return 0;
 static const char stopped[]="biscuit: asp_command keeps failing, ending uncertain DSP session\n";
 (void)asp_write_exact(2,(const uint8_t*)stopped,sizeof(stopped)-1);
 return -1;
}
