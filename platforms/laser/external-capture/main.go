//go:build linux

// external-capture is a TECHO5 capture provider for the Echo 4th gen (laser). It runs the front end on Amazon's
// audio DSP and hands TECHO5 its finished speech with the six microphones and the references. ../README.md says
// which of Amazon's files it needs. `release` gives the hardware back and does nothing else.
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	assets = "/proc/self/fd/4/laser"
	lock   = "/run/external-capture.lock"

	streamASR, streamDBG = 0, 3
	dbgChannels          = 14
	period               = 128
	block                = 320
	stride               = dbgChannels * 4
	blockBytes           = block * (8*4 + 2)
	ready                = 0xA7 // TECHO5's docs/external-asp.md, "Capture providers"
	gainDB               = 20   // the front end's speech is very quiet, and nothing after it levels it
)

var (
	errStopped = errors.New("stopped")
	errSilent  = errors.New("no answer")

	// sums are the versions of Amazon's files this was written for.
	sums = map[string]string{
		"acs_audio_client.ko": "63d8fb7ceaf7a9a2977e60816450f422cede6773c2763450319fe45695cc4829",
		"voice_dsp_card.ko":   "cbb01d9c8937052781b042151453ba4828fee14ac24e26996b7b8f139730f7b1",
		"mixer_paths.xml":     "288c85ad87bf894d9932b5477c1782ff2df2721ddc6ec537ebb55b4e1e2b7dc1",
	}

	active = "/run/external-capture.active" // the routes are Amazon's; whoever finds it puts them back

	stall = 5 * time.Second // the longest wait for a period: a DSP without the microphones never sends one
)

func say(a ...any) { fmt.Fprintln(os.Stderr, append([]any{"external-capture:"}, a...)...) }

func main() {
	signal.Ignore(syscall.SIGPIPE)
	lf, err := os.OpenFile(lock, os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		err = waitLock(lf, 9*time.Second)
	}
	if err != nil {
		say("another one is running:", err)
		os.Exit(1)
	}
	defer runtime.KeepAlive(lf) // collected, it would let go of the lock
	if len(os.Args) > 1 && os.Args[1] == "release" {
		if err := release(); err != nil {
			say("release:", err)
			os.Exit(1)
		}
		return
	}
	stop := make(chan struct{})
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM, syscall.SIGINT)
	ended := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); close(ended) }()
	go func() {
		select {
		case <-ended:
		case <-term:
		}
		close(stop)
	}()
	if err = run(stop); errors.Is(err, errStopped) {
		err = nil
	}
	if err != nil {
		say(err)
	}
	if e := release(); e != nil {
		say("release:", e)
		os.Exit(2)
	}
	if err != nil {
		os.Exit(1)
	}
}

func waitLock(f *os.File, d time.Duration) error {
	for end := time.Now().Add(d); ; time.Sleep(50 * time.Millisecond) {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil || time.Now().After(end) {
			return err
		}
	}
}

// release stops the DSP's streams and takes Amazon's microphone routes off, which leaves UL9 free. It fails if the
// DSP does not answer: it may still be reading the microphones then, and TECHO5 must not.
func release() error {
	if _, err := os.Stat(active); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	d, bad := command(nil, openDSP, (*dsp).stopStreams)
	if bad == nil {
		d.close()
	}
	m, err := openMixer(0)
	if err != nil {
		return err
	}
	defer m.Close()
	for i := range 6 {
		bad = errors.Join(bad, set(m, fmt.Sprintf("O%d I%d Switch", 26+i, 32+i), 0))
	}
	for _, n := range []string{"O34 I24 Switch", "O35 I25 Switch", "O36 I38 Switch", "O37 I39 Switch"} {
		bad = errors.Join(bad, set(m, n, 0))
	}
	if bad == nil {
		bad = os.Remove(active)
	}
	return bad
}

func set(m *mixer, name string, v uint32) error {
	c, err := m.lookup(name)
	if err == nil {
		err = m.set(c, v)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// asset reads one of Amazon's files, following no link, and returns it only if it is the version in sums.
func asset(dir, name string) ([]byte, error) {
	d, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	defer unix.Close(d)
	fd, err := unix.Openat(d, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != sums[name] {
		return nil, fmt.Errorf("%s is not from Fire OS 6.5.7.5", name)
	}
	return b, nil
}

func run(stop <-chan struct{}) error {
	for _, k := range []string{"acs_audio_client", "voice_dsp_card"} {
		if _, err := os.Stat("/sys/module/" + k); err == nil {
			continue
		}
		b, err := asset(assets, k+".ko")
		if err != nil {
			return err
		}
		if err := unix.InitModule(b, ""); err != nil { // the bytes that were checked
			return fmt.Errorf("%s: %w", k, err)
		}
	}
	if err := until(stop, 5*time.Second, func() bool { _, err := os.Stat("/dev/snd/pcmC1D3c"); return err == nil }); err != nil {
		return fmt.Errorf("the DSP's sound card: %w", err)
	}
	// The microphones' bus takes its clock from the speaker's, which echod keeps running.
	if err := until(stop, 12*time.Second, func() bool {
		b, _ := os.ReadFile("/proc/asound/card0/pcm0p/sub0/status")
		return strings.Contains(string(b), "RUNNING")
	}); err != nil {
		return fmt.Errorf("the speaker's stream: %w", err)
	}
	if err := os.WriteFile(active, nil, 0o600); err != nil {
		return err
	}
	if err := routes(); err != nil {
		return err
	}
	hold, err := openCapture(0, 12, pcmConfig{rate: 96000, channels: 12, format: formatS32LE, bits: 32, period: 768, periods: 4})
	if err != nil {
		return fmt.Errorf("HOSTLESS_VA: %w", err)
	}
	defer hold.Close()
	cal, err := calibration("/proc/idme")
	if err != nil {
		return err
	}
	d, err := command(stop, openDSP, func(d *dsp) error { return d.startStreams(cal) })
	if err != nil {
		return err
	}
	defer d.close()
	speech, err := openCapture(1, streamASR, pcmConfig{rate: asp16k, channels: 1, format: formatS16LE, bits: 16, period: period, periods: 16})
	if err != nil {
		return fmt.Errorf("ASR stream: %w", err)
	}
	read := make(chan struct{})
	defer func() { speech.Drop(); <-read; _ = speech.Close() }()
	go func() { // the same speech as the debug stream's channel 12; its pipeline wants a reader
		defer close(read)
		for b := make([]byte, 2*period); ; {
			if _, err := speech.Read(b); errors.Is(err, os.ErrClosed) {
				return
			} else if err != nil {
				time.Sleep(20 * time.Millisecond)
			}
		}
	}()
	dbg, err := openCapture(1, streamDBG, pcmConfig{rate: asp16k, channels: dbgChannels, format: formatS32LE, bits: 32, period: period, periods: 16})
	if err != nil {
		return fmt.Errorf("debug stream: %w", err)
	}
	defer dbg.Close()
	return stream(dbg, os.Stdout, stop)
}

const asp16k = 16000

func until(stop <-chan struct{}, d time.Duration, ok func() bool) error {
	for end := time.Now().Add(d); !ok(); {
		if time.Now().After(end) {
			return errors.New("not there in time")
		}
		select {
		case <-stop:
			return errStopped
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

var (
	comment = regexp.MustCompile(`(?s)<!--.*?-->`)
	path    = regexp.MustCompile(`(?s)<path.*?</path>`)
	ctl     = regexp.MustCompile(`<ctl name="([^"]+)" value="([^"]+)"`)

	// ours are the capture side's controls: the routes into the microphones' and the DSP's memory (O26 to O37) and into
	// the converters of the sample rate (O42 to O49), those converters, and the microphones' ADCs.
	ours = regexp.MustCompile(`^(O(2[6-9]|3[0-7]|4[2-9]) I\d+ Switch|GASRC\d (In|Out)put Mux|VA_IN(_IO)? Mux|HAL BE Input .+|ADC Reset [AB]|Ch\d .+ [AB]|DRE .+ [AB])$`)
)

// controls are the top-level controls of the capture side in Amazon's mixer_paths.xml, as name and value. The others are
// the speaker's, which are TECHO5's.
func controls(xml string) (out [][2]string) {
	for _, q := range ctl.FindAllStringSubmatch(path.ReplaceAllString(comment.ReplaceAllString(xml, ""), ""), -1) {
		if ours.MatchString(q[1]) {
			out = append(out, [2]string{q[1], q[2]})
		}
	}
	return out
}

// routes sets Amazon's microphone routes and takes TECHO5's off UL9.
func routes() error {
	b, err := asset(assets, "mixer_paths.xml")
	if err != nil {
		return err
	}
	m, err := openMixer(0)
	if err != nil {
		return err
	}
	defer m.Close()
	for _, q := range controls(string(b)) {
		c, err := m.lookup(q[0])
		if errors.Is(err, syscall.ENOENT) {
			continue // a control of another revision of the board
		} else if err != nil {
			return fmt.Errorf("%s: %w", q[0], err)
		}
		if c.typ == typeEnumerated {
			err = m.setItem(c, q[1])
		} else {
			var n int64
			if n, err = strconv.ParseInt(q[1], 0, 64); err == nil {
				err = m.set(c, uint32(n))
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", q[0], err)
		}
	}
	for i := range 6 {
		if err := set(m, fmt.Sprintf("O%d I%d Switch", 26+i, 42+i), 0); err != nil {
			return err
		}
	}
	return nil
}

// calibration is setting 15: the microphones' factory gains, as floats.
func calibration(dir string) ([]byte, error) {
	p := words(15)
	for i := range 6 {
		b, err := os.ReadFile(fmt.Sprintf("%s/miccal.%d", dir, i))
		if err != nil {
			return nil, err
		}
		n, err := strconv.Atoi(strings.Trim(string(b), "\x00 \r\n"))
		if err != nil || n < 1<<12 || n > 1<<16 {
			return nil, fmt.Errorf("microphone %d's calibration is %q", i, b)
		}
		p = binary.LittleEndian.AppendUint32(p, math.Float32bits(float32(n)/16384))
	}
	return p, nil
}

func words(v ...uint32) (b []byte) {
	for _, w := range v {
		b = binary.LittleEndian.AppendUint32(b, w)
	}
	return b
}

// source is a capture stream, or a stand-in in the tests.
type source interface {
	Read([]byte) (int, error)
	Drop()
}

// stream writes READY with the first block, then blocks until it is stopped.
func stream(dbg source, w io.Writer, stop <-chan struct{}) error {
	in := make([]byte, 0, (block+period)*stride)
	buf := make([]byte, period*stride)
	out := make([]byte, blockBytes)
	started, last, over := false, time.Now(), 0
	// A read waits in the kernel, 10 s at the most. Dropping the stream ends it.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-stop:
			dbg.Drop()
		case <-done:
		}
	}()
	late := time.AfterFunc(time.Hour, dbg.Drop)
	defer late.Stop()
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		late.Reset(stall)
		n, err := dbg.Read(buf)
		late.Stop()
		if err != nil || n == 0 {
			select {
			case <-stop:
				return nil
			default:
			}
			if !started && time.Since(last) > stall || started && time.Since(last) > 200*time.Millisecond {
				return fmt.Errorf("no sound from the DSP (once TECHO5 has read the microphones it takes a restart of the device): %v", err)
			}
			if started {
				over++
				say("gap", over, err)
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		in = append(in, buf[:n]...)
		for len(in) >= block*stride {
			pack(out, in)
			in = append(in[:0], in[block*stride:]...)
			if !started {
				started = true
				say("the DSP's front end is running")
				if _, err := w.Write([]byte{ready}); err != nil {
					return nil
				}
			}
			if _, err := w.Write(out); err != nil {
				return nil // echod is gone
			}
		}
		last = time.Now() // only now: a write waits as long as TECHO5 does
	}
}

var gain = math.Pow(10, gainDB/20.0) / 65536

// pack makes the block TECHO5 gets, microphones and references as S32 and the speech as S16 after them, from the
// first block of the debug stream in in.
func pack(out, in []byte) {
	for f := range block {
		s := in[f*stride:]
		at := func(c int) int64 { return int64(int32(binary.LittleEndian.Uint32(s[4*c:]))) }
		o := out[f*32:]
		copy(o[:24], s[:24])
		// As TECHO5 captures them: the left tweeter with the woofer, then the right tweeter.
		binary.LittleEndian.PutUint32(o[24:], uint32(int32(min(max(at(6)+at(8), math.MinInt32), math.MaxInt32))))
		binary.LittleEndian.PutUint32(o[28:], uint32(int32(at(7))))
		v := math.Round(float64(at(12)) * gain)
		binary.LittleEndian.PutUint16(out[block*32+2*f:], uint16(int16(min(max(v, math.MinInt16), math.MaxInt16))))
	}
}

// dsp is the DSP's command channel, a TLV control of its card. The driver hands the answers to the
// thread that registered, so that one stays put and reads, and commands are written from another.
type dsp struct {
	f    *os.File
	id   uint32
	want chan uint32
	got  chan error
	stop <-chan struct{} // ends the waiting for answers, if there is one
}

func openDSP() (*dsp, error) {
	f, err := os.OpenFile("/dev/snd/controlC1", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	d := &dsp{f: f, id: 1000, want: make(chan uint32), got: make(chan error, 1)}
	up := make(chan error)
	go func() {
		runtime.LockOSThread()
		err := d.post(0, 0xfefe, nil)
		up <- err
		if err != nil {
			return
		}
		for id := range d.want {
			d.got <- d.answer(id)
		}
	}()
	if err := <-up; err != nil {
		_ = f.Close()
		return nil, err
	}
	return d, nil
}

func (d *dsp) close() { close(d.want); _ = d.f.Close() }

// command opens the channel, runs f and leaves the channel open. The DSP now and then loses an answer and then stays
// silent on that channel, though it still obeys. A new channel answers again, so f starts over on one. Two silent
// channels still fit into the 5 seconds TECHO5 gives a provider to stop, and stop ends f early to leave them to release.
func command(stop <-chan struct{}, open func() (*dsp, error), f func(*dsp) error) (*dsp, error) {
	for try := 1; ; try++ {
		d, err := open()
		if err != nil {
			return nil, err
		}
		d.stop = stop
		if err = f(d); err == nil {
			return d, nil
		}
		d.close()
		if !errors.Is(err, errSilent) || try == 3 {
			return nil, err
		}
		say("trying again:", err)
	}
}

func (d *dsp) send(cmd uint16, p []byte) error {
	select {
	case <-d.stop:
		return errStopped
	default:
	}
	d.id++
	d.want <- d.id
	time.Sleep(20 * time.Millisecond)
	if err := d.post(d.id, cmd, p); err != nil {
		<-d.got
		return err
	}
	return <-d.got
}

// errStatus is the DSP's refusal of a command.
type errStatus int16

func (e errStatus) Error() string { return fmt.Sprintf("status %d", int16(e)) }

// startStreams stops both streams, sets them up anew and starts them.
func (d *dsp) startStreams(cal []byte) error {
	if err := d.stopStreams(); err != nil {
		return err
	}
	for _, c := range []struct {
		cmd uint16
		p   []byte
	}{
		{4, words(streamASR, 0, 1, asp16k, period, 0)}, {4, words(streamDBG, 1, dbgChannels, asp16k, period, 0)}, {2, cal},
		{6, words(streamASR, 0, 0, 0, 0, 0)}, {6, words(streamDBG, 0, 0, 0, 0, 0)},
	} {
		if err := d.send(c.cmd, c.p); err != nil {
			return fmt.Errorf("DSP command %d: %w", c.cmd, err)
		}
	}
	return nil
}

// stopStreams stops both streams. A stream that is not running is refused, which is as good.
func (d *dsp) stopStreams() error {
	for _, s := range []uint32{streamASR, streamDBG} {
		for _, cmd := range []uint16{7, 5} {
			var refused errStatus
			if err := d.send(cmd, words(s, 0, 0, 0, 0, 0)); err != nil && !errors.As(err, &refused) {
				return fmt.Errorf("stopping the DSP's stream %d: %w", s, err)
			}
		}
	}
	return nil
}

const msgLen = 4096

func (d *dsp) answer(id uint32) error {
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		select {
		case <-d.stop:
			return errStopped
		default:
		}
		b := make([]byte, msgLen)
		if err := d.tlv(false, b); err != nil {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if binary.LittleEndian.Uint32(b[8:]) != id {
			continue
		}
		if s := int16(binary.LittleEndian.Uint16(b[12:])); s != 0 {
			return errStatus(s)
		}
		return nil
	}
	return errSilent
}

func (d *dsp) post(id uint32, cmd uint16, p []byte) error {
	return d.tlv(true, message(id, cmd, p))
}

// message is a command for the DSP: core 0, the size of what follows, the id, the command and its payload.
func message(id uint32, cmd uint16, p []byte) []byte {
	b := make([]byte, msgLen)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(p)+8))
	binary.LittleEndian.PutUint32(b[8:], id)
	binary.LittleEndian.PutUint16(b[12:], cmd)
	binary.LittleEndian.PutUint16(b[14:], uint16(len(p)))
	copy(b[16:], p)
	return b
}

func (d *dsp) tlv(write bool, b []byte) error {
	buf := make([]byte, 8+len(b))
	binary.LittleEndian.PutUint32(buf, 2)
	binary.LittleEndian.PutUint32(buf[4:], uint32(len(b)))
	copy(buf[8:], b)
	nr := uintptr(0x1a)
	if write {
		nr = 0x1b
	}
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, d.f.Fd(), 3<<30|8<<16|'U'<<8|nr, uintptr(unsafe.Pointer(&buf[0])))
	runtime.KeepAlive(buf)
	copy(b, buf[8:])
	if e != 0 {
		return e
	}
	return nil
}
