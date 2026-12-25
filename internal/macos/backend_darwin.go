//go:build darwin

// Package macos is the migration writer implementation. Platform discovery,
// identity, refresh, unmount and eject policy is owned exclusively by disk.Manager.
package macos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/goflasher/goflasher/internal/blockio"
	"github.com/goflasher/goflasher/internal/device"
	"github.com/goflasher/goflasher/internal/disk"
	"github.com/goflasher/goflasher/internal/fat32"
	"github.com/goflasher/goflasher/internal/progress"
)

var (
	ErrUnsupportedDevice = disk.ErrNotRemovable
	ErrSystemDisk        = disk.ErrSystemDisk
	ErrDeviceChanged     = disk.ErrChanged
	ErrUnmountFailed     = disk.ErrUnmountFailed
	// ErrUnsupportedSectorSize reports a raw disk whose logical sector size
	// the installer builder cannot lay out.
	ErrUnsupportedSectorSize = errors.New("unsupported logical sector size")
)

const formatTimeout = 10 * time.Minute

type formatTarget interface {
	fat32.Device
	io.Closer
	Fd() uintptr
}
type backend struct {
	manager    disk.Manager
	openRaw    func(string, int) (*os.File, error)
	openFormat func(string) (formatTarget, error)
	fstat      func(int, *syscall.Stat_t) error
	stat       func(string, *syscall.Stat_t) error
	blockSize  func(uintptr) (uint32, error)
}

var (
	_ device.Backend                 = (*backend)(nil)
	_ device.WindowsInstallerBackend = (*backend)(nil)
	_ device.HotplugBackend          = (*backend)(nil)
)

func NewBackend() *backend { return NewBackendWithManager(disk.NewManager()) }
func NewBackendWithManager(manager disk.Manager) *backend {
	return &backend{manager: manager}
}

// exclusiveLockFlags requests a non-blocking advisory exclusive open lock for
// writes. O_EXLOCK coordinates with DiskArbitration and Apple's own disk tools
// (newfs, diskutil, hdiutil) so they do not auto-mount or write metadata to the
// just-unmounted device mid-operation; O_NONBLOCK makes the open fail fast with
// EAGAIN instead of blocking (os.OpenFile ignores context, so a blocking open
// would defeat formatTimeout), which we surface as ErrDeviceBusy. The lock is
// advisory — it coordinates with cooperating openers, it is NOT a security
// boundary. The authoritative post-open check remains validateOpenedDisk.
const exclusiveLockFlags = syscall.O_EXLOCK | syscall.O_NONBLOCK

// ErrDeviceBusy reports that the raw device could not be opened exclusively
// because another process holds it.
var ErrDeviceBusy = errors.New("device is busy")

func openLocked(path string, flag int) (*os.File, error) {
	f, err := os.OpenFile(path, flag, 0)
	if err != nil && errors.Is(err, syscall.EAGAIN) {
		return nil, fmt.Errorf("%w: %w", ErrDeviceBusy, err)
	}
	return f, err
}

func deviceFromDisk(d disk.Disk) device.Device {
	n, _ := wholeDiskNumber(strings.TrimPrefix(d.Device, "/dev/r"))
	return device.Device{ID: d.ID, Path: d.Device, Vendor: d.Vendor, Model: d.Model, Serial: d.Serial, Transport: d.Bus, SysfsPath: d.RegistryPath, Major: n, Size: d.Size, IsCardReader: d.Ejectable, Mounted: d.Mounted, IsSystemDisk: d.System, IsAllowed: d.Removable && d.External && !d.System && d.Bus == "usb" && d.Size > 0 && d.RegistryID != "", MountPoints: append([]string(nil), d.MountPoints...), PartitionCount: len(d.MountPoints)}
}
func (b *backend) ListAllowedDevices(ctx context.Context) ([]device.Device, device.ScanReport, error) {
	all, skipped, err := b.manager.List(ctx)
	if err != nil {
		return nil, device.ScanReport{}, err
	}
	out := make([]device.Device, 0, len(all))
	for _, d := range all {
		v := deviceFromDisk(d)
		if v.IsAllowed {
			out = append(out, v)
		}
	}
	return out, device.ScanReport{Skipped: skipped}, nil
}
func (b *backend) RefreshDevice(ctx context.Context, id string) (device.Device, error) {
	d, err := b.manager.Refresh(ctx, id)
	if err != nil {
		return device.Device{}, err
	}
	v := deviceFromDisk(d)
	if !v.IsAllowed {
		return device.Device{}, ErrUnsupportedDevice
	}
	return v, nil
}
func (b *backend) diskSnapshot(ctx context.Context, selected device.Device) (disk.Disk, error) {
	d, err := b.manager.Refresh(ctx, selected.ID)
	if err != nil {
		return disk.Disk{}, fmt.Errorf("%w: %w", ErrDeviceChanged, err)
	}
	fresh := deviceFromDisk(d)
	if !fresh.IsAllowed {
		return disk.Disk{}, ErrUnsupportedDevice
	}
	if !device.SameIdentity(selected, fresh) {
		return disk.Disk{}, ErrDeviceChanged
	}
	if selected.Size != fresh.Size {
		return disk.Disk{}, ErrDeviceChanged
	}
	if selected.Model != fresh.Model {
		return disk.Disk{}, ErrDeviceChanged
	}
	return d, nil
}

// WatchDevices follows Disk Arbitration through the disk manager, which owns
// every native handle. A manager that cannot watch reports disk.ErrUnsupported.
func (b *backend) WatchDevices(ctx context.Context, changed func()) error {
	w, ok := b.manager.(disk.Watcher)
	if !ok {
		return fmt.Errorf("watch devices: %w", disk.ErrUnsupported)
	}
	return w.Watch(ctx, changed)
}
func (b *backend) Unmount(ctx context.Context, selected device.Device) error {
	d, err := b.diskSnapshot(ctx, selected)
	if err != nil {
		return err
	}
	return b.manager.Unmount(ctx, d)
}
func (b *backend) open(ctx context.Context, selected device.Device, flag int) (*os.File, error) {
	d, err := b.diskSnapshot(ctx, selected)
	if err != nil {
		return nil, err
	}
	if d.Mounted {
		return nil, ErrUnmountFailed
	}
	opener := b.openRaw
	if opener == nil {
		// Only writers need exclusivity; read-back opens must not contend with
		// the preceding write or format on the same device.
		if flag&syscall.O_ACCMODE != os.O_RDONLY {
			flag |= exclusiveLockFlags
		}
		opener = openLocked
	}
	f, err := opener(d.Device, flag|syscall.O_CLOEXEC)
	if err != nil {
		return nil, err
	}
	if err := b.validateOpenedDisk(ctx, d, f.Fd()); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// validateOpenedDisk ties the refreshed IOKit identity to the kernel object
// referenced by fd. Raw Darwin disk nodes are character devices; matching the
// fd's rdev to the freshly authorized BSD node prevents path replacement with
// a different device number between refresh and open.
func (b *backend) validateOpenedDisk(ctx context.Context, authorized disk.Disk, fd uintptr) error {
	opened, err := b.openedDiskStat(fd)
	if err != nil {
		return ErrDeviceChanged
	}
	fresh, err := b.refreshedAuthorizedDisk(ctx, authorized)
	if err != nil {
		return ErrDeviceChanged
	}
	if !b.matchesDeviceNode(fresh.Device, opened.Rdev) {
		return ErrDeviceChanged
	}
	return nil
}

func (b *backend) openedDiskStat(fd uintptr) (syscall.Stat_t, error) {
	fstat := b.fstat
	if fstat == nil {
		fstat = syscall.Fstat
	}
	var opened syscall.Stat_t
	if err := fstat(int(fd), &opened); err != nil {
		return syscall.Stat_t{}, err
	}
	if opened.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return syscall.Stat_t{}, ErrDeviceChanged
	}
	return opened, nil
}

func (b *backend) refreshedAuthorizedDisk(ctx context.Context, authorized disk.Disk) (disk.Disk, error) {
	fresh, err := b.manager.Refresh(ctx, authorized.ID)
	if err != nil {
		return disk.Disk{}, err
	}
	if fresh.Mounted {
		return disk.Disk{}, ErrDeviceChanged
	}
	if !deviceFromDisk(fresh).IsAllowed {
		return disk.Disk{}, ErrDeviceChanged
	}
	if !disk.SameIdentity(authorized, fresh) {
		return disk.Disk{}, ErrDeviceChanged
	}
	return fresh, nil
}

func (b *backend) matchesDeviceNode(path string, rdev int32) bool {
	stat := b.stat
	if stat == nil {
		stat = syscall.Stat
	}
	var node syscall.Stat_t
	if err := stat(path, &node); err != nil {
		return false
	}
	if node.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return false
	}
	return node.Rdev == rdev
}
func (b *backend) OpenWriter(ctx context.Context, d device.Device) (io.WriteCloser, error) {
	return b.open(ctx, d, os.O_WRONLY)
}
func (b *backend) OpenReader(ctx context.Context, d device.Device) (io.ReadCloser, error) {
	return b.open(ctx, d, os.O_RDONLY)
}

// OpenInstallerTarget opens the same identity-bound, exclusively locked raw
// descriptor used by the ordinary writer. The installer executor subsequently
// narrows this whole-device session with gpt.NewPartitionWriterAt; no mounted
// filesystem or command-line formatting tool participates in the build.
func (b *backend) OpenInstallerTarget(ctx context.Context, d device.Device) (device.InstallerTarget, error) {
	return b.openInstallerSession(ctx, d, os.O_RDWR)
}

// OpenInstallerReader re-runs Disk Arbitration/IOKit identity validation and
// opens an independent descriptor for semantic read-back verification.
func (b *backend) OpenInstallerReader(ctx context.Context, d device.Device) (device.InstallerReader, error) {
	return b.openInstallerSession(ctx, d, os.O_RDONLY)
}

// dkiocGetBlockSize is DKIOCGETBLOCKSIZE, _IOR('d', 24, uint32_t) in
// <sys/disk.h>: the logical sector size of a disk device.
const dkiocGetBlockSize = 0x40046418

// installerSession is a raw disk descriptor narrowed for the installer
// builder. /dev/rdisk* accepts only whole-sector requests at sector-aligned
// offsets, while the FAT32 builder and verifier address individual bytes, so
// all I/O passes through a read-modify-write adapter bounded by the validated
// disk size.
type installerSession struct {
	*blockio.Aligned
	file *os.File
}

func (s *installerSession) Sync() error  { return s.file.Sync() }
func (s *installerSession) Close() error { return s.file.Close() }

func (b *backend) openInstallerSession(ctx context.Context, d device.Device, flag int) (*installerSession, error) {
	f, err := b.open(ctx, d, flag)
	if err != nil {
		return nil, err
	}
	session, err := b.newInstallerSession(f, d.Size)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return session, nil
}

func (b *backend) newInstallerSession(f *os.File, size uint64) (*installerSession, error) {
	if err := b.requireLayoutSector(f.Fd()); err != nil {
		return nil, err
	}
	disk, err := blockio.NewAligned(f, fat32.LogicalSectorSize, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedSectorSize, err)
	}
	return &installerSession{Aligned: disk, file: f}, nil
}

// requireLayoutSector fails closed unless the opened disk reports the only
// logical sector size the FAT32 and GPT layouts are computed for.
func (b *backend) requireLayoutSector(fd uintptr) error {
	blockSize := b.blockSize
	if blockSize == nil {
		blockSize = deviceBlockSize
	}
	sector, err := blockSize(fd)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupportedSectorSize, err)
	}
	if sector != fat32.LogicalSectorSize {
		return fmt.Errorf("%w: %d bytes", ErrUnsupportedSectorSize, sector)
	}
	return nil
}

// deviceBlockSize asks the disk driver behind fd for its logical sector size.
func deviceBlockSize(fd uintptr) (uint32, error) {
	var size uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, dkiocGetBlockSize, uintptr(unsafe.Pointer(&size))); errno != 0 {
		return 0, fmt.Errorf("DKIOCGETBLOCKSIZE: %w", errno)
	}
	return size, nil
}
func (b *backend) Flush(ctx context.Context, d device.Device) error {
	f, err := b.open(ctx, d, os.O_WRONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func (b *backend) Eject(ctx context.Context, selected device.Device) error {
	d, err := b.diskSnapshot(ctx, selected)
	if err != nil {
		return err
	}
	return b.manager.Eject(ctx, d)
}
func (b *backend) FormatFAT32(ctx context.Context, selected device.Device, label string, updates chan<- progress.Update) error {
	ctx, cancel := context.WithTimeout(ctx, formatTimeout)
	defer cancel()

	label, err := formatLabel(label)
	if err != nil {
		return err
	}
	d, target, err := b.prepareFormat(ctx, selected)
	if err != nil {
		return err
	}
	defer target.Close()

	req := fat32.Request{Device: target, Size: d.Size, Label: label, Progress: formatProgress(ctx, updates)}
	if err = fat32.Format(ctx, req); err != nil {
		return fmt.Errorf("format FAT32: %w", err)
	}
	return nil
}

func formatProgress(ctx context.Context, updates chan<- progress.Update) func(uint64) {
	return func(percent uint64) {
		if updates == nil {
			return
		}
		select {
		case updates <- progress.Update{Stage: progress.StageFormatting, BytesProcessed: percent, TotalBytes: 100}:
		case <-ctx.Done():
		default:
		}
	}
}

func formatLabel(label string) (string, error) {
	if label == "" {
		label = "GOFLASHER"
	}
	if !fat32.ValidLabel(label) {
		return "", errors.New("format FAT32: invalid volume label")
	}
	return label, nil
}

// prepareFormat unmounts the selected disk and opens it for formatting. The
// caller closes the returned target.
func (b *backend) prepareFormat(ctx context.Context, selected device.Device) (disk.Disk, formatTarget, error) {
	d, err := b.unmountForFormat(ctx, selected)
	if err != nil {
		return disk.Disk{}, nil, err
	}
	target, err := b.openFormatTarget(ctx, d)
	if err != nil {
		return disk.Disk{}, nil, fmt.Errorf("format FAT32: %w", err)
	}
	return d, target, nil
}

// unmountForFormat unmounts the selected disk and returns a snapshot taken
// afterwards, so the open that follows is authorized against current state.
func (b *backend) unmountForFormat(ctx context.Context, selected device.Device) (disk.Disk, error) {
	if err := b.Unmount(ctx, selected); err != nil {
		return disk.Disk{}, err
	}
	d, err := b.diskSnapshot(ctx, selected)
	if err != nil {
		return disk.Disk{}, err
	}
	if d.Mounted {
		return disk.Disk{}, ErrUnmountFailed
	}
	return d, nil
}

// openFormatTarget opens d exclusively and closes it again unless the opened
// descriptor is still the authorized disk with a supported sector size.
func (b *backend) openFormatTarget(ctx context.Context, d disk.Disk) (formatTarget, error) {
	opener := b.openFormat
	if opener == nil {
		opener = openLockedFormat
	}
	target, err := opener(d.Device)
	if err != nil {
		return nil, err
	}
	if err := b.validateFormatTarget(ctx, d, target.Fd()); err != nil {
		_ = target.Close()
		return nil, err
	}
	return target, nil
}

func openLockedFormat(path string) (formatTarget, error) {
	return openLocked(path, os.O_RDWR|syscall.O_CLOEXEC|exclusiveLockFlags)
}

func (b *backend) validateFormatTarget(ctx context.Context, d disk.Disk, fd uintptr) error {
	if err := b.validateOpenedDisk(ctx, d, fd); err != nil {
		return err
	}
	return b.requireLayoutSector(fd)
}

func wholeDiskNumber(identifier string) (uint32, bool) {
	digits := strings.TrimPrefix(identifier, "disk")
	if digits == identifier || digits == "" {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, 32)
	return uint32(n), err == nil
}
