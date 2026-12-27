# Echo Show 5 (1st generation) — Checkers

**Experimental FrankenASP V3 platform** for the **Echo Show 5 (1st generation, 2019)** (`checkers`, H23K37, MT8163), requested in #2. It is Crown's helper and launcher with two microphones instead of four.

It runs on one physical Echo Show 5. **Wake words over playback have not been measured on a device yet**; see [Testing](#testing).

## Supported firmware

| Fire OS | Amazon build (CLI identifier) | `libasp.so` SHA-256 |
| --- | --- | --- |
| **6574.1** (NS65741/8149) | **13222532484** | `faf917e02c59cab3b9756c92a23d493b5f1f7f2bc6b0b6cc31cecd9c93694b47` |

`asp-extractor extract --ota` reads the full OTA `update-kindle-checkers-NS65741_user_8149_0013222532484.bin` (MD5 `2a4c5a8f3af7da963955229bd1431411`) as it is: 53 files.

Install it as [ASP-INSTALL.md](../../docs/ASP-INSTALL.md) describes. TECHO5 must have the software playback reference for this model (v1.6.53 or later).

## What differs from Crown

- **Capture:** one S24_3LE stream at 16 kHz with 4 channels, microphones on 0 and 1 and the playback reference on 2 and 3. The ASP1 descriptor is 76 bytes (320 frames, stride 12), checked against TECHO5's encoder.
- **Factory files:** the hashes of `libasp.so` and of the deployed `asp.cfg`, and the 7-beam coefficient file the launcher looks for. `libasp.so` exports and imports the same symbols as Crown's.
- **Calibration:** the values are in `miccal.1` and `miccal.2`, and the factory library reads those two. The launcher passes all four nodes, as on Crown.

Everything else is Crown's: the Speaker pipeline as the echo reference with `Passthrough` set in the deployed `asp.cfg`, the two-quantum capture delay, and unmodified factory output. In QEMU a delay of 1, 2 or 4 quanta cancels the same, and 0 does no better than no reference at all.

## Testing

**Host and QEMU**

- `make test` and `make sanitize` (ASAN, UBSAN) pass.
- Simulated playback in QEMU, with the factory files from the OTA and a unit's calibration: music through a synthetic room response, 24 recorded "Alexa" requests, Amazon's wake engine. "Built-in" is TECHO5's own processing on the same audio.

| Music at the microphones | Music left, factory ASR | Without the reference | Heard, factory ASR | Heard, Built-in |
| --- | --- | --- | --- | --- |
| none | | | 24 | 24 |
| −45 dBFS | −71 dBFS | −48 dBFS | 23 | 24 |
| −35 dBFS | −59 dBFS | −38 dBFS | 24 | 24 |
| −28 dBFS | −53 dBFS | −32 dBFS | 24 | 24 |
| −22 dBFS | −47 dBFS | | 24 | 18 |

A simulated echo is linear, so a real speaker is harder than this for both.

**One Echo Show 5** (TECHO5 v1.6.88, kernel 4.9.337)

| Check | Result |
| --- | --- |
| Install with the universal installer | 2.5 s, four `miccal` aliases |
| Output for a 30 s test file, run on the device | Identical to QEMU's in the top 15 bits of every sample |
| Activation | READY, External active, no fallback in 4 minutes |
| Load | Helper about 30 % of one core, 9.8 MB resident; TECHO5's wake loop at 50 frames/s |
| Helper killed | Built-in within 5 s, relaunched after 10 s |
| `update` and `rollback` | Work, tested with External off |

**Not tested:** wake words and speech recognition on a device, with or without playback; a long run; other Fire OS versions.
