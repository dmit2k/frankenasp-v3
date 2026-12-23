#!/usr/bin/env python3
import hashlib
import os
import pathlib
import re
import struct
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parents[1]
CHILD = ROOT / sys.argv[1]
P = struct.pack


def descriptor(rate=16000, frames=320, fmt=2, stride=27, shift=0,
               channel_count=9, ref=True, bad_order=False, buffer_count=1):
    channels = [(0, 1, i, i * 3) for i in range(7)]
    if ref:
        channels += [(0, 2, i, (i + 7) * 3) for i in range(2)]
    if bad_order:
        channels[0], channels[1] = channels[1], channels[0]
    channels = channels[:channel_count]
    length = frames * stride
    buffers = [(0, length, rate, frames, stride, fmt, 24, shift,
                len(channels), 0, 0)] * buffer_count
    head = P('<4sHBBII', b'ASP1', 1, len(buffers), len(channels),
             16 + 28 * len(buffers) + 8 * len(channels), length * buffer_count)
    return head + b''.join(P('<IIIIIBBBBHH', *b) for b in buffers) + (
        b''.join(P('<BBHI', *c) for c in channels))


def pack24(v):
    return (v & 0xffffff).to_bytes(3, 'little')


def sample24(frame, ch):
    edge = (0, 1, 255, 256, 0x7fffff, 0x800000, 0xffff00, 0xffffff)
    if frame % 37 < 8:
        return edge[(frame + ch) % 8]
    return (frame * 104729 + ch * 99991 + 0x123457) & 0xffffff


def top16(u):
    v = (u >> 8) & 0xffff
    return v - 0x10000 if v & 0x8000 else v


def sequence_block(exchange):
    return b''.join(pack24(sample24(exchange * 320 + f, ch))
                    for f in range(320) for ch in range(9))


def level_block(mic):
    frame = b''.join(pack24(mic << 8) for _ in range(7)) + pack24(0) * 2
    return frame * 320


def case(desc, blocks=(), fault=None, sequence=False, env_extra=None):
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(('ASP1_TEST_', 'BISCUIT_ASP_', 'TECHO5_ASP_'))}
    if sequence:
        env['ASP1_TEST_SEQUENCE'] = '1'
    if fault:
        env['ASP1_TEST_FAULT'] = fault
    env.update(env_extra or {})
    proc = subprocess.Popen([str(CHILD)], stdin=subprocess.PIPE,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)
    out, err = proc.communicate(desc + b''.join(blocks), timeout=30)
    text = err.decode('utf-8', 'replace')
    for marker in ('AddressSanitizer', 'LeakSanitizer', 'runtime error:'):
        if marker in text:
            raise AssertionError('sanitizer report:\n' + text)
    return proc.returncode, out, text


def must(yes, what):
    if not yes:
        raise AssertionError(what)


def samples(out, n):
    return list(struct.unpack('<' + str(320 * n) + 'h', out[1:]))


def expected_stream(n, lead):
    quanta = (320 * n) // 128
    stream = [0] * 64
    for q in range(quanta):
        for i in range(128):
            stream.append(0 if q < lead else top16(sample24((q - lead) * 128 + i, 0)))
    return stream[:320 * n]



SETTLED = 64 + 2 * 128
good = descriptor()
# TECHO5 v1.6.64 Encode output for the Echo Dot 2 capture geometry (-tags dot: 7 MIC + 2 REF, S24_3LE).
must(hashlib.sha256(good).hexdigest() ==
     'a00d8f5c493e18248b319551228d0680bd432e83e7cf671ba0f58ef208efc27f',
     '116-byte Biscuit ASP1 descriptor matches the TECHO5 encoder')

n = 400
rc, out, err = case(good, [sequence_block(i) for i in range(n)], sequence=True)
must(rc == 0 and len(out) == 1 + 640 * n and out[0] == 0xa5, 'READY and output length')
must(samples(out, n) == expected_stream(n, 2), 'packetization, 64-sample pad and 2-quantum capture delay')
quanta = (320 * n) // 128
must(f'speaker={quanta} asr={quanta} destroy=2 deinit=1' in err, 'one Speaker and one ASR call per quantum')
must('device=1 sync=1' in err and 'violation=0' in err, 'reference interpolation, timestamps and setup calls')
must(b'mock' not in out and 'mock vendor stdout chatter' in err, 'stdout isolated from the wire')

for d in (0, 5):
    rc, out, err = case(good, [sequence_block(i) for i in range(20)], sequence=True,
                        env_extra={'BISCUIT_ASP_LEAD': str(d)})
    must(rc == 0 and samples(out, 20) == expected_stream(20, d) and 'violation=0' in err,
         f'capture delay {d}')

rc, out, err = case(good, [sequence_block(i) for i in range(20)], sequence=True,
                    env_extra={'BISCUIT_ASP_NO_SPEAKER_REF': '1'})
must(rc == 0 and samples(out, 20) == expected_stream(20, 0), 'no reference: no delay')
must('create=1 device=0 sync=0 speaker=0' in err and 'violation=0' in err, 'no reference: ASR only')

rc, out, err = case(good, [level_block(1000)] * 4)
must(rc == 0 and all(v == 1000 for v in samples(out, 4)[SETTLED:]), 'factory output unmodified')

for spec in (dict(rate=48000), dict(frames=128), dict(fmt=3), dict(shift=1),
             dict(stride=30), dict(ref=False), dict(bad_order=True), dict(buffer_count=2)):
    rc, out, _ = case(descriptor(**spec))
    must(rc != 0 and not out, f'unsupported geometry fails before READY: {spec}')
for d in (good[:-1], good[:8] + P('<I', 117) + good[12:], b'CFG2' + good[4:], good[:20]):
    rc, out, _ = case(d)
    must(rc != 0 and not out, 'malformed descriptor fails before READY')

before = {
    'load': 'load=1 init=0',
    'init': 'create=0 device=0 sync=0',
    'create-speaker': 'create=1 device=0 sync=0',
    'device': 'device=1 sync=0',
    'create-asr': 'create=2 device=1 sync=0',
    'ref': 'sync=1 speaker=0 asr=0',
}
for f, counts in before.items():
    rc, out, err = case(good, [sequence_block(0)], fault=f, sequence=True)
    must(rc != 0 and not out, f'{f} fails before READY')
    must(counts in err, f'{f} stops setup at the right call: {err.strip().splitlines()[-1]}')
    must('violation=0' in err, f'{f} follows cleanup order')
    if f not in ('load', 'init'):
        must('deinit=1' in err, f'{f} deinitializes the factory')
must('set_device failed' in case(good, fault='device')[2], 'set_device diagnostic')
must('ref sync status failed' in case(good, fault='ref')[2], 'ref sync diagnostic')

after = {
    'speaker-process': 'speaker process failed',
    'speaker-count': 'speaker frames consumed=384 produced=383 expected=384',
    'speaker-consumed': 'speaker frames consumed=383 produced=384 expected=384',
    'asr-process': 'asr process failed',
    'asr-count': 'asr frames consumed=128 produced=127 expected=128',
    'asr-consumed': 'asr frames consumed=127 produced=128 expected=128',
}
for f, text in after.items():
    rc, out, err = case(good, [sequence_block(i) for i in range(4)], fault=f, sequence=True)
    must(rc != 0 and out == b'\xa5', f'{f} ends the session after READY')
    must(text in err, f'{f} diagnostic')
    must('destroy=2 deinit=1' in err, f'{f} releases both pipelines')

rc, out, err = case(good, [sequence_block(i) for i in range(3)],
                    fault='asr-process-late', sequence=True)
must(rc != 0 and len(out) == 1 + 640 and out[0] == 0xa5,
     'failure on third quantum of second exchange emits no partial result')
must(samples(out, 1) == expected_stream(1, 2) and 'speaker=5 asr=5' in err and 'violation=0' in err,
     'first exchange and ordering remain correct before the late failure')

rc, out, err = case(good, [sequence_block(0)], fault='destroy', sequence=True)
must(rc != 0 and out[:1] == b'\xa5' and 'destroy=2 deinit=1' in err, 'destroy failure is reported')

rc, out, _ = case(good, [sequence_block(0)[:111]])
must(rc != 0 and out == b'\xa5', 'truncated PCM is terminal after READY')

rc, out, err = case(good)
must(rc == 0 and out == b'\xa5' and 'destroy=2 deinit=1 unload=1' in err, 'clean EOF right after READY')

# TECHO5's state header: READY 0xa6 is the opt-in, then four bytes come before each exchange's PCM.
OFFER = {'TECHO5_ASP_STATE': '1'}
SPEAKER, TURN, LISTENING, REPLYING = 1, 2, 4, 8


def commands(err):
    return [tuple(map(int, m)) for m in re.findall(r'mock: command (-?\d+)=(-?\d+) at asr=(\d+)', err)]


def with_state(flags, reserved=0):
    return [P('<HH', f, reserved) + sequence_block(i) for i, f in enumerate(flags)]


n = 20
blocks = [sequence_block(i) for i in range(n)]
plain = case(good, blocks, sequence=True)
must(plain[0] == 0 and plain[1][0] == 0xa5 and not commands(plain[2]) and 'device state enabled' not in plain[2], 'no offer: READY 0xa5 and no commands')
for value in ('0', '', '11'):
    rc, out, err = case(good, blocks, sequence=True, env_extra={'TECHO5_ASP_STATE': value})
    must((rc, out) == plain[:2] and not commands(err), f'TECHO5_ASP_STATE={value!r} is no offer')
rc, out, err = case(good, blocks, fault='no-command', sequence=True, env_extra=OFFER)
must((rc, out) == plain[:2], 'a library without asp_command keeps READY 0xa5')

flags = [0, TURN | LISTENING, TURN | LISTENING, TURN, TURN | REPLYING | SPEAKER, SPEAKER] + [0] * (n - 6)
rc, out, err = case(good, with_state(flags), sequence=True, env_extra=OFFER)
must(rc == 0 and out[0] == 0xa6 and out[1:] == plain[1][1:] and 'device state enabled' in err, 'state changes no sample and negotiation is logged')
must('violation=0' in err, 'command arguments and factory call order')
want = [(146, 1, 2), (146, 0, 7)]
must(commands(err) == want, f'one command per change, before its exchange: {commands(err)}')

rc, out, err = case(good, with_state([LISTENING, TURN | REPLYING, 0]), sequence=True, env_extra=OFFER)
want = [(146, 1, 0), (146, 0, 2)]
must(rc == 0 and commands(err) == want, 'listening ends before the reply starts')

rc, out, err = case(good, with_state([0xfff0 | TURN] * n, reserved=0xffff), sequence=True, env_extra=OFFER)
must(rc == 0 and out[1:] == plain[1][1:] and not commands(err), 'unknown flags and reserved bytes are ignored')

rc, out, err = case(good, with_state([LISTENING] * n), fault='command', sequence=True, env_extra=OFFER)
must(rc != 0 and out == b'\xa6' + plain[1][1:1+2*640], 'three failed commands end the session before the third PCM response')
must(len(commands(err)) == 3 and err.count('ending uncertain DSP session') == 1, 'three failures cause TECHO5 fallback')
# A successful start followed by three failed stops must never leave the helper
# running with listening potentially enabled.
rc, out, err = case(good, with_state([LISTENING, LISTENING] + [0] * (n - 2)),
                    fault='command-stop', sequence=True, env_extra=OFFER)
must(rc != 0 and len(out) == 1 + 4*640, 'persistent failure to stop ends the session')
must([c[:2] for c in commands(err)] == [(146, 1), (146, 0), (146, 0), (146, 0)],
     'stop failure retries only three times')
must('destroy=2 deinit=1 unload=1' in err, 'failed state command releases factory state')
# If a failed start has unknown side effects and the requested state reverses,
# the next exchange must explicitly assert zero rather than assume it is off.
rc, out, err = case(good, with_state([LISTENING, 0, 0]),
                    fault='command-once', sequence=True, env_extra=OFFER)
must(rc == 0 and commands(err) == [(146, 1, 0), (146, 0, 2)], 'reversal after failed start reasserts inactive state')
rc, out, err = case(good, with_state([LISTENING, LISTENING, LISTENING, 0]), fault='command-once', sequence=True,
                    env_extra=OFFER)
must(rc == 0 and commands(err) == [(146, 1, 0), (146, 1, 2), (146, 0, 7)], 'a failed change is sent again')

rc, out, err = case(good, env_extra=OFFER)
must(rc == 0 and out == b'\xa6' and 'destroy=2 deinit=1 unload=1' in err, 'clean EOF before a header')
for tail, text in ((P('<H', LISTENING), 'truncated state header'), (P('<HH', LISTENING, 0), 'truncated input PCM'),
                   (P('<HH', LISTENING, 0) + sequence_block(0)[:111], 'truncated input PCM')):
    rc, out, err = case(good, [tail], env_extra=OFFER)
    must(rc != 0 and out == b'\xa6' and text in err and not commands(err), f'{text} is terminal: {len(tail)} bytes')

print('BISCUIT RUNTIME PASS: packetization, capture delay, reference interpolation, geometry, setup and frame-count faults, cleanup, device state')
