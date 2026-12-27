# Echo (2nd generation) — Radar

**Experimental FrankenASP V3 platform** for the **Echo (2nd generation, 2017)** (`radar`, MT8163) running TECHO5 Dot. It is the [Biscuit](../biscuit/README.md) platform (Echo Dot 2nd gen) with the Echo 2's own factory files, hashes and identity: same helper, launcher, `nobinder.so` and nine-channel capture. Read Biscuit's guide for how it works; this page has what differs and what was measured.

Tested on one physical Echo 2 under TECHO5 Dot v1.0.114.

## Supported firmware

| Fire OS | Amazon build | `libasp.so` SHA-256 |
| --- | --- | --- |
| **6.5.7.2** (NS6572/6436) | **0012718777476** | `bbf69e375a1303f0c71f0c6b6f7c44a2dfac6dd69ca3c4bf094a85964f9f56ab` |

The full OTA is `update-kindle-radar_puffin-NS6572_user_6436_0012718777476.bin` (MD5 `17af64ecc5b8f0303daf4e2a37c75b1a`). `asp-extractor` reads it as is.

## What differs from Biscuit

- **Identity:** the OTA and the release are `radar_puffin`.
- **Hashes:** `libasp.so`, and `asp.cfg` before and after `Pipelines.Speaker.Passthrough=true` (`factory-config-transform.json`). The passthrough matters here as well: without it the factory library ignores the playback reference.
- **Beam set:** the "ASR" pipeline in Radar's `AFE.cfg` loads `coefs_FBFV2_4micsSq_8beams_idnr_m15_lowLatency.cfg`, so the launcher checks for that file and `EdgeflowModelConfig.json` instead of Biscuit's three beam sets. It uses four of the seven microphones, channels 0, 1, 3 and 4 (Biscuit: 1, 2, 4, 5).

Everything else is Biscuit's code: seven microphones on channels 0–6, the playback loopback on 7–8, seven `miccal` nodes, the reference leading by two 8 ms quanta, and factory ASR samples passed on unchanged.

`nobinder.so` is the same source as Biscuit's current one (cec4d16), and here it has run on hardware: the Echo 2 has the same 3.18.19 kernel family, the factory library loads with it, and the helper reaches READY.

## Hardware testing (one Echo 2, 2026-12-24)

| Check | Result |
| --- | --- |
| Install with the universal installer, on the Echo | Works, from a cache made by `asp-extractor` on a PC; 3.7 s |
| Activation (External selected in Home Assistant) | TECHO5 reports External active |
| Output on the device vs qemu, same raw capture | Identical in the top 15 bits of every sample: 30 s with the Echo playing loud music |
| Load | 56 % of one core just after activation, 45 % on average over the long run; 7.8 MB resident |
| Long run | 19 h 22 min, checked every 5 min (233 checks): same helper process throughout, no fallback to Built-in, resident memory constant at 7.8 MB |
| `update` and `rollback` | Work, with External set to Built-in: update to a second build 7.6 s, rollback to the first 3.9 s, no incomplete operations; External active after each |

### Wake words live, against TECHO5's Built-in

One closed room. The talker, another Echo 2 about 3 m away, played 35 recorded "Alexa" requests (synthetic voices). The Echo's own music was one rock track on repeat. The wake engine was Amazon's Pryon ("Alexa", en-US), not microWakeWord. Every run is one pass over the 35 clips; live runs vary by a few clips.

| Music | Built-in | External |
| --- | --- | --- |
| none | 33/35 | 31/35 |
| this Echo, volume 0.2 | – | 31/35 |
| this Echo, volume 0.3 | 11/35 | 29/35, 25/35 |
| this Echo, volume 0.35 | – | 19/35 |
| this Echo, volume 0.45 | 2/35 | 11/35 |
| another Echo right beside it, volume 0.5 | 1/35 | 16/35 |

Built-in's rows without music, at 0.3 and with the other Echo are from the evening before External's, on the same Echo in the same place. No false wakes in any run.

Not covered: other rooms, other units, microWakeWord, or people speaking live.

### The playback reference at low volume

On raw recordings replayed offline, the reference helps while the Echo plays loudly and costs a few words when it plays quietly: over 70 clips at volume 0.4–0.5 it caught 19 words against 11 without, over 105 clips at 0.2–0.3 it caught 64 against 74 (these with 20 dB of gain added to the output; Pryon accepts a little more with it). A version of the helper that used the reference only while the loopback was loud looked better offline (94 of 175 against 83) but made no difference live (110 of 177 against 111), so it is not in this platform.

## Installation and building

As [Biscuit](../biscuit/README.md#installation), with `radar_puffin` and Radar's OTA: `frankenasp-vVERSION-radar_puffin-arm32.tar.gz`. The Echo 2's kernel lacks the same two things as the Dot's (`renameat2` flags on ext4 and `execveat`), which the installer and launcher already handle.

```sh
./asp-release --platform radar_puffin --version VERSION --contract ./platforms/radar/release-contract.json \
  --installer ./asp-installer-armv7 --license ./LICENSE --launcher LAUNCHER --child CHILD --out-dir OUT \
  --data assets/factory-config-transform.json=lib/rootfs/factory/factory-config-transform.json:platforms/radar/factory-config-transform.json \
  --data assets/nobinder.so=lib/rootfs/factory/nobinder.so:NOBINDER
```

Host tests: `make test sanitize`.
