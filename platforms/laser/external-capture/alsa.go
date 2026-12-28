//go:build linux

package main

// What this helper needs of ALSA's ioctl interface: capture streams, and mixer controls by name. Taken from TECHO5's
// echod/internal/lib/alsa (MIT, TECHO5 contributors).

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	longSize = strconv.IntSize / 8 // the kernel's long, which the structs' sizes and so the ioctl numbers depend on

	// struct snd_pcm_hw_params: flags, 8 masks of 32 bytes, 21 intervals of 12, six scalars, a long, reserved[64].
	maskOff      = 4
	intervalOff  = maskOff + 8*32
	rmaskOff     = intervalOff + 21*12
	hwParamsSize = rmaskOff + 6*4 + longSize + 64

	paramAccess, paramFormat, paramSubformat    = 0, 1, 2 // masks
	paramSampleBits, paramFrameBits             = 8, 9    // intervals, up to 19
	paramChannels, paramRate                    = 10, 11
	paramPeriodSize, paramPeriods, lastInterval = 13, 15, 19

	accessRWInterleaved = 3
	formatS16LE         = 2
	formatS32LE         = 10

	// snd_ctl_elem_id, _info and _value.
	elemIDSize    = 64
	elemInfoSize  = 272
	valueOff      = elemIDSize + 8
	elemValueSize = valueOff + 128*longSize + 128
	idNameOff     = 16
	idNameLen     = 44
	ifaceMixer    = 2
	infoItemsOff  = elemIDSize + 16

	typeEnumerated = 3
)

func ioc(dir, typ, nr, size uintptr) uintptr { return dir<<30 | size<<16 | typ<<8 | nr }

var (
	ioctlHwParams  = ioc(3, 'A', 0x11, hwParamsSize)
	ioctlPrepare   = ioc(0, 'A', 0x40, 0)
	ioctlStart     = ioc(0, 'A', 0x42, 0)
	ioctlDrop      = ioc(0, 'A', 0x43, 0)
	ioctlReadi     = ioc(2, 'A', 0x51, 3*longSize)
	ioctlElemInfo  = ioc(3, 'U', 0x11, elemInfoSize)
	ioctlElemWrite = ioc(3, 'U', 0x13, elemValueSize)
)

func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

type pcmConfig struct{ channels, rate, format, bits, period, periods int }

type capture struct {
	f          *os.File
	frameBytes int

	mu      sync.Mutex
	dropped bool // for good: Read does not start it again
}

func hwParams(cfg pcmConfig) (p [hwParamsSize]byte) {
	put := func(off int, v uint32) { binary.LittleEndian.PutUint32(p[off:], v) }
	for m, bit := range map[int]int{paramAccess: accessRWInterleaved, paramFormat: cfg.format, paramSubformat: 0} {
		put(maskOff+m*32+(bit>>5)*4, 1<<(bit&31))
	}
	for n := paramSampleBits; n <= lastInterval; n++ {
		put(intervalOff+(n-paramSampleBits)*12+4, ^uint32(0)) // any value, for the driver to choose
	}
	for n, v := range map[int]int{
		paramSampleBits: cfg.bits, paramFrameBits: cfg.bits * cfg.channels, paramChannels: cfg.channels,
		paramRate: cfg.rate, paramPeriodSize: cfg.period, paramPeriods: cfg.periods,
	} {
		off := intervalOff + (n-paramSampleBits)*12
		put(off, uint32(v))
		put(off+4, uint32(v))
		put(off+8, 1<<2) // integer
	}
	put(rmaskOff, ^uint32(0))
	put(rmaskOff+8, ^uint32(0))
	return p
}

// openCapture opens and starts a capture stream. If another program has it, it fails and does not wait.
func openCapture(card, device int, cfg pcmConfig) (*capture, error) {
	f, err := os.OpenFile(fmt.Sprintf("/dev/snd/pcmC%dD%dc", card, device), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	p := hwParams(cfg)
	if err = syscall.SetNonblock(int(f.Fd()), false); err == nil {
		err = ioctl(f, ioctlHwParams, unsafe.Pointer(&p))
	}
	if err == nil {
		err = ioctl(f, ioctlPrepare, nil)
	}
	if err == nil {
		err = ioctl(f, ioctlStart, nil)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &capture{f: f, frameBytes: cfg.channels * cfg.bits / 8}, nil
}

var errOverrun = errors.New("overrun")

// Read reads whole frames. After an overrun it starts the stream again and returns errOverrun; after Drop it returns
// os.ErrClosed.
func (c *capture) Read(b []byte) (int, error) {
	x := struct {
		result int
		buf    *byte
		frames uintptr
	}{buf: &b[0], frames: uintptr(len(b) / c.frameBytes)}
	if err := ioctl(c.f, ioctlReadi, unsafe.Pointer(&x)); err != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.dropped {
			return 0, os.ErrClosed
		}
		if errors.Is(err, syscall.EPIPE) {
			_ = ioctl(c.f, ioctlPrepare, nil)
			_ = ioctl(c.f, ioctlStart, nil)
			return 0, errOverrun
		}
		return 0, err
	}
	return x.result * c.frameBytes, nil
}

// Drop stops the stream for good, which ends a Read in another goroutine.
func (c *capture) Drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropped = true
	_ = ioctl(c.f, ioctlDrop, nil)
}

func (c *capture) Close() error {
	c.Drop()
	return c.f.Close()
}

type mixer struct{ f *os.File }

type control struct {
	numid, typ, count uint32
	items             []string // of an enumerated control
}

func openMixer(card int) (*mixer, error) {
	f, err := os.OpenFile(fmt.Sprintf("/dev/snd/controlC%d", card), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &mixer{f}, nil
}

func (m *mixer) Close() error { return m.f.Close() }

// lookup asks the card about this one control. Reading them all is slow, and on some boards has side effects.
func (m *mixer) lookup(name string) (control, error) {
	var b [elemInfoSize]byte
	if len(name) >= idNameLen {
		return control{}, errors.New("name too long")
	}
	binary.LittleEndian.PutUint32(b[4:], ifaceMixer)
	copy(b[idNameOff:], name)
	if err := ioctl(m.f, ioctlElemInfo, unsafe.Pointer(&b)); err != nil {
		return control{}, err
	}
	u := func(off int) uint32 { return binary.LittleEndian.Uint32(b[off:]) }
	c := control{numid: u(0), typ: u(elemIDSize), count: u(elemIDSize + 8)}
	if c.typ != typeEnumerated {
		return c, nil
	}
	for i := range u(infoItemsOff) {
		var q [elemInfoSize]byte
		binary.LittleEndian.PutUint32(q[0:], c.numid)
		binary.LittleEndian.PutUint32(q[infoItemsOff+4:], i)
		if err := ioctl(m.f, ioctlElemInfo, unsafe.Pointer(&q)); err != nil {
			return c, err
		}
		item, _, _ := strings.Cut(string(q[infoItemsOff+8:infoItemsOff+72]), "\x00")
		c.items = append(c.items, item)
	}
	return c, nil
}

// set writes v to every channel of a control that is a switch, a level or enumerated.
func (m *mixer) set(c control, v uint32) error {
	var b [elemValueSize]byte
	binary.LittleEndian.PutUint32(b[0:], c.numid)
	w := longSize
	if c.typ == typeEnumerated {
		w = 4
	}
	for i := range min(int(c.count), 128) {
		if w == 8 {
			binary.LittleEndian.PutUint64(b[valueOff+i*w:], uint64(int64(int32(v))))
		} else {
			binary.LittleEndian.PutUint32(b[valueOff+i*w:], v)
		}
	}
	return ioctl(m.f, ioctlElemWrite, unsafe.Pointer(&b))
}

func (m *mixer) setItem(c control, item string) error {
	for i, have := range c.items {
		if strings.EqualFold(have, item) {
			return m.set(c, uint32(i))
		}
	}
	return fmt.Errorf("no item %q, only %q", item, c.items)
}
