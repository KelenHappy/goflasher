package blockio

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"testing"
)

// geometry is a test device's size and logical sector size in bytes.
type geometry struct {
	size, sector int64
}

// span is the n bytes starting at off.
type span struct {
	off int64
	n   int
}

func (s span) end() int64 { return s.off + int64(s.n) }

// faultOffset is the device byte whose access fails, or noFault.
type faultOffset int64

const noFault faultOffset = -1

// hits reports whether a request for s touches the faulty byte.
func (f faultOffset) hits(s span) bool {
	if f == noFault {
		return false
	}
	return s.off <= int64(f) && int64(f) < s.end()
}

// strictDevice behaves like a Windows raw disk handle: any request whose
// offset or length is not a whole number of sectors fails.
type strictDevice struct {
	data        []byte
	sector      int64
	maxRequest  int
	failReadAt  faultOffset
	failWriteAt faultOffset
	truncateAt  int64
}

var errMisaligned = errors.New("misaligned request")

func newStrictDevice(g geometry) *strictDevice {
	return &strictDevice{data: make([]byte, g.size), sector: g.sector, failReadAt: noFault, failWriteAt: noFault, truncateAt: -1}
}

func (d *strictDevice) check(s span) error {
	if s.off%d.sector != 0 || int64(s.n)%d.sector != 0 {
		return fmt.Errorf("%w: off=%d len=%d", errMisaligned, s.off, s.n)
	}
	if s.off < 0 || s.end() > int64(len(d.data)) {
		return fmt.Errorf("request beyond device: off=%d len=%d", s.off, s.n)
	}
	d.maxRequest = max(d.maxRequest, s.n)
	return nil
}

func (d *strictDevice) ReadAt(p []byte, off int64) (int, error) {
	request := span{off: off, n: len(p)}
	if err := d.check(request); err != nil {
		return 0, err
	}
	if d.failReadAt.hits(request) {
		return 0, errors.New("injected read failure")
	}
	if d.truncateAt >= 0 && request.end() > d.truncateAt {
		n := copy(p, d.data[off:max(off, d.truncateAt)])
		return n, io.EOF
	}
	return copy(p, d.data[off:]), nil
}

func (d *strictDevice) WriteAt(p []byte, off int64) (int, error) {
	request := span{off: off, n: len(p)}
	if err := d.check(request); err != nil {
		return 0, err
	}
	if d.failWriteAt.hits(request) {
		return 0, errors.New("injected write failure")
	}
	return copy(d.data[off:], p), nil
}

func newTestAligned(t *testing.T, g geometry) (*Aligned, *strictDevice) {
	t.Helper()
	dev := newStrictDevice(g)
	a, err := NewAligned(dev, uint32(g.sector), uint64(g.size))
	if err != nil {
		t.Fatal(err)
	}
	return a, dev
}

// seed selects one of the recognizable byte patterns tests write.
type seed byte

// fill overwrites p with the pattern and returns it.
func (s seed) fill(p []byte) []byte {
	for i := range p {
		p[i] = byte(s) + byte(i*7)
	}
	return p
}

func TestNewAlignedRejectsInvalidGeometry(t *testing.T) {
	dev := newStrictDevice(geometry{size: 4096, sector: 512})
	tests := []struct {
		name   string
		dev    Device
		sector uint32
		size   uint64
	}{
		{"nil device", nil, 512, 4096},
		{"zero sector", dev, 0, 4096},
		{"small sector", dev, 256, 4096},
		{"non power of two", dev, 1536, 4608},
		{"huge sector", dev, 128 << 10, 128 << 10},
		{"zero size", dev, 512, 0},
		{"partial final sector", dev, 512, 4097},
		{"size overflows int64", dev, 512, 1 << 63},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewAligned(tt.dev, tt.sector, tt.size); !errors.Is(err, ErrInvalidGeometry) {
				t.Fatalf("error = %v, want ErrInvalidGeometry", err)
			}
		})
	}
}

func TestUnalignedWritePreservesNeighbouringBytes(t *testing.T) {
	a, dev := newTestAligned(t, geometry{size: 8 * 512, sector: 512})
	seed(1).fill(dev.data)
	want := append([]byte(nil), dev.data...)
	payload := seed(90).fill(make([]byte, 1000))
	const off = 300
	copy(want[off:], payload)

	n, err := a.WriteAt(payload, off)
	if err != nil || n != len(payload) {
		t.Fatalf("WriteAt = %d, %v", n, err)
	}
	if !bytes.Equal(dev.data, want) {
		t.Fatal("device contents differ from expected merge")
	}
}

func TestWriteWithinOneSector(t *testing.T) {
	a, dev := newTestAligned(t, geometry{size: 4 * 512, sector: 512})
	seed(3).fill(dev.data)
	want := append([]byte(nil), dev.data...)
	copy(want[515:], []byte("abc"))
	if n, err := a.WriteAt([]byte("abc"), 515); err != nil || n != 3 {
		t.Fatalf("WriteAt = %d, %v", n, err)
	}
	if !bytes.Equal(dev.data, want) {
		t.Fatal("single-sector patch changed unrelated bytes")
	}
}

func TestAlignedWriteSkipsReadModifyWrite(t *testing.T) {
	a, dev := newTestAligned(t, geometry{size: 8 * 512, sector: 512})
	dev.failReadAt = 0 // any read of the first sectors would fail
	payload := seed(5).fill(make([]byte, 1024))
	if n, err := a.WriteAt(payload, 0); err != nil || n != len(payload) {
		t.Fatalf("WriteAt = %d, %v", n, err)
	}
	if !bytes.Equal(dev.data[:1024], payload) {
		t.Fatal("aligned write mismatch")
	}
}

func TestUnalignedReadReturnsExactRange(t *testing.T) {
	a, dev := newTestAligned(t, geometry{size: 16 * 512, sector: 512})
	seed(7).fill(dev.data)
	got := make([]byte, 1777)
	if n, err := a.ReadAt(got, 333); err != nil || n != len(got) {
		t.Fatalf("ReadAt = %d, %v", n, err)
	}
	if !bytes.Equal(got, dev.data[333:333+1777]) {
		t.Fatal("unaligned read mismatch")
	}
}

func TestReadAtEndReportsEOF(t *testing.T) {
	a, dev := newTestAligned(t, geometry{size: 4 * 512, sector: 512})
	seed(9).fill(dev.data)
	got := make([]byte, 100)
	n, err := a.ReadAt(got, 2000)
	if n != 48 || !errors.Is(err, io.EOF) {
		t.Fatalf("ReadAt = %d, %v; want 48, EOF", n, err)
	}
	if !bytes.Equal(got[:n], dev.data[2000:]) {
		t.Fatal("tail read mismatch")
	}
	if n, err := a.ReadAt(got, 2048); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("ReadAt past end = %d, %v", n, err)
	}
	if n, err := a.ReadAt(got, -1); n != 0 || !errors.Is(err, ErrOutOfRange) {
		t.Fatalf("ReadAt negative = %d, %v", n, err)
	}
}

func TestWriteOutOfRangeIsRejectedBeforeWriting(t *testing.T) {
	a, dev := newTestAligned(t, geometry{size: 4 * 512, sector: 512})
	before := append([]byte(nil), dev.data...)
	for _, tt := range []span{{-1, 1}, {2047, 2}, {2049, 0}, {0, 2049}} {
		if n, err := a.WriteAt(seed(1).fill(make([]byte, tt.n)), tt.off); n != 0 || !errors.Is(err, ErrOutOfRange) {
			t.Fatalf("WriteAt(len=%d, off=%d) = %d, %v", tt.n, tt.off, n, err)
		}
	}
	if !bytes.Equal(dev.data, before) {
		t.Fatal("rejected write modified the device")
	}
	if n, err := a.WriteAt([]byte{1}, 2047); n != 1 || err != nil {
		t.Fatalf("last-byte write = %d, %v", n, err)
	}
}

func TestDeviceErrorsPropagate(t *testing.T) {
	a, dev := newTestAligned(t, geometry{size: 8 * 512, sector: 512})
	dev.failReadAt = 1024
	if _, err := a.WriteAt([]byte{1}, 1030); err == nil {
		t.Fatal("read-modify-write ignored a read failure")
	}
	if dev.data[1030] != 0 {
		t.Fatal("failed read-modify-write still wrote")
	}
	if _, err := a.ReadAt(make([]byte, 10), 1025); err == nil {
		t.Fatal("unaligned read ignored a device failure")
	}

	// The head patch (24 bytes) and one whole sector succeed; the tail patch
	// fails, so exactly the committed prefix is reported.
	dev.failReadAt = noFault
	dev.failWriteAt = 2048
	n, err := a.WriteAt(make([]byte, 1500), 1000)
	if err == nil || n != 24+1024 {
		t.Fatalf("WriteAt = %d, %v; want %d and an error", n, err, 24+1024)
	}
}

func TestShortDeviceReadIsAnError(t *testing.T) {
	a, dev := newTestAligned(t, geometry{size: 8 * 512, sector: 512})
	dev.truncateAt = 1536
	if _, err := a.ReadAt(make([]byte, 100), 1500); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error = %v, want ErrUnexpectedEOF", err)
	}
	if _, err := a.WriteAt([]byte{1}, 1600); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error = %v, want ErrUnexpectedEOF", err)
	}
}

func TestDeviceRequestsAreBounded(t *testing.T) {
	const size = 4*maxTransfer + 4096
	a, dev := newTestAligned(t, geometry{size: size, sector: 4096})
	payload := seed(11).fill(make([]byte, 3*maxTransfer+100))
	if _, err := a.WriteAt(payload, 4096+17); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := a.ReadAt(got, 4096+17); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("large round trip mismatch")
	}
	aligned := make([]byte, 2*maxTransfer)
	if _, err := a.ReadAt(aligned, 0); err != nil {
		t.Fatal(err)
	}
	if dev.maxRequest > maxTransfer {
		t.Fatalf("largest device request %d exceeds %d", dev.maxRequest, maxTransfer)
	}
}

// TestMatchesByteModel replays random overlapping reads and writes against a
// plain byte slice and requires identical observable behaviour.
func TestMatchesByteModel(t *testing.T) {
	for _, sector := range []int64{512, 4096} {
		g := geometry{size: 64 * 4096, sector: sector}
		t.Run(fmt.Sprint(sector), func(t *testing.T) { checkAgainstByteModel(t, g) })
	}
}

func checkAgainstByteModel(t *testing.T, g geometry) {
	a, dev := newTestAligned(t, g)
	m := byteModel{t: t, a: a, model: make([]byte, g.size), rng: rand.New(rand.NewSource(g.sector))}
	for i := range 2000 {
		off := m.rng.Int63n(g.size)
		n := m.rng.Intn(int(min(g.size-off, 3*g.sector+1))) + 1
		op := operation{index: i, span: span{off: off, n: n}}
		if m.rng.Intn(2) == 0 {
			m.write(op)
		} else {
			m.read(op)
		}
	}
	if !bytes.Equal(dev.data, m.model) {
		t.Fatal("final device contents differ from model")
	}
}

// operation is one step of the replay, numbered for failure messages.
type operation struct {
	index int
	span
}

// byteModel applies each operation to an Aligned device and to a plain byte
// slice, and requires both to observe the same bytes.
type byteModel struct {
	t     *testing.T
	a     *Aligned
	model []byte
	rng   *rand.Rand
}

func (m *byteModel) write(op operation) {
	m.t.Helper()
	p := make([]byte, op.n)
	m.rng.Read(p)
	if w, err := m.a.WriteAt(p, op.off); err != nil || w != op.n {
		m.t.Fatalf("op %d WriteAt(%d, %d) = %d, %v", op.index, op.n, op.off, w, err)
	}
	copy(m.model[op.off:], p)
}

func (m *byteModel) read(op operation) {
	m.t.Helper()
	got := make([]byte, op.n)
	if r, err := m.a.ReadAt(got, op.off); err != nil || r != op.n {
		m.t.Fatalf("op %d ReadAt(%d, %d) = %d, %v", op.index, op.n, op.off, r, err)
	}
	if !bytes.Equal(got, m.model[op.off:op.end()]) {
		m.t.Fatalf("op %d read mismatch at %d", op.index, op.off)
	}
}
