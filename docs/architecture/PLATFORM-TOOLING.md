# Platform tooling

[繁體中文](PLATFORM-TOOLING.zh-TW.md)

No external commands run while building media (`mkfs`, `diskutil`,
`format.com`, `wimlib-imagex` and so on). The target is never mounted; the raw
device is written directly. The GUI is not elevated (except on Windows), and
the device's identity is re-checked before every operation.

## Shared (pure Go)

- Decompression: `compress/gzip`, `ulikunitz/xz`, streamed with no temporary file.
- ISO: `internal/installer/iso` parses ISO 9660 / UDF without mounting.
- GPT, FAT32: `internal/gpt` and `internal/fat32` write to the disk directly; no dosfstools.
- WIM splitting: wimlib 1.14.5, statically linked. FAT32 caps a file at 4 GiB
  and `install.wim` is usually larger. Splitting does not recompress but needs
  temporary space. ntfs-3g and FUSE are disabled.

Why not NTFS + UEFI:NTFS: Linux would need ntfs-3g, macOS cannot write NTFS,
and UEFI:NTFS is signed under the 3rd-party CA, so some machines will not boot
it with Secure Boot on. FAT32 runs Microsoft's signed `bootx64.efi` directly.

## Linux

| Purpose | Tool |
|---|---|
| Privilege | `pkexec` + polkit start `goflasher-helper`; talks over stdin/stdout |
| Enumeration | `/sys/class/block`, `/run/udev/data` |
| In-use checks | `/proc/self/mountinfo`, `/proc/swaps` |
| Unmount, power off, hotplug | UDisks2 (D-Bus) |
| Exclusive access | `open(O_EXCL)` |
| Flush | `fsync` + `BLKFLSBUF` |
| File picker | Fyne's built-in chooser |

Unmounting through UDisks2 avoids racing the file manager's automounter.

## Windows

| Purpose | Tool |
|---|---|
| Privilege | manifest `requireAdministrator` |
| Enumeration | SetupAPI, `IOCTL_STORAGE_*`, cfgmgr32 |
| Volumes on the disk | `FindFirstVolumeW` + `IOCTL_VOLUME_GET_VOLUME_DISK_EXTENTS` |
| Unmount | `FSCTL_LOCK_VOLUME`, held until the write ends |
| Write | `\\.\PhysicalDriveN` + `internal/blockio` (512-byte sectors only) |
| Flush | `FlushFileBuffers` |
| Eject | `CM_Request_Device_EjectW` |
| Hotplug | `CM_Register_Notification` |
| File picker | `GetOpenFileNameW` |

Opening a PhysicalDrive requires Administrator, so the whole program is elevated.

## macOS

The installer builder is development-only; public builds are raw-writer-only.
See `MACOS-CONVERGENCE.md`.

| Purpose | Tool |
|---|---|
| System frameworks | `purego` (no cgo) |
| Enumeration, hotplug, unmount, eject | DiskArbitration |
| Identity | IOKit `RegistryEntryID` |
| Write | `/dev/rdiskN` with `O_EXLOCK` |
| Privilege (planned) | `SMAppService` + XPC helper |
| File picker | `NSOpenPanel` |

`/dev/diskN` gets reused, so identity is based on `RegistryEntryID`.
