**TODO**
Open work for Linux and Windows. macOS is deferred (see the end). Checks
that need physical hardware are not tracked here.

**Release**
- Approve a stable release. The Go modules are classified in `docs/legal/RELEASE-COMPLIANCE.md`; what remains is a maintainer decision per release: prepare the record directory described there under "Enabling the release gate" (artifact hashes, `LEGAL_APPROVED`) and set the repository variable `RELEASE_COMPLIANCE_RECORD_PATH`.
- Configure Windows Authenticode signing. The workflow step exists; it needs a code-signing certificate in the secrets `WINDOWS_CERTIFICATE_PFX_BASE64` and `WINDOWS_CERTIFICATE_PASSWORD`, then the variable `WINDOWS_PRODUCTION_READY` set to `true`.

**Deferred: macOS**
- Privileged helper (XPC, SMAppService, signing, notarization): Phases 5–7 in `docs/architecture/MACOS-CONVERGENCE.md`.
