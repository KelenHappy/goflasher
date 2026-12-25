// Package gpt builds platform-independent GUID partition tables using logical
// sector LBAs. Byte offsets are derived only at the final WriterAt boundary.
package gpt

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"unicode/utf16"
)

const (
	EntryCount      uint32    = 128
	EntrySize       uint32    = 128
	HeaderSize      uint32    = 92
	alignmentBytes  byteCount = 1 << 20
	entryArrayBytes           = byteCount(EntryCount) * byteCount(EntrySize)
	espName                   = "EFI System Partition"
)

var ErrInvalidLayout = errors.New("invalid GPT layout")

type GUID [16]byte

var EFITypeGUID = GUID{0xc1, 0x2a, 0x73, 0x28, 0xf8, 0x1f, 0x11, 0xd2, 0xba, 0x4b, 0x00, 0xa0, 0xc9, 0x3e, 0xc9, 0x3b}

// MarshalBinary returns EFI/GPT mixed-endian on-disk GUID bytes.
func (g GUID) MarshalBinary() []byte {
	return []byte{g[3], g[2], g[1], g[0], g[5], g[4], g[7], g[6], g[8], g[9], g[10], g[11], g[12], g[13], g[14], g[15]}
}

type Layout struct {
	LogicalSectorSize           SectorSize
	TotalLBAs                   LBA
	FirstUsableLBA              LBA
	LastUsableLBA               LBA
	PartitionStartLBA           LBA
	PartitionEndLBA             LBA
	PrimaryEntriesLBA           LBA
	BackupEntriesLBA            LBA
	DiskGUID                    GUID
	PartitionGUID               GUID
	primaryHeader, backupHeader headerSector
	entries                     []byte
}

// LBA is a logical block address, or a count of logical blocks.
type LBA uint64

// alignUp rounds l up to a multiple of a, failing on overflow or a zero a.
func (l LBA) alignUp(a LBA) (LBA, bool) {
	if a == 0 {
		return 0, false
	}
	r := l % a
	if r == 0 {
		return l, true
	}
	d := a - r
	if l > math.MaxUint64-d {
		return 0, false
	}
	return l + d, true
}

// SectorSize is the logical sector size, in bytes, every LBA is measured in.
type SectorSize uint64

func (s SectorSize) valid() bool {
	return s >= 512 && s&(s-1) == 0
}

// sectorsFor is how many sectors hold n bytes, failing on a zero sector size.
func (s SectorSize) sectorsFor(n byteCount) (LBA, bool) {
	if s == 0 {
		return 0, false
	}
	sectors := LBA(n / byteCount(s))
	if n%byteCount(s) != 0 {
		sectors++
	}
	return sectors, true
}

// alignedStart rounds firstUsable up to the 1 MiB partition alignment.
func (s SectorSize) alignedStart(firstUsable LBA) (LBA, bool) {
	alignLBAs, ok := s.sectorsFor(alignmentBytes)
	if !ok {
		return 0, false
	}
	return firstUsable.alignUp(alignLBAs)
}

// bytes is the size of n sectors, failing on overflow.
func (s SectorSize) bytes(n LBA) (byteCount, bool) {
	if s != 0 && uint64(n) > math.MaxUint64/uint64(s) {
		return 0, false
	}
	return byteCount(n) * byteCount(s), true
}

// offset is the byte offset of at, failing when it is not a valid int64.
func (s SectorSize) offset(at LBA) (int64, bool) {
	b, ok := s.bytes(at)
	if !ok || b > math.MaxInt64 {
		return 0, false
	}
	return int64(b), true
}

// byteCount is a size or offset in bytes, as opposed to sectors.
type byteCount uint64

// byteRange is the bytes [offset, offset+size).
type byteRange struct {
	offset, size byteCount
}

// within reports whether r lies within [0, limit] without overflowing.
func (r byteRange) within(limit byteCount) bool {
	return r.offset <= limit && r.size <= limit-r.offset
}

// disk is the target's size in logical sectors.
type disk struct {
	total  LBA
	sector SectorSize
}

// geometry is the LBA placement of the GPT metadata and the single partition.
type geometry struct {
	last, firstUsable, lastUsable, backupEntries, start LBA
}

// Build creates one EFI System Partition. random may be nil to use crypto/rand.
func Build(total LBA, sector SectorSize, random io.Reader) (*Layout, error) {
	g, err := disk{total: total, sector: sector}.plan()
	if err != nil {
		return nil, err
	}
	if random == nil {
		random = rand.Reader
	}
	l := &Layout{LogicalSectorSize: sector, TotalLBAs: total, FirstUsableLBA: g.firstUsable, LastUsableLBA: g.lastUsable, PartitionStartLBA: g.start, PartitionEndLBA: g.lastUsable, PrimaryEntriesLBA: 2, BackupEntriesLBA: g.backupEntries, entries: make([]byte, entryArrayBytes)}
	if err := l.assignGUIDs(random); err != nil {
		return nil, err
	}
	l.encodePartitionEntry()
	entriesCRC := crc32.ChecksumIEEE(l.entries)
	l.primaryHeader = l.header(headerFields{1, g.last, l.PrimaryEntriesLBA, entriesCRC})
	l.backupHeader = l.header(headerFields{g.last, 1, l.BackupEntriesLBA, entriesCRC})
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return l, nil
}

// plan places the primary and backup metadata around a usable region and
// aligns the partition start to 1 MiB.
func (d disk) plan() (geometry, error) {
	if !d.sector.valid() {
		return geometry{}, ErrInvalidLayout
	}
	if _, ok := d.sector.offset(d.total); !ok {
		return geometry{}, ErrInvalidLayout
	}
	entrySectors, ok := d.sector.sectorsFor(entryArrayBytes)
	if !ok || !d.metadataFits(entrySectors) {
		return geometry{}, ErrInvalidLayout
	}
	g := geometry{last: d.total - 1, firstUsable: 2 + entrySectors}
	g.backupEntries = g.last - entrySectors
	g.lastUsable = g.backupEntries - 1
	start, ok := d.sector.alignedStart(g.firstUsable)
	g.start = start
	if !ok || g.start > g.lastUsable {
		return geometry{}, ErrInvalidLayout
	}
	return g, nil
}

// metadataFits reports whether the protective MBR, both headers and both entry
// arrays fit on the disk with at least one LBA left between the arrays.
func (d disk) metadataFits(entrySectors LBA) bool {
	if d.total < 4 {
		return false
	}
	return entrySectors <= d.total-3
}
func (l *Layout) assignGUIDs(random io.Reader) error {
	if err := fillGUID(random, &l.DiskGUID); err != nil {
		return err
	}
	if err := fillGUID(random, &l.PartitionGUID); err != nil {
		return err
	}
	if l.DiskGUID == l.PartitionGUID {
		return ErrInvalidLayout
	}
	return nil
}
func (l *Layout) encodePartitionEntry() {
	e := l.entries[:EntrySize]
	copy(e[0:16], EFITypeGUID.MarshalBinary())
	copy(e[16:32], l.PartitionGUID.MarshalBinary())
	binary.LittleEndian.PutUint64(e[32:40], uint64(l.PartitionStartLBA))
	binary.LittleEndian.PutUint64(e[40:48], uint64(l.PartitionEndLBA))
	for i, v := range utf16.Encode([]rune(espName)) {
		binary.LittleEndian.PutUint16(e[56+i*2:], v)
	}
}
func fillGUID(r io.Reader, g *GUID) error {
	if _, err := io.ReadFull(r, g[:]); err != nil {
		return err
	}
	g[6] = (g[6] & 0x0f) | 0x40
	g[8] = (g[8] & 0x3f) | 0x80
	return nil
}
func (l *Layout) header(f headerFields) headerSector {
	b := make(headerSector, l.LogicalSectorSize)
	copy(b, "EFI PART")
	binary.LittleEndian.PutUint32(b[8:12], 0x00010000)
	binary.LittleEndian.PutUint32(b[12:16], HeaderSize)
	binary.LittleEndian.PutUint64(b[24:32], uint64(f.current))
	binary.LittleEndian.PutUint64(b[32:40], uint64(f.alternate))
	binary.LittleEndian.PutUint64(b[40:48], uint64(l.FirstUsableLBA))
	binary.LittleEndian.PutUint64(b[48:56], uint64(l.LastUsableLBA))
	copy(b[56:72], l.DiskGUID.MarshalBinary())
	binary.LittleEndian.PutUint64(b[72:80], uint64(f.entriesLBA))
	binary.LittleEndian.PutUint32(b[80:84], EntryCount)
	binary.LittleEndian.PutUint32(b[84:88], EntrySize)
	binary.LittleEndian.PutUint32(b[88:92], f.entriesCRC)
	binary.LittleEndian.PutUint32(b[16:20], crc32.ChecksumIEEE(b[:HeaderSize]))
	return b
}

func (l *Layout) Validate() error {
	if l == nil || !l.validMetadataLBAs() {
		return ErrInvalidLayout
	}
	if !l.validPartitionBounds() || !l.validHeaders() {
		return ErrInvalidLayout
	}
	return nil
}

// validMetadataLBAs checks that the entry arrays and usable region sit exactly
// where Build places them for this disk and sector size.
func (l *Layout) validMetadataLBAs() bool {
	if l.LogicalSectorSize < 512 || l.TotalLBAs < 2 {
		return false
	}
	if byteCount(len(l.entries)) != entryArrayBytes {
		return false
	}
	entrySectors, ok := l.LogicalSectorSize.sectorsFor(entryArrayBytes)
	backupEntries := l.TotalLBAs - 1 - entrySectors
	want := [4]LBA{2, backupEntries, 2 + entrySectors, backupEntries - 1}
	got := [4]LBA{l.PrimaryEntriesLBA, l.BackupEntriesLBA, l.FirstUsableLBA, l.LastUsableLBA}
	return ok && got == want
}
func (l *Layout) validPartitionBounds() bool {
	if l.PartitionStartLBA > l.PartitionEndLBA {
		return false
	}
	return l.PartitionStartLBA >= l.FirstUsableLBA && l.PartitionEndLBA <= l.LastUsableLBA
}
func (l *Layout) validHeaders() bool {
	last := l.TotalLBAs - 1
	entriesCRC := crc32.ChecksumIEEE(l.entries)
	return l.primaryHeader.matches(headerFields{1, last, l.PrimaryEntriesLBA, entriesCRC}) &&
		l.backupHeader.matches(headerFields{last, 1, l.BackupEntriesLBA, entriesCRC})
}

// headerFields are the header values that differ between the primary and
// backup copies, plus the CRC both share over the entry array.
type headerFields struct {
	current, alternate, entriesLBA LBA
	entriesCRC                     uint32
}

// headerSector is one encoded GPT header, padded to a logical sector.
type headerSector []byte

// matches reports whether h has a valid CRC and carries want.
func (h headerSector) matches(want headerFields) bool {
	if !h.validCRC() {
		return false
	}
	got := headerFields{
		current:    LBA(binary.LittleEndian.Uint64(h[24:32])),
		alternate:  LBA(binary.LittleEndian.Uint64(h[32:40])),
		entriesLBA: LBA(binary.LittleEndian.Uint64(h[72:80])),
		entriesCRC: binary.LittleEndian.Uint32(h[88:92]),
	}
	return got == want
}

func (h headerSector) validCRC() bool {
	if len(h) < int(HeaderSize) || binary.LittleEndian.Uint32(h[12:16]) != HeaderSize {
		return false
	}
	b := append([]byte(nil), h[:HeaderSize]...)
	want := binary.LittleEndian.Uint32(b[16:20])
	binary.LittleEndian.PutUint32(b[16:20], 0)
	return crc32.ChecksumIEEE(b) == want
}

func (l *Layout) WriteTo(w io.WriterAt) error {
	if w == nil {
		return ErrInvalidLayout
	}
	if err := l.Validate(); err != nil {
		return err
	}
	mbr := make([]byte, l.LogicalSectorSize)
	p := mbr[446:462]
	p[4] = 0xee
	binary.LittleEndian.PutUint32(p[8:12], 1)
	n := l.TotalLBAs - 1
	if n > math.MaxUint32 {
		n = math.MaxUint32
	}
	binary.LittleEndian.PutUint32(p[12:16], uint32(n))
	mbr[510] = 0x55
	mbr[511] = 0xaa
	for _, p := range []placement{{0, mbr}, {1, l.primaryHeader}, {l.PrimaryEntriesLBA, l.entries}, {l.BackupEntriesLBA, l.entries}, {l.TotalLBAs - 1, l.backupHeader}} {
		if err := p.write(w, l.LogicalSectorSize); err != nil {
			return err
		}
	}
	return nil
}

// placement is data destined for the sectors starting at at.
type placement struct {
	at   LBA
	data []byte
}

// write stores p.data at its byte offset, continuing after short writes. An
// offset that is not a valid int64 is ErrInvalidLayout.
func (p placement) write(w io.WriterAt, s SectorSize) error {
	off, ok := s.offset(p.at)
	if !ok {
		return ErrInvalidLayout
	}
	data := p.data
	for len(data) > 0 {
		n, err := w.WriteAt(data, off)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
		off += int64(n)
	}
	return nil
}

// PartitionWriterAt translates partition-relative offsets and rejects an
// invalid request in full before making any underlying write.
type PartitionWriterAt struct {
	w    io.WriterAt
	area byteRange
}

func NewPartitionWriterAt(w io.WriterAt, start, end LBA, sector SectorSize) (*PartitionWriterAt, error) {
	if w == nil {
		return nil, ErrInvalidLayout
	}
	area, ok := partitionRange{start: start, end: end, sector: sector}.extent()
	if !ok {
		return nil, ErrInvalidLayout
	}
	return &PartitionWriterAt{w: w, area: area}, nil
}

// partitionRange is an inclusive LBA range and the sector size it counts in.
type partitionRange struct {
	start, end LBA
	sector     SectorSize
}

// extent converts r to bytes, failing unless its end is still addressable as
// an int64 offset.
func (r partitionRange) extent() (byteRange, bool) {
	if r.sector == 0 || r.start > r.end {
		return byteRange{}, false
	}
	span := r.end - r.start
	if span == math.MaxUint64 {
		return byteRange{}, false
	}
	offset, ok := r.sector.bytes(r.start)
	if !ok {
		return byteRange{}, false
	}
	size, ok := r.sector.bytes(span + 1)
	if !ok {
		return byteRange{}, false
	}
	area := byteRange{offset: offset, size: size}
	return area, area.within(math.MaxInt64)
}
func (p *PartitionWriterAt) WriteAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, ErrInvalidLayout
	}
	request := byteRange{offset: byteCount(off), size: byteCount(len(b))}
	if !request.within(p.area.size) {
		return 0, ErrInvalidLayout
	}
	// extent bounded the whole partition to int64, so this cannot overflow.
	return p.w.WriteAt(b, int64(p.area.offset+request.offset))
}

// Sync flushes the backing device when it supports syncing. This makes a
// partition view suitable for APIs which require both WriterAt and Sync while
// preserving support for in-memory WriterAt implementations.
func (p *PartitionWriterAt) Sync() error {
	if s, ok := p.w.(interface{ Sync() error }); ok {
		return s.Sync()
	}
	return nil
}
