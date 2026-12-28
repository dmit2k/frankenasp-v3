//go:build linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dmit2k/frankenasp-v3/platforms"
)

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// fake is a DSP's stream: each read is a full period, unless script has something else for it.
type fake struct {
	script  func(read int) error
	reads   int
	dropped chan struct{}
	once    sync.Once
}

func newFake(script func(int) error) *fake {
	return &fake{script: script, dropped: make(chan struct{})}
}
func (f *fake) Drop() { f.once.Do(func() { close(f.dropped) }) }
func (f *fake) Read(b []byte) (int, error) {
	f.reads++
	if err := f.script(f.reads); err != nil {
		return 0, err
	}
	time.Sleep(time.Millisecond)
	return len(b), nil
}

// hang is a read that only Drop ends.
func (f *fake) hang() error { <-f.dropped; return syscall.EBADFD }

func runStream(t *testing.T, f *fake, w io.Writer, stop chan struct{}) error {
	t.Helper()
	got := make(chan error, 1)
	go func() { got <- stream(f, w, stop) }()
	select {
	case err := <-got:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end")
		return nil
	}
}

func TestStreamStartsWithReadyAndWholeBlocks(t *testing.T) {
	stop, out := make(chan struct{}), &bytes.Buffer{}
	f := newFake(func(n int) error {
		if n == 6 { // five periods are two blocks
			close(stop)
			return syscall.EBADFD
		}
		return nil
	})
	if err := runStream(t, f, out, stop); err != nil {
		t.Fatal(err)
	}
	if out.Bytes()[0] != 0xA7 || out.Len() != 1+2*10880 {
		t.Errorf("%d bytes", out.Len())
	}
}

func TestStreamEndsOnStopWhileAReadHangs(t *testing.T) {
	stop := make(chan struct{})
	var f *fake
	f = newFake(func(n int) error {
		if n == 4 {
			close(stop)
			return f.hang()
		}
		return nil
	})
	if err := runStream(t, f, io.Discard, stop); err != nil {
		t.Error(err)
	}
}

func TestStreamGivesUpOnADSPWithoutMicrophones(t *testing.T) {
	old := stall
	stall = 50 * time.Millisecond
	defer func() { stall = old }()
	var f *fake
	f = newFake(func(int) error { return f.hang() })
	out := &bytes.Buffer{}
	if err := runStream(t, f, out, make(chan struct{})); err == nil || out.Len() != 0 {
		t.Errorf("%v, after %d bytes", err, out.Len())
	}
}

// slow is TECHO5 not reading for a while.
type slow struct{ writes int }

func (s *slow) Write(b []byte) (int, error) {
	if s.writes++; s.writes == 4 {
		time.Sleep(400 * time.Millisecond)
	}
	return len(b), nil
}

func TestStreamSurvivesASlowReaderButNotADeadDSP(t *testing.T) {
	stop, w := make(chan struct{}), &slow{}
	overrun := false
	f := newFake(func(n int) error {
		if w.writes >= 4 && !overrun {
			overrun = true
			return errOverrun
		}
		if n == 60 {
			close(stop)
		}
		return nil
	})
	if err := runStream(t, f, w, stop); err != nil || !overrun {
		t.Errorf("after a pause of the reader: %v, overrun %v", err, overrun)
	}
	f = newFake(func(n int) error {
		if n > 10 {
			return errOverrun
		}
		return nil
	})
	if err := runStream(t, f, io.Discard, make(chan struct{})); err == nil {
		t.Error("went on without sound")
	}
}

func TestCommandOpensANewChannelOnlyWhenTheDSPIsSilent(t *testing.T) {
	silent, refused := fmt.Errorf("stopping: %w", errSilent), fmt.Errorf("starting: %w", errStatus(-5))
	for _, c := range []struct {
		name    string
		answers []error
		want    error
		opens   int
	}{
		{"answers", []error{nil}, nil, 1},
		{"silent once", []error{silent, nil}, nil, 2},
		{"always silent", []error{silent, silent, silent, nil}, errSilent, 3},
		{"refuses", []error{refused, nil}, errStatus(-5), 1},
		{"stopped", []error{errStopped, nil}, errStopped, 1},
	} {
		var opened []*dsp
		d, err := command(nil, func() (*dsp, error) {
			d := &dsp{want: make(chan uint32)}
			opened = append(opened, d)
			return d, nil
		}, func(*dsp) error { return c.answers[len(opened)-1] })
		if !errors.Is(err, c.want) || len(opened) != c.opens || (d != nil) != (err == nil) {
			t.Errorf("%s: got %v after %d channels, want %v after %d", c.name, err, len(opened), c.want, c.opens)
		}
		for _, o := range opened {
			if o == d {
				continue
			}
			select {
			case <-o.want:
			default:
				t.Errorf("%s: a channel it gave up on is still open", c.name)
			}
		}
	}
}

func TestStopEndsTheStartupCommands(t *testing.T) {
	stop := make(chan struct{})
	close(stop)
	d, err := command(stop, func() (*dsp, error) { return &dsp{want: make(chan uint32)}, nil },
		func(d *dsp) error {
			if err := d.answer(1); !errors.Is(err, errStopped) { // one it was already waiting for
				t.Errorf("answer: %v", err)
			}
			return d.startStreams(nil)
		})
	if d != nil || !errors.Is(err, errStopped) {
		t.Errorf("got %v, %v", d, err)
	}
}

func TestReleaseReportsAMarkItCannotRead(t *testing.T) {
	old := active
	t.Cleanup(func() { active = old })
	dir := t.TempDir()
	active = filepath.Join(dir, "none")
	if err := release(); err != nil {
		t.Errorf("nothing to release: %v", err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	active = filepath.Join(file, "mark") // ENOTDIR
	if err := release(); !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("got %v", err)
	}
}

func TestMessage(t *testing.T) {
	b := message(7, 4, words(1, 2))
	want := append(words(0, 16, 7, 4|8<<16), words(1, 2)...)
	if len(b) != msgLen || !bytes.Equal(b[:len(want)], want) {
		t.Errorf("% x", b[:32])
	}
}

// The kernel takes an ioctl only with its struct's exact size, which differs on the Echo's 32-bit kernel.
func TestIoctlNumbers(t *testing.T) {
	want := map[int][4]uintptr{4: {0xc25c4111, 0x800c4151, 0xc1105511, 0xc2c85513}, 8: {0xc2604111, 0x80184151, 0xc1105511, 0xc4c85513}}[longSize]
	if got := [4]uintptr{ioctlHwParams, ioctlReadi, ioctlElemInfo, ioctlElemWrite}; got != want {
		t.Errorf("%#x, want %#x", got, want)
	}
}

func TestPack(t *testing.T) {
	in, out := make([]byte, block*stride), make([]byte, blockBytes)
	put := func(f, c int, v int32) { binary.LittleEndian.PutUint32(in[f*stride+4*c:], uint32(v)) }
	for c := range 6 {
		put(1, c, int32(c+1)<<8)
	}
	put(1, 6, 1000)
	put(1, 7, -7)
	put(1, 8, 234)
	put(1, 12, 100<<16)
	put(2, 6, math.MaxInt32) // both sums are clipped, not wrapped
	put(2, 8, 1)
	put(2, 12, math.MinInt32)
	pack(out, in)
	for c, want := range []int32{1 << 8, 2 << 8, 3 << 8, 4 << 8, 5 << 8, 6 << 8, 1234, -7} {
		if got := int32(le32(out[32+4*c:])); got != want {
			t.Errorf("channel %d is %d, want %d", c, got, want)
		}
	}
	if got := int32(le32(out[2*32+24:])); got != math.MaxInt32 {
		t.Errorf("the reference is %d", got)
	}
	for f, want := range []int16{0, 1000, math.MinInt16} { // 20 dB
		if got := int16(binary.LittleEndian.Uint16(out[block*32+2*f:])); got != want {
			t.Errorf("speech %d is %d, want %d", f, got, want)
		}
	}
}

func TestControlsAreTheCaptureSides(t *testing.T) {
	got := controls(`<mixer>
  <ctl name="O26 I32 Switch" value="1" /><ctl name="O34 I24 Switch" value="1" /><ctl name="O42 I42 Switch" value="1" />
  <!-- <ctl name="O27 I33 Switch" value="1" /> -->
  <ctl name="GASRC0 Input Mux" value="Gasrc_6ch" /><ctl name="VA_IN_IO Mux" value="UL9_IO" />
  <ctl name="HAL BE Input Rate" value="96000" /><ctl name="Ch1 Digital Capture Vol A" value="201" />
  <ctl name="O04 I22 Switch" value="1" /><ctl name="O07 I25 Switch" value="0" /><ctl name="O20 I20 Switch" value="0" />
  <ctl name="Force_Connect_I40_O04" value="1" /><ctl name="PCM_DL2_IO Switch" value="1" /><ctl name="HAL BE Output Rate" value="96000" />
  <ctl name="Master TAS5805m Playback Volume A" value="110" /><ctl name="LineOut_Gain_Enable" value="0" />
  <path name="mic"><ctl name="O28 I34 Switch" value="1" /></path>
</mixer>`)
	want := [][2]string{{"O26 I32 Switch", "1"}, {"O34 I24 Switch", "1"}, {"O42 I42 Switch", "1"}, {"GASRC0 Input Mux", "Gasrc_6ch"},
		{"VA_IN_IO Mux", "UL9_IO"}, {"HAL BE Input Rate", "96000"}, {"Ch1 Digital Capture Vol A", "201"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

func TestAssetIsTheKnownVersionAndNoLink(t *testing.T) {
	old := sums
	defer func() { sums = old }()
	sum := sha256.Sum256([]byte("driver"))
	sums = map[string]string{"good.ko": hex.EncodeToString(sum[:]), "link.ko": hex.EncodeToString(sum[:]), "other.ko": hex.EncodeToString(sum[:])}
	dir := t.TempDir()
	real := filepath.Join(dir, "laser")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{"good.ko": "driver", "other.ko": "another", "unknown.ko": "driver"} {
		if err := os.WriteFile(filepath.Join(real, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Symlink("good.ko", filepath.Join(real, "link.ko")), os.Symlink("laser", filepath.Join(dir, "linked"))); err != nil {
		t.Fatal(err)
	}
	if b, err := asset(real, "good.ko"); err != nil || string(b) != "driver" {
		t.Errorf("%q, %v", b, err)
	}
	for _, name := range []string{"other.ko", "unknown.ko", "link.ko", "missing.ko"} {
		if _, err := asset(real, name); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if _, err := asset(filepath.Join(dir, "linked"), "good.ko"); err == nil {
		t.Error("a linked directory was followed")
	}
}

func TestCalibration(t *testing.T) {
	dir := t.TempDir()
	write := func(i int, s string) {
		if err := os.WriteFile(filepath.Join(dir, "miccal."+strconv.Itoa(i)), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 6 {
		write(i, "16384\n\x00")
	}
	write(5, "8192")
	b, err := calibration(dir)
	if err != nil || len(b) != 28 || le32(b) != 15 {
		t.Fatalf("% x, %v", b, err)
	}
	if first, last := math.Float32frombits(le32(b[4:])), math.Float32frombits(le32(b[24:])); first != 1 || last != 0.5 {
		t.Errorf("gains %v and %v", first, last)
	}
	for _, bad := range []string{"", "none", "4095", "65537", "-16384"} {
		write(5, bad)
		if _, err := calibration(dir); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestHwParams(t *testing.T) {
	p := hwParams(pcmConfig{channels: 14, rate: 16000, format: formatS32LE, bits: 32, period: 128, periods: 16})
	interval := func(n int) (uint32, uint32) { return le32(p[260+(n-8)*12:]), le32(p[264+(n-8)*12:]) }
	for n, want := range map[int]uint32{8: 32, 9: 448, 10: 14, 11: 16000, 13: 128, 15: 16} {
		if lo, hi := interval(n); lo != want || hi != want {
			t.Errorf("interval %d is %d to %d, want %d", n, lo, hi, want)
		}
	}
	if lo, hi := interval(12); lo != 0 || hi != math.MaxUint32 {
		t.Errorf("the period time is %d to %d, want any", lo, hi)
	}
	if le32(p[4:]) != 1<<3 || le32(p[36:]) != 1<<10 || le32(p[68:]) != 1 {
		t.Error("access, format or subformat")
	}
}

// The installer delivers the files by the release contract, and this program checks them again.
func TestSumsAreTheContracts(t *testing.T) {
	b, err := os.ReadFile("../release-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var c platforms.ReleaseContract
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range c.Runtime.CaptureFiles {
		if filepath.Dir(f.InstallTo) != filepath.Base(assets) {
			t.Errorf("%s goes to %s", f.Path, f.InstallTo)
		}
		got[filepath.Base(f.InstallTo)] = f.SHA256
	}
	if !reflect.DeepEqual(got, sums) {
		t.Errorf("the contract has %v", got)
	}
}
