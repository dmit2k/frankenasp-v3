#include "runtime.h"
#ifdef ASP_BIONIC
#include "bionic_compat.h"
#else
#include <string.h>
#endif

int asp_admit(const asp_descriptor *d,asp_runtime *r) {
 if(!d || !r || d->buffer_count!=1 || d->channel_count!=BISCUIT_CHANNELS || d->input_bytes!=320u*BISCUIT_IN_STRIDE) return -1;
 const asp_buffer *b=&d->buffers[0];
 if(b->offset || b->length!=320u*BISCUIT_IN_STRIDE || b->sample_rate!=16000 || b->frames!=320 ||
    b->stride!=BISCUIT_IN_STRIDE || b->format!=2 || b->valid_bits!=24 || b->lsb_shift ||
    b->channels!=BISCUIT_CHANNELS || b->first_channel) return -1;
 for(unsigned i=0;i<BISCUIT_CHANNELS;i++) {
  const asp_channel *c=&d->channels[i];
  if(c->buffer_index || c->role!=(i<BISCUIT_MICS?1:2) ||
     c->role_index!=(i<BISCUIT_MICS?i:i-BISCUIT_MICS) || c->frame_offset!=i*3u) return -1;
 }
 memset(r,0,sizeof(*r));r->geometry=*d;return 0;
}

int asp_runtime_open(asp_runtime *r,const factory_abi *abi) {
 if(!r || factory_open(&r->factory,abi)) return -1;
 r->available=64;
 return 0;
}

static int emit_quantum(asp_runtime *r) {
 if(r->pending!=BISCUIT_QUANTUM || r->available>512) return -1;
 int16_t produced[BISCUIT_QUANTUM];
 if(factory_process(&r->factory,r->quantum,produced)) return -1;
 memcpy(r->fifo+r->available,produced,sizeof(produced));
 r->available+=BISCUIT_QUANTUM;r->pending=0;++r->quanta;return 0;
}

int asp_step(asp_runtime *r,const uint8_t *input,uint8_t out[ASP_OUTPUT_BYTES]) {
 if(!r || !input || !out || r->factory.closed || r->factory.terminal) return -1;
 for(unsigned frame=0;frame<320;frame++) {
  memcpy(r->quantum+(size_t)r->pending*BISCUIT_IN_STRIDE,input+(size_t)frame*BISCUIT_IN_STRIDE,BISCUIT_IN_STRIDE);
  if(++r->pending==BISCUIT_QUANTUM && emit_quantum(r)) return -1;
 }
 if(r->available<320) return -1;
 for(unsigned i=0;i<320;i++) {
  uint16_t v=(uint16_t)r->fifo[i];out[i*2u]=(uint8_t)v;out[i*2u+1u]=(uint8_t)(v>>8);
 }
 r->available-=320;
 memmove(r->fifo,r->fifo+320,(size_t)r->available*sizeof(r->fifo[0]));
 ++r->exchanged;return 0;
}

int asp_runtime_close(asp_runtime *r) { return r?factory_close(&r->factory):-1; }
