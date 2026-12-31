# 建置 GoFlasher

[English](BUILDING.md)

隔離的macOS native proof of concept及CI驗證邊界記錄於
[docs/MACOS-NATIVE-PHASE1.zh-TW.md](../architecture/MACOS-NATIVE-PHASE1.zh-TW.md)。

## 支援的建置目標

Raw-device backend與Fyne GUI可在Linux、Windows及macOS建置。Windows使用原生Win32 SetupAPI、Configuration Manager、volume control與storage IOCTL；raw access需以Administrator執行。macOS 使用 Disk Arbitration 與 IOKit 進行 discovery、identity、mount inspection、unmount/eject，並以 AppKit 選擇 image。

可重用的 `internal/disk` abstraction與writer backend分離；共用 `Manager` API不含native handle或平台constant，`disk.NewManager()`由build tag選擇。Linux使用sysfs、mountinfo、swap inspection及udisks2；Windows使用原生Win32 backend。macOS native manager完成後也必須維持相同介面。

## 需求

- `go.mod` 宣告的Go toolchain版本。
- Fyne需要的C compiler及Linux development libraries（僅為GUI build requirement）。
- Linux runtime需UDisks2 system service負責unmount與power-off；不呼叫 `udisksctl`。
- Linux受限raw-device操作需polkit/`pkexec`。
- Linux image chooser內建於Fyne，不需portal、D-Bus file chooser、`kdialog`或Zenity。

Ubuntu 24.04：

```sh
sudo apt update
sudo apt install gcc libgl1-mesa-dev xorg-dev libxkbcommon-dev libwayland-dev udisks2
```

## 可重複使用的Podman開發環境

`packaging/dev`提供一個開發映像，內容為CI與Linux release相同的Ubuntu 24.04套件、
`go.mod`指定的Go版本，以及用來cross-compile Windows GUI的MinGW-w64。主機只需安裝
Podman，不需C compiler。原始碼以bind mount掛入，Go module與build cache存放於具名
volume（`goflasher-gomod`、`goflasher-gocache`），因此第一次之後都會沿用；只有Go版本
或套件清單改變時才會重建映像。

```powershell
podman machine start                                   # 僅Windows/macOS，每次開機一次
.\packaging\dev\dev.ps1                                # check、race、gui及兩種build
.\packaging\dev\dev.ps1 gui                            # 只跑GUI測試
.\packaging\dev\dev.ps1 build-windows                  # 產生dist\GoFlasher.exe
.\packaging\dev\dev.ps1 run go test ./internal/image    # 任意command
.\packaging\dev\dev.ps1 release                        # push前預演CI與release
.\packaging\dev\dev.ps1 shell
```

Linux、macOS或Git Bash請改用`packaging/dev/dev.sh`，參數相同。Container不使用
`--privileged`也不掛入任何裝置，不能用來寫入USB。產出的執行檔未簽章且未連結wimlib
（無法建立Windows安裝媒體），僅供開發；正式artifact仍由release workflow產生。

`release`在原始碼的副本上執行CI quality job、Linux release job，以及Windows打包與驗證
步驟；指令由`packaging/dev/runworkflow`直接讀自workflow檔。另外會cross-compile連結
wimlib的Windows GUI，並編譯Windows與macOS測試。無法涵蓋：Git Bash本身、`mt.exe`、簽章、
核准的Windows `libwim.a`、在Windows/macOS上執行測試、macOS GUI與DMG。

## Native API與command dependency

| 主機 | 裝置管理 | 剩餘command | 狀態 |
|---|---|---|---|
| Linux | sysfs、procfs、`/run/udev/data`、UDisks2 system D-Bus | `pkexec`啟動受限helper | GUI及backend已啟用 |
| Windows | SetupAPI、cfgmgr32、`DeviceIoControl`、volume FSCTL、raw `\\.\PhysicalDriveN` | disk operation無CLI | 需Administrator |
| macOS | Disk Arbitration、IOKit、AppKit `NSOpenPanel` 與 migration raw writer | discovery/lifecycle/picker 無 command dependency | privileged raw-operation cutover 仍受 gate 限制 |

Go/Fyne/CGo toolchain是source build dependency，不是runtime dependency，也不應bundle進application。Gzip及XZ decoder為純Go並編譯進程式。Windows公開release executable必須完成Authenticode簽章；macOS app bundle必須code-sign及notarize。

Windows 明確採用單一 elevated GUI process：正式 executable 內含 UAC
`requireAdministrator` manifest，discovery、locking、raw I/O、格式化及退出都在同一
process 執行。Windows 不設 privileged helper、service 或跨程序 IPC，backend 也不會
執行 PowerShell 或其他 command interpreter。這是平台特定的權限模型，不會改動 Linux
既有的 polkit 與受限 helper 架構。

三平台CI只能證明source可編譯及隔離測試通過，不能證明真實硬體上的destructive access；release仍必須通過 `TESTING.zh-TW.md` 的實體媒體驗收。

### Windows主機installer builder邊界

在Windows上，installer builder與raw writer在同一個已提升權限的process中執行。
磁碟上所有volume皆已lock並dismount後，它會開啟已驗證身分的
`\\.\PhysicalDriveN` handle，自行寫入GPT與FAT32結構，再以另一個獨立handle
回讀並進行semantic verification。Raw disk handle只接受完整sector的請求，因此
builder與verifier的所有I/O都會經過`internal/blockio`，在已驗證的磁碟大小內以
read-modify-write補齊不完整的sector。Logical sector size不是512 bytes的磁碟會被
拒絕。建立媒體時不執行任何指令：超過FAT32單檔上限的`install.wim`由靜態連結的
wimlib在程式內分割（見下方「WIM分割」）。

### macOS Windows installer builder邊界

macOS installer builder目前只是**開發中的migration path**，不是production-ready
功能。它沿用Disk Arbitration/IOKit identity refresh、unmount/eject、exclusive且
identity-bound的raw descriptor，並只透過in-process、partition-bounded FAT32 view
寫入；建立媒體時不執行`diskutil`、`hdiutil`、`mount`、`mkfs.fat`或WIM CLI。
在authenticated helper/XPC接管destructive raw access並通過實體媒體gate以前，
公開release不得宣稱或啟用此builder。

可建立installer的app bundle會把固定版本的wimlib靜態連結進GUI執行檔（見下方
「WIM分割」），bundle裡不放任何libwim檔案。未帶`wimlib` build tag
編譯的GUI只保留raw writer，WIM preflight會fail closed。
Code signing本身不會啟用builder；公開macOS workflow只在獨立的
`MACOS_WINDOWS_BUILDER_READY`核准gate為true時才連結wimlib。在authenticated helper/XPC
與實體媒體驗收核准以前，signed release仍只提供raw writer。

## 從原始碼建置

先執行：

```sh
go test ./...
```

Linux GUI與helper：

```sh
go build -trimpath -tags fyne,no_emoji -o dist/goflasher ./cmd/usbwriter
go build -trimpath -o dist/goflasher-helper ./cmd/goflasher-helper
sudo install -m 0755 dist/goflasher-helper /usr/libexec/goflasher-helper
sudo install -m 0644 packaging/org.goflasher.usbwriter.policy \
  /usr/share/polkit-1/actions/org.goflasher.usbwriter.policy
```

開發時可執行 `go run -tags fyne ./cmd/usbwriter`；不要以root建置或執行Linux GUI。

### WIM分割

所有平台都以wimlib 1.14.5分割`install.wim`。GUI以`wimlib` build tag編譯時，
wimlib會透過cgo靜態連結進執行檔（`internal/wim/native/link_wimlib.go`），執行時
不載入任何libwim檔案。沒有這個tag時，`internal/wim/native`改編stub，installer
builder回報無法使用，因此`go test ./...`與一般開發建置都不需要wimlib。

建置設定固定在`packaging/wimlib/BUILD.lock`，只產生靜態的`libwim.a`，且可重現：
同一份lock重複建置會得到相同的SHA-256。Windows上`build.sh`在Git Bash執行，`PATH`上
需要WinLibs GCC 16.2.0 UCRT r2的`gcc`、`mingw32-make`與`pkg-config`（CI由
`.github/actions/setup-winlibs`安裝固定版本）；GUI也必須用同一個WinLibs `gcc`
建置，兩者才會共用UCRT C runtime。在固定的toolchain上建立可製作installer的GUI：

```sh
src=$(packaging/wimlib/fetch.sh /tmp/wimlib-src)
packaging/wimlib/build.sh "$src" /tmp/wimlib
CGO_CFLAGS=-I/tmp/wimlib/include CGO_LDFLAGS=-L/tmp/wimlib/lib \
  go build -trimpath -tags fyne,no_emoji,wimlib -o dist/goflasher ./cmd/usbwriter
```

Linux與Windows的release job一律這樣做；macOS job只在`MACOS_WINDOWS_BUILDER_READY`
為true時這樣做。Compliance record由repository variable
`WIMLIB_COMPLIANCE_RECORD_PATH`指定（checkout內的路徑，預設為`docs/legal/wimlib-1.14.5`）；`libwim.a`的SHA-256不在該紀錄的`artifact.sha256`中就拒絕連結，並把紀錄
安裝到應用程式旁。打包腳本以`packaging/legal/links-wimlib.sh`偵測執行檔是否連結
wimlib，沒有紀錄就拒絕打包（Windows portable ZIP放在`legal/wimlib-1.14.5`），release
也會附上wimlib原始碼archive。

Windows：

```bat
go test ./...
go build -trimpath -tags fyne,no_emoji -ldflags "-H=windowsgui" -o dist\goflasher.exe ./cmd/usbwriter
```

以Administrator執行 `dist\goflasher.exe`，讓Windows允許lock/dismount及raw open；backend仍會在destructive access前重新驗證identity。

## Windows portable distribution

**Windows distribution is portable-only.** Windows v1只支援amd64，並在GitHub
`windows-latest` runner建置。永久使用流程為：

```text
Download → Extract ZIP → Run GoFlasher.exe as Administrator
```

Windows不提供installer、service、background updater、registry setup、shell
extension、driver package或automatic update。使用者日後從官方GitHub Releases頁面
手動下載新版。Portable asset及checksum名稱為：

```text
GoFlasher-${VERSION}-windows-amd64.zip
GoFlasher-${VERSION}-windows-amd64.zip.sha256
```

Production ZIP包含已簽章的`GoFlasher.exe`、`README-Windows.txt`、英文與繁中第三方聲明，以及
存放編譯module未修改license的`licenses/`。ZIP不包含簽章certificate、簽章暫存檔、
build cache、source tree或debug symbol。

`packaging/windows/make-portable.go`的跨平台Go command從已建置的executable建立
portable layout與checksum。Release workflow嵌入UAC `requireAdministrator` manifest，以SHA-256及
RFC 3161 timestamp完成Authenticode簽章、驗證簽章，之後才建立ZIP。只有當GitHub Actions
repository variable `WINDOWS_PRODUCTION_READY`明確設為`true`時才會簽章；否則development
與alpha workflow會封裝未簽章的executable。啟用此variable前，maintainer需設定：

- `WINDOWS_CERTIFICATE_PFX_BASE64`：公開code-signing PFX的base64內容；
- `WINDOWS_CERTIFICATE_PASSWORD`：PFX密碼。

PFX只會存在runner temporary directory，並由shell `trap`在所有exit path刪除；不會
複製進portable directory或上傳。

### PowerShell usage audit

Application、Windows backend、portable packager、CI package validation及release/signing
workflow都不執行PowerShell。Portable packager是Go command；workflow使用Git Bash與
Windows SDK tools；source build範例使用Command Prompt；使用者以`certutil`驗證checksum。

目前只在hardware-test spec保留PowerShell command範例，供maintainer選擇性使用
`Get-Disk`、`Get-Partition`及`Get-Volume`蒐集Windows inventory證據。GoFlasher、package、
CI與release workflow都不會執行它們。改用資訊較不完整且已deprecated的inventory
command只會降低驗收證據品質，並不會消除product dependency，因為產品本來就沒有此
dependency。

macOS：

```sh
go test ./...
go build -trimpath -tags fyne,no_emoji -o dist/goflasher ./cmd/usbwriter
```

Darwin manager 透過 PureGo 載入 Disk Arbitration 與 IOKit；picker 使用 AppKit `NSOpenPanel`，兩者都沒有 command fallback。GUI 不得以 `sudo` 執行；authenticated helper/XPC cutover 完成前，raw-operation development 必須 fail closed。

## Debian package

需要 `dpkg-deb`：

```sh
packaging/make-deb.sh dist/goflasher 1.0.0 dist
sudo apt install ./dist/goflasher_1.0.0_amd64.deb
```

套件會安裝helper與polkit action。FAT32由受限helper內的共用formatter完成，不需要dosfstools，也不以root執行filesystem utility。GUI不可設為setuid，也不可用sudo執行。

## RPM package

```sh
packaging/make-rpm.sh dist/goflasher 1.0.0 dist
sudo dnf install ./dist/goflasher-1.0.0-1*.x86_64.rpm
```

RPM同樣把helper與polkit policy裝到固定位置，並宣告Fedora/RHEL相容distribution所需runtime dependency。

## Arch Linux package

Release workflow也產生x86-64 native pacman package：

```sh
packaging/make-arch.sh dist/goflasher 1.0.0 dist
sudo pacman -U ./dist/goflasher-1.0.0-1-x86_64.pkg.tar.zst
```

內容包含與Debian/RPM相同的GUI、root-owned helper、polkit policy、desktop metadata、
notice及dependency license。加入Arch package不會改變Linux privilege boundary。

## 第三方授權聲明

所有binary distribution都必須包含 `THIRD_PARTY_NOTICES.md`、`THIRD_PARTY_NOTICES.zh-TW.md` 及編譯dependency未修改的license檔案。詳細內容見兩份notice。

## Checksum

所有release artifact完成後才產生：

```sh
(cd dist && sha256sum *.deb *.rpm *.pkg.tar.zst > SHA256SUMS)
cd dist && sha256sum --check SHA256SUMS
```

## GitHub Actions release

`.github/workflows/release.yml`在符合`v*`的tag或manual dispatch執行：headless tests、Linux package與Windows amd64 portable ZIP（executable僅在啟用簽章後才有Authenticode簽章，見上方「Windows portable distribution」）、產生各平台checksum並上傳Actions artifact；`v*` tag build會把平台assets附加到同一個GitHub Release。Manual run只產生Actions artifact，不發布Release。

## Windows release boundary

GUI、Explorer chooser、native discovery、repeated identity check、volume lock/dismount、raw write、read-back、in-process FAT32、flush及safe eject已實作且不依賴PowerShell。Release workflow會產生amd64 portable ZIP與checksum，並在`WINDOWS_PRODUCTION_READY`為`true`時簽章；exact release candidate仍必須通過hardware-isolated acceptance。Windows支援的權限架構是上述單一elevated GUI process，不使用helper或service。

## macOS尚待完成

Native discovery、operation-lifetime identity、mount inspection、unmount/eject callback、post-operation refresh 與 AppKit picker 均不使用 `diskutil`、`plutil` 或 `osascript`。Release workflow 會建立分架構 DMG 並執行 signing、notarization、stapling、Gatekeeper 與 checksum；stable 仍由 authenticated XPC helper cutover 與 exact-RC hardware acceptance 阻擋。
