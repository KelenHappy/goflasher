//go:build darwin

package macos

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/goflasher/goflasher/internal/blockio"
	"github.com/goflasher/goflasher/internal/device"
	"github.com/goflasher/goflasher/internal/disk"
	"github.com/goflasher/goflasher/internal/fat32"
)

type fakeManager struct {
	current          disk.Disk
	skipped          int
	unmounts, ejects int
}

func TestRawOpenBindsFDToAuthorizedDarwinDisk(t *testing.T) {
	for _, tc := range []struct {
		name       string
		openedRdev int32
		mutate     func(*fakeManager)
		ok         bool
	}{
		{name: "normal", openedRdev: 7, ok: true},
		{name: "rdisk node reused", openedRdev: 8},
		{name: "registry identity changed", openedRdev: 7, mutate: func(m *fakeManager) { m.current.RegistryID = "replacement" }},
		{name: "selected disk disappeared", openedRdev: 7, mutate: func(m *fakeManager) { m.current = disk.Disk{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &fakeManager{current: safeDisk()}
			m.current.Mounted = false
			m.current.MountPoints = nil
			selected := deviceFromDisk(m.current)
			b := NewBackendWithManager(m)
			path := filepath.Join(t.TempDir(), "raw")
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			raw, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			b.openRaw = func(string, int) (*os.File, error) {
				if tc.mutate != nil {
					tc.mutate(m)
				}
				return raw, nil
			}
			b.fstat = func(_ int, st *syscall.Stat_t) error {
				st.Mode, st.Rdev = syscall.S_IFCHR, tc.openedRdev
				return nil
			}
			b.stat = func(_ string, st *syscall.Stat_t) error {
				st.Mode, st.Rdev = syscall.S_IFCHR, 7
				return nil
			}
			f, err := b.OpenWriter(context.Background(), selected)
			if f != nil {
				_ = f.Close()
			}
			if (err == nil) != tc.ok {
				t.Fatalf("open error = %v, want success %t", err, tc.ok)
			}
		})
	}
}

func (f *fakeManager) List(context.Context) ([]disk.Disk, int, error) {
	if f.current.ID == "" {
		return nil, f.skipped, nil
	}
	return []disk.Disk{f.current}, f.skipped, nil
}
func (f *fakeManager) Refresh(_ context.Context, id string) (disk.Disk, error) {
	if id != f.current.ID || id == "" {
		return disk.Disk{}, disk.ErrNotFound
	}
	return f.current, nil
}
func (f *fakeManager) Unmount(context.Context, disk.Disk) error {
	f.unmounts++
	f.current.Mounted = false
	f.current.MountPoints = nil
	return nil
}
func (f *fakeManager) Eject(context.Context, disk.Disk) error {
	f.ejects++
	f.current = disk.Disk{}
	return nil
}
func safeDisk() disk.Disk {
	return disk.Disk{ID: "darwin-registry:abc", Device: "/dev/rdisk7", Vendor: "V", Model: "M", Serial: "S", Bus: "usb", Size: 1024, Removable: true, External: true, Ejectable: true, Mounted: true, MountPoints: []string{"/Volumes/X"}, RegistryID: "abc", RegistryPath: "IOService:/port/media"}
}
func TestBackendDelegatesPolicyToManager(t *testing.T) {
	m := &fakeManager{current: safeDisk()}
	b := NewBackendWithManager(m)
	list, _, err := b.ListAllowedDevices(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if err = b.Unmount(context.Background(), list[0]); err != nil || m.unmounts != 1 {
		t.Fatalf("unmount=%v count=%d", err, m.unmounts)
	}
	list[0].Mounted = false
	list[0].MountPoints = nil
	if err = b.Eject(context.Background(), list[0]); err != nil || m.ejects != 1 {
		t.Fatalf("eject=%v count=%d", err, m.ejects)
	}
}
func TestBackendRejectsDeviceNodeReuse(t *testing.T) {
	m := &fakeManager{current: safeDisk()}
	b := NewBackendWithManager(m)
	selected := deviceFromDisk(m.current)
	m.current.RegistryID = "replacement"
	m.current.ID = "darwin-registry:replacement"
	if _, err := b.diskSnapshot(context.Background(), selected); !errors.Is(err, ErrDeviceChanged) {
		t.Fatalf("error=%v", err)
	}
}
func TestOpenNeverUsesSelectedPath(t *testing.T) {
	m := &fakeManager{current: safeDisk()}
	m.current.Mounted = false
	b := NewBackendWithManager(m)
	selected := deviceFromDisk(m.current)
	selected.Path = "/dev/rdisk999"
	called := ""
	b.openRaw = func(path string, flag int) (*os.File, error) { called = path; return nil, os.ErrPermission }
	_, _ = b.OpenWriter(context.Background(), selected)
	if called != "" {
		t.Fatalf("selected path reached raw opener: %q", called)
	}
}

func TestInstallerSessionsReuseIdentityBoundRawOpen(t *testing.T) {
	b, selected, flags := installerSessionTestBackend(t)

	target, err := b.OpenInstallerTarget(context.Background(), selected)
	if err != nil {
		t.Fatal(err)
	}
	_ = target.Close()
	installerReader, err := b.OpenInstallerReader(context.Background(), selected)
	if err != nil {
		t.Fatal(err)
	}
	_ = installerReader.Close()
	requireAccessModes(t, *flags, os.O_RDWR, os.O_RDONLY)
}

func installerSessionTestBackend(t *testing.T) (*backend, device.Device, *[]int) {
	t.Helper()
	m := &fakeManager{current: safeDisk()}
	m.current.Mounted, m.current.MountPoints = false, nil
	b := NewBackendWithManager(m)
	selected := deviceFromDisk(m.current)
	path := filepath.Join(t.TempDir(), "raw")
	if err := os.WriteFile(path, make([]byte, 4096), 0600); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	var flags []int
	b.openRaw = func(openedPath string, flag int) (*os.File, error) {
		if openedPath != m.current.Device {
			t.Fatalf("opened %q, want refreshed %q", openedPath, m.current.Device)
		}
		flags = append(flags, flag)
		if flag&syscall.O_ACCMODE == os.O_RDONLY {
			return reader, nil
		}
		return writer, nil
	}
	b.fstat = func(_ int, st *syscall.Stat_t) error { st.Mode, st.Rdev = syscall.S_IFCHR, 7; return nil }
	b.stat = func(_ string, st *syscall.Stat_t) error { st.Mode, st.Rdev = syscall.S_IFCHR, 7; return nil }
	b.blockSize = func(uintptr) (uint32, error) { return fat32.LogicalSectorSize, nil }
	return b, selected, &flags
}

// The installer builder writes individual bytes, which /dev/rdisk* rejects
// unless whole sectors are addressed; the session must patch around them.
func TestInstallerTargetPreservesBytesAroundUnalignedWrite(t *testing.T) {
	b, selected, _ := installerSessionTestBackend(t)
	target, err := b.OpenInstallerTarget(context.Background(), selected)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if _, err := target.WriteAt([]byte("abc"), 510); err != nil {
		t.Fatal(err)
	}
	reader, err := b.OpenInstallerReader(context.Background(), selected)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	got := make([]byte, 5)
	if _, err := reader.ReadAt(got, 509); err != nil {
		t.Fatal(err)
	}
	if want := "\x00abc\x00"; string(got) != want {
		t.Fatalf("bytes 509..513 = %q, want %q", got, want)
	}
	if _, err := target.WriteAt([]byte("x"), int64(selected.Size)); !errors.Is(err, blockio.ErrOutOfRange) {
		t.Fatalf("write past the disk: %v, want %v", err, blockio.ErrOutOfRange)
	}
}

func TestInstallerSessionRejectsUnsupportedSectorSize(t *testing.T) {
	b, selected, _ := installerSessionTestBackend(t)
	b.blockSize = func(uintptr) (uint32, error) { return 4096, nil }
	if _, err := b.OpenInstallerTarget(context.Background(), selected); !errors.Is(err, ErrUnsupportedSectorSize) {
		t.Fatalf("4K-native disk: %v, want %v", err, ErrUnsupportedSectorSize)
	}
	b.blockSize = func(uintptr) (uint32, error) { return 0, syscall.ENOTTY }
	if _, err := b.OpenInstallerReader(context.Background(), selected); !errors.Is(err, ErrUnsupportedSectorSize) {
		t.Fatalf("geometry unavailable: %v, want %v", err, ErrUnsupportedSectorSize)
	}
}

func TestFormatRejectsUnsupportedSectorSizeBeforeWriting(t *testing.T) {
	for name, blockSize := range map[string]func(uintptr) (uint32, error){
		"4K-native disk":       func(uintptr) (uint32, error) { return 4096, nil },
		"geometry unavailable": func(uintptr) (uint32, error) { return 0, syscall.ENOTTY },
	} {
		b, selected, _ := installerSessionTestBackend(t)
		b.blockSize = blockSize
		path := filepath.Join(t.TempDir(), "format")
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		b.openFormat = func(string) (formatTarget, error) { return os.OpenFile(path, os.O_RDWR, 0) }
		if err := b.FormatFAT32(context.Background(), selected, "GOFLASHER", nil); !errors.Is(err, ErrUnsupportedSectorSize) {
			t.Errorf("%s: %v, want %v", name, err, ErrUnsupportedSectorSize)
		}
		if info, err := os.Stat(path); err != nil || info.Size() != 0 {
			t.Errorf("%s: the disk was written before it was refused", name)
		}
	}
}

func requireAccessModes(t *testing.T, flags []int, expected ...int) {
	t.Helper()
	if len(flags) != len(expected) {
		t.Fatalf("open flags=%#v, want access modes %#v", flags, expected)
	}
	for index, flag := range flags {
		if flag&syscall.O_ACCMODE != expected[index] {
			t.Fatalf("open flags=%#v, want access modes %#v", flags, expected)
		}
	}
}

// A disk whose registry identity cannot be read is never exposed, so the
// skipped count must survive the hop from disk.Manager to device.ScanReport.
func TestSkippedDisksReachScanReport(t *testing.T) {
	m := &fakeManager{current: safeDisk(), skipped: 3}
	b := NewBackendWithManager(m)
	_, report, err := b.ListAllowedDevices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Skipped != 3 {
		t.Fatalf("report.Skipped = %d, want 3", report.Skipped)
	}
}

func TestWatchDevicesNeedsWatchingManager(t *testing.T) {
	b := NewBackendWithManager(&fakeManager{current: safeDisk()})
	if err := b.WatchDevices(context.Background(), func() {}); !errors.Is(err, disk.ErrUnsupported) {
		t.Fatalf("WatchDevices = %v, want %v", err, disk.ErrUnsupported)
	}
}
