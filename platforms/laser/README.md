# Echo (4th generation) — Laser

**Experimental FrankenASP platform** for the **Echo (4th generation)** (`laser`, MT8512). It gets to the same result as the other platforms, Amazon's own processing in front of TECHO5, in a different way.

On this Echo, the front end doesn't run in `libasp.so` on the CPU. It runs on an audio DSP, which reads the six microphones and the speaker's signal by itself. So there is no factory library to load and no Bionic child. `external-capture` is one static program that starts the DSP's front end and hands TECHO5 the finished speech, together with the microphones and references.

**It needs TECHO5 1.0.118 or later**, the first release with [capture providers](https://github.com/HuskerMinion/techo5/blob/main/docs/external-asp.md#capture-providers). External ASP V3 alone can't do this: it hands a helper the microphones' sound, and here TECHO5 can't read them while the DSP does.

## Files from the owner's firmware

From Fire OS **6.5.7.5** (NS6575/8349), the build TECHO5's installer takes the DSP firmware from:

| File | In the system image | SHA-256 |
| --- | --- | --- |
| `acs_audio_client.ko` | `/system/vendor/lib/modules/` | `63d8fb7ceaf7a9a2977e60816450f422cede6773c2763450319fe45695cc4829` |
| `voice_dsp_card.ko` | `/system/vendor/lib/modules/` | `cbb01d9c8937052781b042151453ba4828fee14ac24e26996b7b8f139730f7b1` |
| `mixer_paths.xml` | `/system/vendor/etc/` | `288c85ad87bf894d9932b5477c1782ff2df2721ddc6ec537ebb55b4e1e2b7dc1` |

Build 8888 (Fire OS 6575.1) has the same three files. The release contract pins their hashes, so the installer refuses any other version. The older builds checked (6.5.4.0 to 6.5.5.8) have another DSP firmware and don't have these modules.

## Install

As on the other platforms: [from a Linux PC](../../docs/ASP-EXTRACTOR.md#minimal-workflow-prepare-and-deliver-a-local-ota) or [on the Echo itself](../../docs/ASP-INSTALL.md#first-installation-from-an-ota-without-asp-extractor), with either full OTA:

| Build | OTA |
| --- | --- |
| 8349 | `update-kindle-laser_mt8512-NS6575_user_8349_0013323246980.bin` |
| 8888 | `update-kindle-laser_mt8512-NS65751_user_8888_0013759592580.bin` |

What is different here:

- **After the install, set Microphone ASP selected to External, then restart the Echo.** The DSP gets the microphones only at a start. Before the restart External fails after a few seconds and TECHO5 goes back to its own processing; after it, **Microphone ASP active** says External.
- Before `update`, `rollback` or `uninstall`, select Built-in and wait a few seconds. The installer refuses while TECHO5 still uses the provider, because TECHO5 runs it once more to get the microphones back.
- If `external-asp/` was put there by hand, the installer doesn't touch it. Select Built-in, move the directory away and use `install`.

This is what it installs:

```text
/data/techo5-linux/external-asp/
├── bin/external-capture
├── etc/              # the installer's receipt and profile
└── laser/            # the three files
```

## Build, test and package

Go is all it needs. From the repository root, with `asp-release` and `asp-installer-armv7` built as in [RELEASING.md](../../docs/RELEASING.md):

```sh
go test ./platforms/laser/...
OUT_DIR=/path/outside/the/checkout ./platforms/laser/build.sh

./asp-release --platform laser --version VERSION \
  --contract platforms/laser/release-contract.json \
  --installer ./asp-installer-armv7 --license LICENSE \
  --capture /path/outside/the/checkout/external-capture --out-dir ./RELEASE-OUTPUT
```

## How it works

1. It checks the three files against the sums above and refuses any other version. Then it loads the two modules, which add a second sound card for the DSP.
2. It sets the capture side of the mixer as `mixer_paths.xml` has it, and takes TECHO5's microphone routes off. The speaker's controls are left to TECHO5.
3. It sends the DSP the microphones' factory gains (`/proc/idme/miccal.0` to `.5`) and starts two streams: the finished speech, and a debug stream with the microphones, the references and the same speech.
4. It hands on the debug stream in blocks of 20 ms. The speech gets 20 dB of gain, because it is very quiet and nothing after it levels it.

When TECHO5 closes its standard input, or on SIGTERM, it stops the streams and takes the routes off again. `external-capture release` does the same after a crash. If the DSP doesn't answer, it reports a failure, and TECHO5 then stays without microphones until a restart: the DSP may still be reading them.

## Results

One Echo 4th gen, 35 "Alexa" requests per run (synthesized voices, played by a speaker in the room), Amazon's wake engine for both, the Echo playing its own music. Two numbers are two runs. No false wakes. No better up to 20 %, well ahead from 30 %.

| Volume | TECHO5's Built-in | DSP |
| --- | --- | --- |
| no music | 29 | 27 |
| 10 % | 32 | 28 |
| 20 % | 30 | 29 |
| 30 % | 13, 14 | 33, 31 |
| 40 % | 3, 3 | 26, 23 |
| 50 % | 1, 1 | 14, 14 |

Built-in had TECHO5's default microphone settings: All microphones, echo cancellation on (Built-in), leveling on, noise reduction off, gain 20 dB.

A later build, on a second unit with 12 requests per run: 12 without music, 12 at 30 % and 6 at 40 %.

## Limits

- The DSP gets the microphones once per boot, and only if TECHO5 hasn't read them before. After Built-in, External needs a restart.
- The DSP now and then loses the answer to a command and then stays silent on that control channel. The program opens a new one and starts over, up to three times.
- The DSP's commands were worked out from how Amazon's libraries use its sound card. Two settings those libraries also send at the start (20 and 31) aren't understood and are left out.
- This version has run on one unit, and an earlier build on four, all with the DSP firmware from 6.5.7.5. The wake words were counted on two of them, in one room.
- Requests over loud music are still often misheard, even when the wake word is not.
