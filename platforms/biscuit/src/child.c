#include "io.h"
#include "runtime.h"
#include "state.h"
#ifdef ASP_BIONIC
#include "bionic_compat.h"
#else
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#endif

static void diagnostic(const char *s) { (void)asp_write_exact(2,(const uint8_t*)s,strlen(s)); }

/* TECHO5 sets this for a helper that may ask for the device's state; READY 0xa6 is how it asks. */
static int state_offered(void) {
 const char *s=getenv("TECHO5_ASP_STATE");
 return s && !strcmp(s,"1");
}

int main(int argc,char **argv) {
 (void)argv;
 if(argc!=1) {diagnostic("biscuit: no CLI arguments accepted\n");return 2;}
 int wire=dup(1);
 if(wire<0 || dup2(2,1)<0) {diagnostic("biscuit: stdout isolation failure\n");return 2;}
 int rc=2,started=0,stateful=0;
 asp_state state={0};
 uint8_t *descriptor_bytes=NULL,*input=NULL;
 size_t length=0;
 static asp_descriptor d;
 static asp_runtime runtime;
 factory_abi abi;
 if(asp_read_fd(0,&descriptor_bytes,&length) || asp_decode(descriptor_bytes,length,&d)) {
  diagnostic("biscuit: invalid PCM-only descriptor\n");goto done;
 }
 if(asp_admit(&d,&runtime)) {diagnostic("biscuit: unsupported PCM geometry\n");goto done;}
 if(asp_vendor_load(&abi)) {diagnostic("biscuit: factory library binding failed before READY\n");goto done_vendor;}
 if(asp_runtime_open(&runtime,&abi)) {diagnostic("biscuit: factory pipeline initialization failed before READY\n");goto done_vendor;}
 started=1;
 input=malloc(d.input_bytes);
 if(!input) {diagnostic("biscuit: input buffer allocation failed\n");goto done_vendor;}
 {
  stateful=state_offered() && abi.command;
  uint8_t ready=stateful?ASP_READY_STATE_BYTE:ASP_READY_BYTE;
  if(asp_write_exact(wire,&ready,1)) goto done_vendor;
 }
 diagnostic("biscuit: factory ASP ready\n");
 if(stateful) diagnostic("biscuit: TECHO5 device state enabled\n");
 for(;;) {
  uint8_t header[ASP_STATE_BYTES];
  int got;
  if(stateful) {
   got=asp_read_exact(0,header,sizeof(header));
   if(!got) {rc=0;break;}
   if(got<0) {diagnostic("biscuit: truncated state header\n");break;}
  }
  got=asp_read_exact(0,input,d.input_bytes);
  if(!got && !stateful) {rc=0;break;}
  if(got<=0) {diagnostic("biscuit: truncated input PCM\n");break;}
  if(stateful && asp_state_apply(&state,&runtime.factory,header)) break;
  uint8_t output[ASP_OUTPUT_BYTES];
  if(asp_step(&runtime,input,output) || asp_write_exact(wire,output,ASP_OUTPUT_BYTES)) {
   diagnostic("biscuit: vendor process or PCM write failure\n");break;
  }
 }
done_vendor:
 if(started && asp_runtime_close(&runtime)) rc=2;
 asp_vendor_unload();
done:
 free(input);
 free(descriptor_bytes);
 (void)close(wire);
 return rc;
}
