#include "factory.h"
#include "io.h"
#ifdef ASP_BIONIC
#include "bionic_compat.h"
#include "sha256.h"
#else
#include <dlfcn.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#endif

#define FACTORY_PATH "/system/lib/libasp.so"
#define CONFIG_DIR "/vendor/etc/audio-algorithms/asp.cfg"
#define PIPE_ASR 0u
#define PIPE_SPEAKER 3u
#define FMT_PCM16 1u
#define FMT_PCM24_PACKED 6u
#define DEVICE_OUT_SPEAKER 2u

static void report(const char *s) { (void)asp_write_exact(2,(const uint8_t*)s,strlen(s)); }

static void report_u32(uint32_t v) {
 char t[11];
 unsigned n=sizeof(t);
 do {t[--n]=(char)('0'+v%10u);v/=10u;} while(v);
 (void)asp_write_exact(2,(const uint8_t*)t+n,sizeof(t)-n);
}

static void report_frames(const char *what,uint32_t in,uint32_t out,uint32_t want) {
 report("radar: ");report(what);report(" frames consumed=");report_u32(in);
 report(" produced=");report_u32(out);report(" expected=");report_u32(want);report("\n");
}

#ifndef ASP_TEST_ONLY
#ifndef RADAR_UNPINNED
static const uint8_t qualified_asp_sha256[32] = {
 0xbb, 0xf6, 0x9e, 0x37, 0x5a, 0x13, 0x03, 0xf0,
 0xc7, 0x1f, 0x0c, 0x6b, 0x6f, 0x7c, 0x44, 0xa2,
 0xdf, 0xac, 0x6d, 0xd6, 0x9c, 0xa3, 0xc4, 0xbf,
 0x09, 0x4a, 0x85, 0x96, 0x4f, 0x9f, 0x56, 0xab
};
static const uint8_t deployment_config_sha256[32] = {
 0xe2, 0x14, 0xee, 0xae, 0x6c, 0xf0, 0x0a, 0xd9,
 0x74, 0x57, 0x7e, 0x7c, 0x99, 0xfd, 0xf1, 0xb6,
 0x1e, 0xa1, 0xb3, 0x7a, 0xdb, 0x5a, 0x7e, 0xb4,
 0x7d, 0xc1, 0x0c, 0x4e, 0x53, 0x47, 0x96, 0xcb
};

static int validate_factory_file(const char *path,const uint8_t expected[32]) {
 uint8_t digest[32];
 if(file_sha256(path,digest) || memcmp(digest,expected,sizeof(digest))) {
  report("radar: unsupported factory profile: ");report(path);report("\n");
  return -1;
 }
 return 0;
}
#endif

static void *library;

static int bind_one(const char *name,void *out) {
 void *address=dlsym(library,name);
 if(!address) {report("radar: missing export ");report(name);report("\n");return -1;}
 memcpy(out,&address,sizeof(address));
 return 0;
}

int asp_vendor_load(factory_abi *v) {
 if(!v || library) return -1;
 memset(v,0,sizeof(*v));
 #ifndef RADAR_UNPINNED
 if(validate_factory_file(FACTORY_PATH,qualified_asp_sha256) ||
    validate_factory_file(CONFIG_DIR,deployment_config_sha256)) return -1;
#else
 report("radar: factory qualification disabled (research build)\n");
#endif
 library=dlopen(FACTORY_PATH,2);
 if(!library) {
  const char *e=dlerror();
  report("radar: dlopen libasp failed: ");report(e?e:"?");report("\n");
  return -1;
 }
 if(bind_one("asp_parameterized_init",&v->init) || bind_one("asp_create_pipeline",&v->create) ||
    bind_one("asp_process",&v->process) || bind_one("asp_destroy_pipeline",&v->destroy) ||
    bind_one("asp_deinit",&v->deinit) || bind_one("asp_set_device",&v->set_device) ||
    bind_one("asp_set_ext_ref_sync_status",&v->ref_sync)) {
  asp_vendor_unload();memset(v,0,sizeof(*v));return -1;
 }
 return 0;
}

void asp_vendor_unload(void) {
 if(library) {(void)dlclose(library);library=NULL;}
}
#endif

int factory_close(factory_adapter *a) {
 if(!a || a->closed) return 0;
 a->closed=1;
 int rc=0;
 if(a->asr) {void *p=a->asr;a->asr=NULL;if(a->abi.destroy(p)) rc=-1;}
 if(a->speaker) {void *p=a->speaker;a->speaker=NULL;if(a->abi.destroy(p)) rc=-1;}
 if(a->initialized) {a->initialized=0;a->abi.deinit();}
 return rc;
}

int factory_open(factory_adapter *a,const factory_abi *v) {
 if(!a) return -1;
 memset(a,0,sizeof(*a));
 if(!v || !v->init || !v->create || !v->process || !v->destroy || !v->deinit || !v->set_device || !v->ref_sync) {
  a->terminal=1;return -1;
 }
 a->abi=*v;
 static radar_init_info info;
 memset(&info,0,sizeof(info));
 strcpy(info.config_dir,CONFIG_DIR);
 int rc=a->abi.init(&info);
 if(rc) {report("radar: asp init failed\n");a->terminal=1;return -1;}
 a->initialized=1;
 a->use_speaker=getenv("RADAR_ASP_NO_SPEAKER_REF")==NULL;
 {
  const char *s=getenv("RADAR_ASP_LEAD");
  a->lead=s && s[0]>='0' && s[0]<='8' ? (unsigned)(s[0]-'0') : 2u;
  if(!a->use_speaker) a->lead=0;
 }
 if(a->use_speaker) {
  a->speaker=a->abi.create(PIPE_SPEAKER,FMT_PCM16,2,48000,FMT_PCM16,2,48000);
  if(!a->speaker) {report("radar: speaker pipeline failed\n");goto failed;}
  if(a->abi.set_device(a->speaker,DEVICE_OUT_SPEAKER)) {report("radar: set_device failed\n");goto failed;}
 }
 a->asr=a->abi.create(PIPE_ASR,FMT_PCM24_PACKED,RADAR_CHANNELS,16000,FMT_PCM16,1,16000);
 if(!a->asr) {report("radar: asr pipeline failed\n");goto failed;}
 if(a->use_speaker) {
  const char *s=getenv("RADAR_ASP_REF_SYNC");
  int32_t status=s && s[0]>='0' && s[0]<='9' ? s[0]-'0' : 2;
  if(status && a->abi.ref_sync(a->asr,status)) {report("radar: ref sync status failed\n");goto failed;}
 }
 return 0;
failed:
 a->terminal=1;(void)factory_close(a);return -1;
}

static int16_t ref_sample(const uint8_t *frame,unsigned offset) {
 return (int16_t)((uint16_t)frame[offset+1] | (uint16_t)((uint16_t)frame[offset+2]<<8));
}

static void upsample(factory_adapter *a,const uint8_t *raw) {
 for(unsigned n=0;n<RADAR_QUANTUM;n++) {
  const uint8_t *f=raw+(size_t)n*RADAR_IN_STRIDE;
  int32_t l=ref_sample(f,RADAR_REF_L_OFFSET),r=ref_sample(f,RADAR_REF_R_OFFSET);
  for(unsigned k=0;k<3;k++) {
   int32_t yl=a->last_l+((l-a->last_l)*(int32_t)(k+1))/3;
   int32_t yr=a->last_r+((r-a->last_r)*(int32_t)(k+1))/3;
   a->ref48[(n*3+k)*2]=(int16_t)yl;
   a->ref48[(n*3+k)*2+1]=(int16_t)yr;
  }
  a->last_l=(int16_t)l;a->last_r=(int16_t)r;
 }
}

int factory_process(factory_adapter *a,const uint8_t raw[RADAR_QUANTUM*RADAR_IN_STRIDE],int16_t out[RADAR_QUANTUM]) {
 if(!a || !raw || !out || a->terminal || a->closed || !a->asr) return -1;
 uint64_t sec=a->quantum_index/125u;
 if(sec>(uint64_t)INT32_MAX) {a->terminal=1;return -1;}
 asp_time32 ts={(int32_t)sec,(int32_t)((a->quantum_index%125u)*UINT64_C(8000000))};
 if(a->use_speaker) {
  upsample(a,raw);
  uint32_t si=RADAR_SPK_FRAMES,so=RADAR_SPK_FRAMES;
  asp_time32 zero={0,0};
  if(a->abi.process(a->speaker,a->ref48,&si,a->spk_out,&so,0,zero)) {
   report("radar: speaker process failed\n");a->terminal=1;return -1;
  }
  if(si!=RADAR_SPK_FRAMES || so!=RADAR_SPK_FRAMES) {
   report_frames("speaker",si,so,RADAR_SPK_FRAMES);a->terminal=1;return -1;
  }
 }
 static uint8_t in[RADAR_QUANTUM*RADAR_IN_STRIDE] __attribute__((aligned(16)));
 if(a->lead) {
  unsigned slots=a->lead+1;
  memcpy(a->delay[a->delay_head],raw,sizeof(in));
  unsigned oldest=(a->delay_head+1)%slots;
  memcpy(in,a->delay[oldest],sizeof(in));
  a->delay_head=oldest;
 } else {
  memcpy(in,raw,sizeof(in));
 }
 uint32_t ni=RADAR_QUANTUM,no=RADAR_QUANTUM;
 int rc=a->abi.process(a->asr,in,&ni,out,&no,0,ts);
 if(rc) {
  report("radar: asr process failed\n");a->terminal=1;return -1;
 }
 if(ni!=RADAR_QUANTUM || no!=RADAR_QUANTUM) {
  report_frames("asr",ni,no,RADAR_QUANTUM);a->terminal=1;return -1;
 }
 ++a->quantum_index;
 return 0;
}
