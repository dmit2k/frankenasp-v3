# Echo Dot (2nd generation) — Biscuit

**Experimental FrankenASP V3 platform** for the **Echo Dot (2nd generation)** (`biscuit`, model RS03QR, MT8163) running TECHO5 Dot. Derived from the Crown platform: same helper structure, launcher and release packaging, with the Dot's nine-channel capture.

Tested offline (qemu-arm, the factory libraries from the owner's OTA, the unit's own microphone calibration) and on one Echo Dot 2 under TECHO5 Dot v1.0.92 ([Hardware testing](#hardware-testing-one-echo-dot-2-2026-12-06)). The device results were taken with the first `nobinder.so`; the current one ([Binder stand-in](#binder-stand-in-nobinderso)) has only run under qemu.

## Supported firmware

| Fire OS | Amazon build | `libasp.so` SHA-256 |
| --- | --- | --- |
| **6.5.7.4.1** (NS65741/8146) | **0013222531716** | `2c31941370319730f97f808b220f94e91184c014e59abd409f1e7c8a2677f090` |

The full OTA is `update-kindle-biscuit_puffin-NS65741_user_8146_0013222531716.bin` (MD5 `8ca06ee4ef2806c974d2944b7fadd543`). `asp-extractor extract` reads it as is (85 files).

## How it works

TECHO5 Dot captures one interleaved stream: 9 × S24_3LE at 16 kHz, microphones on channels 0–6 and the hardware playback loopback (left, right) on channels 7–8. Its External ASP descriptor is 116 bytes (one buffer, 320 frames, stride 27; checked against TECHO5 v1.6.64's encoder).

The helper drives the factory library as Crown's does:

- `asp_parameterized_init({0, 0, "/vendor/etc/audio-algorithms/asp.cfg"})`.
- A Speaker pipeline (`asp_create_pipeline(3, pcm16, 2, 48000, pcm16, 2, 48000)`, `asp_set_device(2)`), fed with the loopback channels upsampled by 3. It fills the factory echo-reference buffer.
- An ASR pipeline (`asp_create_pipeline(0, pcm24 packed, 9, 16000, pcm16, 1, 16000)`) fed with the whole capture, delayed by two 8 ms quanta so the reference leads.
- `asp_set_ext_ref_sync_status(asr, 2)`.
- `Pipelines.Speaker.Passthrough=true` in the deployed `asp.cfg` (`factory-config-transform.json`), as on Crown. Biscuit's `asp.cfg` says `"ERB settings": {"Matching type": "none"}`, but the factory echo canceller still needs the passthrough: without it the reference has no effect (below).

Two differences from Crown:

- **Binder.** Biscuit's `libasp.so` pulls in `libshm.so` (through `liblipc` / `libace_osal`), whose constructor calls `ProcessState::self()`. Bionic's libbinder terminates the process when it cannot open the driver, and the launcher's private `/dev` has none. (TECHO5 Dot's kernel does have `/dev/binder`, but nothing serves it.) `src/nobinder.c` is preloaded into the child (`LD_PRELOAD=/factory/nobinder.so`, set by the launcher) and stands in for the driver: see [Binder stand-in](#binder-stand-in-nobinderso). Without it the child aborts under qemu at load.
- **Seven calibration nodes.** The Dot's device tree has `idme/miccal.0` … `.6` (the same values as `/proc/idme/miccal.N`), so the installer's discovery finds seven, and the launcher requires all seven.

The ASR path itself uses four of the seven microphones (`AFE.cfg` "ASR MicChannelMapper": channels 1, 2, 4, 5).

The helper sends factory ASR samples unchanged, low-bit metadata included. Before loading the factory library, the child checks the hashes of `libasp.so` and of the deployed (transformed) `asp.cfg`; with the original `asp.cfg` it fails before READY.

## Device state (TECHO5 v1.6.86 / Dot v1.0.113 and later)

TECHO5 can tell a helper what the device is doing ([External ASP](https://github.com/HuskerMinion/techo5/blob/main/docs/external-asp.md), "Knowing what the device is doing"). It starts the helper with `TECHO5_ASP_STATE=1`; a helper that answers READY with `0xA6` instead of `0xA5` then gets a 4-byte header before each exchange's PCM.

- The launcher gives the child a fixed environment. It lets this one variable through, and only with the value `1`.
- The child answers `0xA6` when the variable is there and `libasp.so` exports `asp_command`. Otherwise it answers `0xA5` and nothing changes, so older TECHO5 versions keep working.
- The listening flag (`0x0004`) becomes `SET_LISTENING_MODE` (command 146, int32 1 at the start and 0 at the end). While it is set, the factory front end treats the audio as an utterance.
- Successful state changes are sent at exchange boundaries, before processing the received block. On a command failure the next exchange reasserts the current desired state; after three consecutive failures the child ends the session so TECHO5 falls back and can relaunch it. This avoids leaving the DSP indefinitely in an uncertain listening state.
- Speaker, reply and voice-turn flags are currently ignored. Their factory command semantics require separate validation. Research builds that bypass the qualified factory hash do not negotiate device state.

The command number, int32 argument and NULL pipeline handle were confirmed by the contributor against the qualified 8146 `libasp.so` (static disassembly). The listening flag is an approximation of the original DSP event; the capture quantum assembly and existing two-quantum ASR delay mean exchange boundaries are not exact factory utterance timestamps. Contributor results under qemu-arm with the 8146 factory files (synthetic audio, placeholder microphone calibration; launcher only built):

- With no offer, and with `0xA6` while no flag is set, the top 15 bits of every sample equal the helper's output before this change (30 s).
- The listening flag reaches the library ("Utterance start detected" / "Utterance end detected" in its log), and the output first differs 6 to 54 ms after the start of the exchange that carried it (five positions).
- A command in every exchange does not measurably lengthen an exchange.

State forwarding has not been validated on a physical Dot; its effect on recognition is not measured.

## Binder stand-in (nobinder.so)

`open` and `openat` of `/dev/binder`, `/dev/vndbinder` and `/dev/hwbinder` return `/dev/zero`. Binder requests are answered when the descriptor they are made on is `/dev/zero` (character device 1:5, asked of the kernel each time):

| Request (32-bit ABI) | Answer |
| --- | --- |
| `BINDER_VERSION` | protocol 7 (`EFAULT` without a buffer) |
| `BINDER_SET_MAX_THREADS`, `BINDER_THREAD_EXIT` | success |
| `BINDER_WRITE_READ` and every other request of binder's type | `EINVAL` |

No descriptor is remembered, so there is nothing to go stale: several opens, `dup`/`dup2`/`fcntl` copies and threads work without hooks, and a closed number reused for another file goes to the kernel. Every other path, descriptor and ioctl is passed through.

What the factory libraries ask of it, traced under qemu over 55 s of audio: one `open`, one `BINDER_VERSION`, one `SET_MAX_THREADS` and six `WRITE_READ`; no `close` or `dup` of that descriptor. `libbinder.so` imports plain `open`, so `open64` and `__open_2` are not covered.

Tests (`tests/test_nobinder.c`): all three paths through `open` and `openat`, several descriptors at once, duplicates, close and reuse, unsupported requests, pass-through of other files, and four threads.

```sh
make test sanitize                       # on the PC, also under ASAN and UBSAN
BIONIC_ROOT=/path/to/factory-runtime NOBINDER=/path/to/nobinder.so tests/run_nobinder_qemu.sh   # the built .so
```

Under qemu the helper's output with this `nobinder.so` equals, in the top 15 bits of every sample, the output the Echo Dot 2 itself produced from the same raw capture with the first one (three captures, 24.9, 45.3 and 38.2 s). It has not run on a Dot.

## Validation (offline, 2026-12-06)

- Host tests (`make test`, `make sanitize`): packetization, capture delay, reference interpolation, geometry, setup and frame-count faults, cleanup. All pass under ASAN and UBSAN.
- The bionic child, the shim and the static launcher build with `arm-linux-gnueabihf-gcc` 15.2 against the OTA's own `libc.so`/`libdl.so`.
- Under qemu-arm, with the factory files from the 8146 OTA and the unit's calibration:
  - **Without a playback reference** (`BISCUIT_ASP_NO_SPEAKER_REF=1`), the child's output equals a plain harness that calls `asp_process` directly. The top 15 bits of every sample match on real TECHO5 Dot raw dumps; the low bit carries Amazon's metadata, which includes a clock. The latency is the runtime's 64-sample start.
  - **Own playback.** On synthetic scenes of the Dot playing music while people say "Alexa" over it, the factory echo canceller works only with the Speaker passthrough. On a real TECHO5 Dot dump with a short chime from the Dot itself, the reference without passthrough left the echo where it was with no reference at all (echo share −10.0 dB). With passthrough the echo share was −14.5 dB, against −13.0 dB for TECHO5's own built-in canceller.

### Wake words (Pryon, en-US ALEXA, at real time on the output)

**Game audio from a TV** (a real multichannel recording on the Dot; "Alexa"s said in the same room, cut from the
Dot's own recordings and mixed in at five levels, sample exact; 46 a level), words Pryon accepted:

| Level | TECHO5 Built-in | Factory ASR, restarted every 60 s | Factory ASR, one stream |
| --- | --- | --- | --- |
| +3 dB | 34 | 32 | 37 |
| 0 dB | 24 | 27 | 31 |
| −3 dB | 17 | 19 | 25 |
| −6 dB | 11 | 17 | 21 |
| −9 dB | 7 | 13 | 15 |
| all 230 | 93 | 108 | **129** |

**The Dot's own loud music** (synthetic: generated music through the Dot's measured speaker-to-microphone path, a
modelled speaker distortion, synthetic voices at 1–4 m in a simulated room; 23 a scene), words Pryon accepted:

| Music on the loopback, speaker | TECHO5 Built-in (its echo canceller on) | Factory, Speaker reference + passthrough |
| --- | --- | --- |
| −22 dBFS, mild distortion | 12 | 11 |
| −16 dBFS, mild | 1 | 7 |
| −22 dBFS, harsh | 3 | 8 |
| −16 dBFS, harsh | 0 | 7 |
| all 92 | 16 | **33** |

No false accepts in any of these. A faster screen of the same scenes (more variants, the reference without
passthrough) agreed: the reference without passthrough did no better than no reference at all.

**Replay the factory ASP over the whole stream.** Restarting it for every 60 s chunk of a recording (as a simple
offline harness does) cost it many words on the Dot 2, because its adaptation starts over each time; on Cronos it made
no difference. The "one stream" column is how it runs on a device.

**Metadata.** Pryon's decisions do not depend on the low-bit metadata: with the low bit of the factory output cleared,
or randomised, Pryon kept every accept (96 on Cronos and Dot 2 audio) at the same moment; scores moved by about one bit
of quiet audio.

## Hardware testing (one Echo Dot 2, 2026-12-06)

Unit: Echo Dot 2nd gen (RS03QR) running **TECHO5 Dot v1.0.92** (TECHO5 v1.6.65, kernel 3.18.19), factory files from
its own Fire OS 8146 OTA. Release built from this branch, installed with the universal installer on the Echo.

| Check | Result |
| --- | --- |
| Install from the OTA on the Echo (`install --ota`) | 36 s, 85 verified factory files, seven `miccal` aliases |
| `update`, `rollback`, `update` again | Work; generations and backups kept, no incomplete operations |
| Activation (External selected in Home Assistant) | READY 4.9 s after launch (TECHO5 allows 10 s); TECHO5 reports External active |
| Output on the device vs the offline replay | Identical in the top 15 bits for every sample: 24.9 s in a quiet room, 45.3 s and 38.2 s with the Dot playing music (loopback −38 and −29 dBFS). Only the metadata bit differs |
| Load | Helper 56 % of one A53 core at ≤ 1.05 GHz in a quiet room (MediaTek hotplug: 3 of 4 cores online), 37 % at 1.3 GHz; 7.8 MB resident. TECHO5's frame stats with External: 49.7 frames/s, mean 1.1 ms, worst 13 ms |
| Latency under load | Three busy loops on all cores for 60 s: no exchange deadline missed, no fallback, no capture overrun |
| Helper killed (SIGKILL) | TECHO5 falls back within 20 ms, relaunches after 10 s (its #841 retry), READY again |
| Helper stalled 200 ms (SIGSTOP) | `PCM exchange: context deadline exceeded` at 70 ms, Built-in meanwhile, relaunch after 60 s |
| Daemon restart | Session ended with the daemon (no orphan helper); relaunched 0.6 s after start, READY 4.9 s later |
| Reboot | External launched 5 s after the daemon started; no fallback |
| Mute and unmute | Helper keeps running. While muted TECHO5 zeroes the block before the helper sees it (`zeroNative`); a raw dump during mute is all zeros |
| Echo reference | The Dot playing synthetic music at volume 0.4: the echo raised microphone 0 by 8 dB above the quiet room; the factory output did not rise (−0.8 dB). The same capture replayed with the loopback zeroed rose 2.5 dB. TECHO5's Built-in also stayed at its floor at this level, so this shows the reference working, not which canceller is better |
| Long run | 11.9 hours overnight, sampled every 5 minutes: one helper process throughout, no fallback, relaunch or overrun; 56–58 % of a core, RSS 7.8 MB flat; echod 48–50 MB, no growth; TECHO5's wake word at 50 frames/s throughout |

How the equivalence was measured: TECHO5 hands every listener (wake word, speech-to-text) the same published frame,
and its baby monitor streams exactly those frames (16-bit, 16 kHz) over a websocket. That stream was recorded while
`/run/techo5/rawdump` recorded the raw capture, with the helper relaunched inside the dump (Built-in, then External).
The helper's first block is zero in the top 15 bits (the runtime's start), which places it in the raw dump; the raw
dump is lined up with the stream by TECHO5's own frames before it (correlation 0.998, on a 320-frame boundary). The
same helper under qemu, from that block, with the unit's calibration and the deployed `asp.cfg`, gives the device's
output. So the offline wake word results above are what the Echo computes from the same microphone signal.

Notes from the hardware:

- Fire OS's bionic linker logs `unsupported flags DT_FLAGS_1=0x8000001` (NOW | PIE) when it loads the child. Harmless.
- The Dot's kernel has no `execveat` (Linux 3.19) and its ext4 has no `renameat2` flags: see Installation.

### Acoustic comparison on the device (2026-12-07)

A closed, furnished room (reverberation time 0.22 s, from a sweep), the Dot on a desk. The talker: another Echo
2.2 m away and about 1 m higher, playing twelve "Alexa" recordings (six Piper voices, two each, equalised), one every
12 s, at −57 dBFS at the Dot's microphones, about where a normal voice from that distance lands on this unit. The
Dot's own music: a thrash metal track. Every second was recorded as TECHO5's raw capture and its published stream.

Live, counted from TECHO5's `wake detected` log lines: wake word "Alexa" (microWakeWord with TECHO5's thresholds,
0.85 and 0.75 while playing, on its exact feature front end, `TECHO5_WAKE_FRONTEND=exact`), a silent assistant.

| Dot's own music | Built-in | External (this platform) |
| --- | --- | --- |
| none | 12/12 | 12/12 |
| volume 0.4 | 12/12 | – |
| full volume | 5/12 | 12/12 |

Offline on the same recordings (TECHO5's front end through its own code, this helper under qemu as one stream;
microWakeWord exact / approximate feature front end):

| Recording | Word over the rest (200–4000 Hz) | Built-in | External |
| --- | --- | --- | --- |
| quiet (three recordings) | +30 dB | 12/12 / 12/12 | 12/12 / 12/12 |
| Dot's music, volume 0.4 | +7 dB | 12 / 9 | 12 / 12 |
| volume 0.8 | −4 dB | 8 / 1 | 12 / 12 |
| full volume (three recordings) | −9 dB | 1–2 / 0 | 12 / 12 |

No false wakes in any recording, including 5 minutes of the Dot's own music at four volumes. Offline agrees with
live for External. For Built-in at full volume its scores sit at the threshold: microWakeWord on the device's own
published stream gives 4 of the live 5.

Two side results:

- TECHO5's own front end replayed offline matches the device during the Dot's music as well, once its canceller
  starts fresh and every second of playback is recorded: median residual −61 dB over 139 two-second windows (the
  few misses are its leveler changing gain inside a window).
- Placement changes the echo a lot: on a soft surface the same Dot coupled its own music into its microphones 11 dB
  more weakly (200–4000 Hz) than on a desk.

## Installation

The OTA identifies itself as `biscuit_puffin`, so that is the release's platform identity (the installer refuses
`biscuit`): `frankenasp-vVERSION-biscuit_puffin-arm32.tar.gz`, unpacked as `frankenasp-biscuit_puffin/`. Then as in
the [on-device installation guide](../../docs/ASP-INSTALL.md), with External ASP set to Built-in first:

```sh
cd /data/techo5-linux/asp-installer-v3
./asp-installer install --ota /data/techo5-linux/update-kindle-biscuit_puffin-NS65741_user_8146_0013222531716.bin --yes
```

Two things the Dot's Fire OS kernel (3.18.19) lacks:

- `renameat2` flags on ext4: `/data` answers EINVAL to `RENAME_NOREPLACE` and `RENAME_EXCHANGE` (tmpfs takes both).
  The installer now falls back (`internal/asp/rename.go`): a free-name check and a plain rename under its exclusive
  lock, and for an exchange three renames, which is not atomic; External ASP is off during installer operations
  anyway.
- `execveat`: the launcher execs the child through `/proc/self/fd` when `execveat` answers ENOSYS, as `fexecve(3)`
  does.

## Building

As Crown ([developer and release guide](../../docs/RELEASING.md)). Run from `platforms/biscuit/`, with output directories outside the source checkout:

```sh
OUT_DIR=/path/to/child-build BIONIC_ROOT=/path/to/factory-runtime ./build_bionic.sh   # asp1-child, nobinder.so
OUT_DIR=/path/to/launcher-build ./build_launcher.sh
```

`BIONIC_ROOT` is the extracted factory runtime with `system/` and `vendor/`. The packager must declare `nobinder.so` as a data asset installed to `lib/rootfs/factory/nobinder.so`, next to `factory-config-transform.json`:

```sh
./asp-release --platform biscuit_puffin --version VERSION --contract ./platforms/biscuit/release-contract.json \
  --installer ./asp-installer-armv7 --license ./LICENSE --launcher LAUNCHER --child CHILD --out-dir OUT \
  --data assets/factory-config-transform.json=lib/rootfs/factory/factory-config-transform.json:platforms/biscuit/factory-config-transform.json \
  --data assets/nobinder.so=lib/rootfs/factory/nobinder.so:NOBINDER
```

The launcher checks the factory files Biscuit's own `AFE.cfg` "ASR" pipeline loads (its filter bank, the FBFV2 beam
sets and `vad_lite.tflite`); Crown's list names files Biscuit's firmware does not have.

The Echo (2nd generation) `radar` has the same converters, seven microphones and two loopback channels (TECHO5's `device_dot.go`), so this helper may serve it with radar's own factory files and hashes. Untested.
