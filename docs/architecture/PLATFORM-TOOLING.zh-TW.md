# 各平台使用的工具

[English](PLATFORM-TOOLING.md)

製作媒體時不呼叫外部指令（`mkfs`、`diskutil`、`format.com`、`wimlib-imagex`
等），不掛載目標碟，直接寫 raw device。GUI 不提權（Windows 除外），
裝置路徑每次操作前都重新驗證身分。

## 共用（純 Go）

- 解壓：`compress/gzip`、`ulikunitz/xz`，串流處理，不落地暫存檔。
- ISO：`internal/installer/iso` 自己解析 ISO 9660 / UDF，不用掛載。
- GPT、FAT32：`internal/gpt`、`internal/fat32` 直接寫到磁碟，不需要 dosfstools。
- WIM 切割：靜態連結 wimlib 1.14.5。FAT32 單檔上限 4 GiB，`install.wim`
  通常更大。切割不會重新壓縮，但需要暫存空間。關掉了 ntfs-3g 和 FUSE。

不用 NTFS + UEFI:NTFS：Linux 要靠 ntfs-3g、macOS 不能寫 NTFS，而且
UEFI:NTFS 是 3rd-party CA 簽章，部分機器開著 Secure Boot 會開不了機。
FAT32 可以直接跑微軟簽章的 `bootx64.efi`。

## Linux

| 用途 | 工具 |
|---|---|
| 提權 | `pkexec` + polkit 啟動 `goflasher-helper`，透過 stdin/stdout 溝通 |
| 列舉 | `/sys/class/block`、`/run/udev/data` |
| 檢查使用中 | `/proc/self/mountinfo`、`/proc/swaps` |
| 卸載、斷電、熱插拔 | UDisks2（D-Bus） |
| 獨占 | `open(O_EXCL)` |
| 清快取 | `fsync` + `BLKFLSBUF` |
| 選檔 | Fyne 內建選擇器 |

用 UDisks2 卸載，才不會跟檔案管理員的自動掛載互搶。

## Windows

| 用途 | 工具 |
|---|---|
| 提權 | manifest `requireAdministrator` |
| 列舉 | SetupAPI、`IOCTL_STORAGE_*`、cfgmgr32 |
| 找磁碟區 | `FindFirstVolumeW` + `IOCTL_VOLUME_GET_VOLUME_DISK_EXTENTS` |
| 卸載 | `FSCTL_LOCK_VOLUME`，寫完才放 |
| 寫入 | `\\.\PhysicalDriveN` + `internal/blockio`（只支援 512 byte sector） |
| 清快取 | `FlushFileBuffers` |
| 退出 | `CM_Request_Device_EjectW` |
| 熱插拔 | `CM_Register_Notification` |
| 選檔 | `GetOpenFileNameW` |

開 PhysicalDrive 需要系統管理員，所以整個程式提權。

## macOS

安裝程式製作器目前只供開發用，公開版只有 raw writer，見
`MACOS-CONVERGENCE.zh-TW.md`。

| 用途 | 工具 |
|---|---|
| 呼叫系統框架 | `purego`（不需要 cgo） |
| 列舉、熱插拔、卸載、退出 | DiskArbitration |
| 身分 | IOKit `RegistryEntryID` |
| 寫入 | `/dev/rdiskN`，`O_EXLOCK` |
| 提權（規劃中） | `SMAppService` + XPC helper |
| 選檔 | `NSOpenPanel` |

`/dev/diskN` 會被重複使用，所以身分改用 `RegistryEntryID` 判斷。
