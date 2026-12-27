#ifndef RADAR_FACTORY_H
#define RADAR_FACTORY_H
#include "descriptor.h"
#define RADAR_QUANTUM 128u
#define RADAR_IN_STRIDE 27u
#define RADAR_CHANNELS 9u
#define RADAR_MICS 7u
#define RADAR_REF_L_OFFSET 21u
#define RADAR_REF_R_OFFSET 24u
#define RADAR_SPK_FRAMES 384u
#define RADAR_MAX_LEAD 8u
typedef struct {int32_t sec,nsec;} asp_time32;
typedef struct {uint32_t reserved;int32_t full_init;char config_dir[248];} radar_init_info;
typedef struct {
 int32_t (*init)(const radar_init_info*);
 void *(*create)(uint32_t,uint32_t,uint32_t,uint32_t,uint32_t,uint32_t,uint32_t);
 int32_t (*process)(void*,const void*,uint32_t*,void*,uint32_t*,int32_t,asp_time32);
 int32_t (*destroy)(void*);
 void (*deinit)(void);
 int32_t (*set_device)(void*,uint32_t);
 int32_t (*ref_sync)(void*,int32_t);
} factory_abi;
typedef struct {
 factory_abi abi;
 void *asr,*speaker;
 int use_speaker,initialized,terminal,closed;
 int16_t last_l,last_r;
 uint64_t quantum_index;
 unsigned lead,delay_head;
 uint8_t delay[RADAR_MAX_LEAD+1][RADAR_QUANTUM*RADAR_IN_STRIDE] __attribute__((aligned(16)));
 int16_t ref48[RADAR_SPK_FRAMES*2] __attribute__((aligned(16)));
 int16_t spk_out[RADAR_SPK_FRAMES*2] __attribute__((aligned(16)));
} factory_adapter;
int asp_vendor_load(factory_abi*);
void asp_vendor_unload(void);
int factory_open(factory_adapter*,const factory_abi*);
int factory_process(factory_adapter*,const uint8_t raw[RADAR_QUANTUM*RADAR_IN_STRIDE],int16_t out[RADAR_QUANTUM]);
int factory_close(factory_adapter*);
#endif
