# Release compliance record

This record is evaluated against the actual candidate payload, not merely the
source repository. `packaging/legal/verify-release.sh` is the executable gate.

| Component | Version/artifact | License classification | GPL-3.0 compatibility | Obligations/status |
|---|---|---|---|---|
| GoFlasher | candidate commit | GPL-3.0 | n/a | Include GPL text and Corresponding Source |
| wimlib/libwim | 1.14.5, unmodified, statically linked into the GUI executable; approved `libwim.a` hashes in `docs/legal/wimlib-1.14.5/artifact.sha256` (windows-amd64, linux-amd64, macos-amd64, macos-arm64) | dual GPL-3.0-or-later / LGPL-2.1-or-later, used under LGPL-2.1-or-later; MIT-licensed files inside | compatible | Approved 2026-10-18 (`docs/legal/wimlib-1.14.5/LEGAL_APPROVED`); packages ship the record and license texts, releases attach the source archive |
| native transitive dependencies of libwim | operating system libraries only (`docs/legal/wimlib-1.14.5/dependencies.txt`); ntfs-3g and FUSE disabled | system libraries, not distributed | compatible (system library exception) | None bundled |
| UEFI component | none permitted | not evaluated | not evaluated | Non-MVP; payload prohibited by gate |
| Compiled Go modules and Go itself | versions in `go.mod`; see "Compiled Go modules" below | permissive licenses only, plus the bundled material listed there | compatible | Every text is embedded in the executable and shown under Settings |

## Compiled Go modules

Classified on 2026-12-22 from the license files each module ships, for the module
versions in `go.mod`. The list is the union of `go list -deps` with the
`fyne,wimlib` tags for Linux, macOS, and Windows; modules in `go.mod` that no
platform compiles are left out. All platforms compile a module unless noted.

`internal/legal/gen` collects the license texts, including nested ones, from the
modules actually compiled, and CI fails when the embedded copies are stale.
**Classify any module that a dependency update adds, and check the license diff
of any that it changes, before approving a release.**

| Module | Version | License |
|---|---|---|
| `fyne.io/fyne/v2` | v2.8.4 | BSD-3-Clause |
| `fyne.io/systray` | v1.12.3-0.20260810170012-af4e8e793ec4 | Apache-2.0 |
| `github.com/BurntSushi/toml` | v1.6.0 | MIT |
| `github.com/FyshOS/fancyfs` | v0.0.2 | BSD-3-Clause |
| `github.com/anthonynsimon/bild` | v0.17.1 | MIT |
| `github.com/clipperhouse/uax29/v2` | v2.7.0 | MIT |
| `github.com/ebitengine/purego` (macOS only) | v0.11.3 | Apache-2.0, with Go-derived BSD-3-Clause portions |
| `github.com/fsnotify/fsnotify` | v1.10.1 | BSD-3-Clause |
| `github.com/fyne-io/image` | v0.1.1 | BSD-3-Clause |
| `github.com/fyne-io/oksvg` | v0.2.1-0.20260918172519-a9af55fa95d9 | BSD-3-Clause |
| `github.com/go-gl/gl` | v0.0.0-20260331235117-4566fea9a276 | MIT |
| `github.com/go-gl/glfw/v3.4/glfw` | v0.1.0-pre.2 | BSD-3-Clause |
| `github.com/go-text/render` | v0.2.1 | Unlicense OR BSD-3-Clause |
| `github.com/go-text/typesetting` | v0.3.5 | Unlicense OR BSD-3-Clause |
| `github.com/godbus/dbus/v5` | v5.2.4 | BSD-2-Clause |
| `github.com/jeandeaual/go-locale` | v0.0.0-20250612000132-0ef82f21eade | MIT |
| `github.com/jsummers/gobmp` | v0.0.0-20230614200233-a9de23ed2e25 | MIT |
| `github.com/mattn/go-runewidth` | v0.0.32 | MIT |
| `github.com/nfnt/resize` | v0.0.0-20180221191011-83c6a9932646 | ISC |
| `github.com/nicksnyder/go-i18n/v2` | v2.7.0 | MIT |
| `github.com/rymdport/portal` (Linux only) | v0.4.2 | Apache-2.0 |
| `github.com/srwiley/oksvg` | v0.0.0-20261208180523-8676191e0c1f | BSD-3-Clause |
| `github.com/srwiley/rasterx` | v0.0.0-20261128054241-78f2104be592 | BSD-3-Clause |
| `github.com/ulikunitz/xz` | v0.5.18 | BSD-3-Clause |
| `github.com/yuin/goldmark` | v1.8.7 | MIT |
| `golang.org/x/image` | v0.49.0 | BSD-3-Clause |
| `golang.org/x/net` | v0.65.0 | BSD-3-Clause |
| `golang.org/x/sys` | v0.51.0 | BSD-3-Clause |
| `golang.org/x/text` | v0.45.0 | BSD-3-Clause |
| Go standard library and runtime | toolchain version in `go.mod` | BSD-3-Clause |

All of these licenses are GPL-3.0 compatible. MIT, BSD, ISC, and zlib/libpng texts
require only that the notice is kept. Apache-2.0 is compatible with version 3 of
the GPL (not version 2), and none of the Apache-2.0 modules ships a `NOTICE` file.
The SIL OFL covers the fonts as separate works embedded unmodified. The Wine
headers are LGPL-2.1-or-later, which permits use under GPL-3.0.

Material inside modules that has terms of its own:

| Module | Material | License |
|---|---|---|
| `fyne.io/fyne/v2` | Noto Sans, Inter Symbols | SIL OFL 1.1 |
| `fyne.io/fyne/v2` | DejaVu Sans Mono for Powerline | Bitstream Vera and Arev terms |
| `fyne.io/fyne/v2` | EmojiOne Color; excluded from releases by the `no_emoji` tag | MIT |
| `github.com/fyne-io/image` | ICO reader; ICO writer | Apache-2.0; BSD-3-Clause |
| `github.com/go-gl/glfw/v3.4/glfw` | GLFW C library | Zlib |
| `github.com/go-gl/glfw/v3.4/glfw` | glad loader and Wayland protocol code | MIT; Apache-2.0 (Vulkan header) |
| `github.com/go-gl/glfw/v3.4/glfw` | `dinput.h`, `xinput.h` from Wine (Windows only) | LGPL-2.1-or-later |
| `github.com/go-text/typesetting` | HarfBuzz port | MIT |

## Enabling the release gate

The classification above is not an approval. For a stable release, a maintainer
prepares a record directory for the exact candidate with the files
`verify-release.sh` requires: `component-inventory.txt`,
`dependency-inventory.txt`, `source-hashes.txt`, `artifact-hashes.txt`,
`corresponding-source.txt`, `package-notice-audit.txt`, and `LEGAL_APPROVED`,
which contains the line `APPROVED` only once that review is done. Setting the
repository variable `RELEASE_COMPLIANCE_RECORD_PATH` to its path then makes every
release job enforce the record.

## Provenance and source availability

- Go module versions and sums: `go.mod` and `go.sum`.
- GoFlasher build scripts: repository `packaging/` and workflows.
- wimlib recipe: `packaging/wimlib/BUILD.lock` and `build.sh`.
- wimlib compliance record (`WIMLIB_COMPLIANCE_RECORD_PATH`):
  `docs/legal/wimlib-1.14.5` — source and `libwim.a` SHA-256, build metadata,
  dependency report, license inventory and texts, Corresponding Source and
  relinking instructions, and approval. An installer-capable package may ship
  only with a `libwim.a` hash listed there.

A raw-writer package may
ship only after the final-payload gate confirms that its executable does not
link wimlib, that it contains no shared libwim or UEFI component, includes the notices/licenses for every component it contains,
and consumes a separately reviewed release-compliance record. No legal advice
or final legal conclusion is asserted here.
