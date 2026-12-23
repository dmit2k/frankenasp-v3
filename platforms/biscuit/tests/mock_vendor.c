#include "../src/factory.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static unsigned load_n,unload_n,init_n,create_n,device_n,sync_n,speaker_n,asr_n,destroy_n,deinit_n;
static int bad, speaker_live, asr_live;
static uint8_t speaker_handle,asr_handle;
static int16_t last_l,last_r;

static int fault(const char *s) {
 const char *v=getenv("ASP1_TEST_FAULT");
 return v && !strcmp(v,s);
}

static int sequence(void) { return getenv("ASP1_TEST_SEQUENCE")!=NULL; }

static unsigned lead(void) {
 if(getenv("BISCUIT_ASP_NO_SPEAKER_REF")) return 0;
 const char *s=getenv("BISCUIT_ASP_LEAD");
 return s && s[0]>='0' && s[0]<='8' ? (unsigned)(s[0]-'0') : 2u;
}

static uint32_t sample24(uint64_t frame,unsigned ch) {
 static const uint32_t edge[]={0,1,255,256,0x7fffff,0x800000,0xffff00,0xffffff};
 if(frame%37u<8u) return edge[(frame+ch)%8u];
 return (uint32_t)((frame*104729u+ch*99991u+0x123457u)&0xffffffu);
}

static int16_t top16(uint32_t u) { return (int16_t)(uint16_t)(u>>8); }

static void flag(const char *what) {
 if(!bad) fprintf(stderr,"mock: contract violation: %s\n",what);
 bad=1;
}

static int32_t mock_init(const biscuit_init_info *info) {
 ++init_n;
 puts("mock vendor stdout chatter, must not appear in wire");
 if(!info || info->reserved || info->full_init ||
    strcmp(info->config_dir,"/vendor/etc/audio-algorithms/asp.cfg")) flag("init info");
 return fault("init") ? -1 : 0;
}

static void *mock_create(uint32_t type,uint32_t fmt,uint32_t ch,uint32_t rate,
                         uint32_t ofmt,uint32_t och,uint32_t orate) {
 ++create_n;
 if(type==3u) {
  if(fmt!=1u || ch!=2u || rate!=48000u || ofmt!=1u || och!=2u || orate!=48000u) flag("speaker geometry");
  if(fault("create-speaker")) return NULL;
  speaker_live=1;
  return &speaker_handle;
 }
 if(type==0u) {
  if(fmt!=6u || ch!=BISCUIT_CHANNELS || rate!=16000u || ofmt!=1u || och!=1u || orate!=16000u) flag("asr geometry");
  if(fault("create-asr")) return NULL;
  asr_live=1;
  return &asr_handle;
 }
 flag("pipeline type");
 return NULL;
}

static int32_t mock_device(void *p,uint32_t device) {
 ++device_n;
 if(p!=&speaker_handle || device!=2u || asr_n || speaker_n) flag("set_device");
 return fault("device") ? -1 : 0;
}

static int32_t mock_sync(void *p,int32_t status) {
 ++sync_n;
 if(p!=&asr_handle || status!=2) flag("ref sync");
 return fault("ref") ? -1 : 0;
}

static int32_t mock_command(void *p,int32_t command,uint32_t size,const void *in,uint32_t *out_size,void *out) {
 int32_t value=-1;
 if(p || size!=sizeof(value) || !in || out_size || out || !asr_live) flag("command arguments");
 else memcpy(&value,in,sizeof(value));
 fprintf(stderr,"mock: command %d=%d at asr=%u\n",command,value,asr_n);
 return fault("command") || (fault("command-once") && !asr_n) || (fault("command-stop") && value==0) ? -38 : 0;
}

static int32_t speaker_process(const int16_t *in,uint32_t *ni,uint32_t *no) {
 if(*ni!=BISCUIT_SPK_FRAMES || *no!=BISCUIT_SPK_FRAMES) flag("speaker request");
 if(sequence()) {
  for(unsigned n=0;n<BISCUIT_QUANTUM;n++) {
   uint64_t frame=(uint64_t)speaker_n*BISCUIT_QUANTUM+n;
   int32_t l=top16(sample24(frame,7)),r=top16(sample24(frame,8));
   for(unsigned k=0;k<3;k++) {
    int32_t yl=last_l+((l-last_l)*(int32_t)(k+1))/3;
    int32_t yr=last_r+((r-last_r)*(int32_t)(k+1))/3;
    if(in[(n*3+k)*2]!=yl || in[(n*3+k)*2+1]!=yr) {flag("reference interpolation");return -1;}
   }
   last_l=(int16_t)l;last_r=(int16_t)r;
  }
 }
 ++speaker_n;
 if(fault("speaker-consumed")) *ni=BISCUIT_SPK_FRAMES-1;
 if(fault("speaker-count")) *no=BISCUIT_SPK_FRAMES-1;
 return fault("speaker-process") ? -1 : 0;
}

static int32_t asr_process(const uint8_t *in,uint32_t *ni,int16_t *out,uint32_t *no,asp_time32 ts) {
 if(*ni!=BISCUIT_QUANTUM || *no!=BISCUIT_QUANTUM) flag("asr request");
 uint64_t q=asr_n;
 if(ts.sec!=(int32_t)(q/125u) || ts.nsec!=(int32_t)((q%125u)*8000000u)) flag("timestamp");
 unsigned d=lead();
 for(unsigned n=0;n<BISCUIT_QUANTUM;n++) {
  const uint8_t *f=in+(size_t)n*BISCUIT_IN_STRIDE;
  if(sequence()) {
   for(unsigned ch=0;ch<BISCUIT_CHANNELS;ch++) {
    uint32_t u=(uint32_t)f[ch*3] | (uint32_t)f[ch*3+1]<<8 | (uint32_t)f[ch*3+2]<<16;
    uint32_t want=q<d ? 0u : sample24((q-d)*BISCUIT_QUANTUM+n,ch);
    if(u!=want) {flag("capture delay");return -1;}
   }
  }
  out[n]=(int16_t)(uint16_t)((uint32_t)f[1] | (uint32_t)f[2]<<8);
 }
 ++asr_n;
 if(fault("asr-consumed")) *ni=BISCUIT_QUANTUM-1;
 if(fault("asr-count")) *no=BISCUIT_QUANTUM-1;
 return fault("asr-process") || (asr_n==5 && fault("asr-process-late")) ? -1 : 0;
}

static int32_t mock_process(void *p,const void *in,uint32_t *ni,void *out,uint32_t *no,int32_t flags,asp_time32 ts) {
 if(flags || !in || !out || !ni || !no) {flag("process arguments");return -1;}
 if(p==&speaker_handle) {
  if(!speaker_live || speaker_n!=asr_n || ts.sec || ts.nsec) flag("Speaker order/timestamp");
  return speaker_process(in,ni,no);
 }
 if(p==&asr_handle) {
  if(!asr_live || (speaker_live && speaker_n!=asr_n+1)) flag("ASR order");
  return asr_process(in,ni,out,no,ts);
 }
 flag("process handle");
 return -1;
}

static int32_t mock_destroy(void *p) {
 ++destroy_n;
 if(p==&asr_handle && asr_live) asr_live=0;
 else if(p==&speaker_handle && speaker_live && !asr_live) speaker_live=0;
 else flag("destroy order");
 return fault("destroy") ? -1 : 0;
}

static void mock_deinit(void) {
 if(speaker_live || asr_live) flag("deinit before destroy");
 ++deinit_n;
}

int asp_vendor_load(factory_abi *v) {
 ++load_n;
 if(fault("load")) return -1;
 v->init=mock_init;
 v->create=mock_create;
 v->process=mock_process;
 v->destroy=mock_destroy;
 v->deinit=mock_deinit;
 v->set_device=mock_device;
 v->ref_sync=mock_sync;
 v->command=fault("no-command") ? NULL : mock_command;
 return 0;
}

void asp_vendor_unload(void) { ++unload_n; }

__attribute__((destructor)) static void summary(void) {
 fprintf(stderr,"mock: load=%u init=%u create=%u device=%u sync=%u speaker=%u asr=%u destroy=%u deinit=%u unload=%u violation=%d\n",
         load_n,init_n,create_n,device_n,sync_n,speaker_n,asr_n,destroy_n,deinit_n,unload_n,bad);
}
