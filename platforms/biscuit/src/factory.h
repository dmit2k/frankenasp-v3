#ifndef BISCUIT_FACTORY_H
#define BISCUIT_FACTORY_H
#include "descriptor.h"
#define BISCUIT_QUANTUM 128u
#define BISCUIT_IN_STRIDE 27u
#define BISCUIT_CHANNELS 9u
#define BISCUIT_MICS 7u
#define BISCUIT_REF_L_OFFSET 21u
#define BISCUIT_REF_R_OFFSET 24u
#define BISCUIT_SPK_FRAMES 384u
#define BISCUIT_MAX_LEAD 8u
typedef struct {int32_t sec,nsec;} asp_time32;
typedef struct {uint32_t reserved;int32_t full_init;char config_dir[248];} biscuit_init_info;
typedef struct {
 int32_t (*init)(const biscuit_init_info*);
 void *(*create)(uint32_t,uint32_t,uint32_t,uint32_t,uint32_t,uint32_t,uint32_t);
 int32_t (*process)(void*,const void*,uint32_t*,void*,uint32_t*,int32_t,asp_time32);
 int32_t (*destroy)(void*);
 void (*deinit)(void);
 int32_t (*set_device)(void*,uint32_t);
 int32_t (*ref_sync)(void*,int32_t);
 /* Optional: NULL when the library does not export it. */
 int32_t (*command)(void*,int32_t,uint32_t,const void*,uint32_t*,void*);
} factory_abi;
typedef struct {
 factory_abi abi;
 void *asr,*speaker;
 int use_speaker,initialized,terminal,closed;
 int16_t last_l,last_r;
 uint64_t quantum_index;
 unsigned lead,delay_head;
 uint8_t delay[BISCUIT_MAX_LEAD+1][BISCUIT_QUANTUM*BISCUIT_IN_STRIDE] __attribute__((aligned(16)));
 int16_t ref48[BISCUIT_SPK_FRAMES*2] __attribute__((aligned(16)));
 int16_t spk_out[BISCUIT_SPK_FRAMES*2] __attribute__((aligned(16)));
} factory_adapter;
int asp_vendor_load(factory_abi*);
void asp_vendor_unload(void);
int factory_open(factory_adapter*,const factory_abi*);
int factory_process(factory_adapter*,const uint8_t raw[BISCUIT_QUANTUM*BISCUIT_IN_STRIDE],int16_t out[BISCUIT_QUANTUM]);
int factory_command(factory_adapter*,int32_t command,int32_t value);
int factory_close(factory_adapter*);
#endif
