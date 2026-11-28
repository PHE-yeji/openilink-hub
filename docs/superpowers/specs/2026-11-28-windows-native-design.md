# Native Windows support

User objective: run the complete Hub natively on the user's Windows computer, without WSL, Docker, or a temporary dependency override. The reference machine is Windows 11 Pro for Workstations x64 (build 26300), Intel i7-11700K, PowerShell 7.6.9; Windows PowerShell 5.1 must also be supported by shipped scripts.

## Approach

Keep the existing Go/React application and embedded SQLite, with native CGO SILK audio. A repository-local, licensed copy of the pinned SILK module carries the minimal portable allocation fix. A compiled Windows package must run without Go, Node, a C compiler, or separately installed codec DLLs. Source builders need Go >=1.25, Node22+, pnpm10.32.1 and a supported native MinGW GCC/LLVM compiler; scripts must diagnose missing prerequisites without modifying system setup.

Using WSL/Docker would not satisfy native support. Disabling audio or relying on an external modfile would lose functionality or reproducibility. Updating to a released fixed SILK module is preferable when available; the authoritative tags currently end at v0.0.4, which is the affected version.

## Required behavior

- Native Windows amd64 builds use the checked-in go.mod, support SILK encode/decode and all ordinary application packages, and retain Linux/macOS compatibility.
- Default writable data lives in LOCALAPPDATA/openilink-hub on Windows, with a home-based AppData/Local fallback. Preserve existing old Windows .local/share/openilink-hub data when present. Provide OIH_DATA_DIR override. Explicit -db paths create their own parent directory, with spaces/Chinese names and drive paths working.
- Windows filesystem storage rejects rooted, drive-relative, UNC/device, alternate-stream and reserved-device keys, while nested relative media keys work.
- Console operation and Ctrl+C shutdown work. Windows background install/uninstall uses the native Service Control Manager with correct executable argument quoting, fixed explicit data/database paths, persistent logs, graceful stop and no shell interpolation. Installation must produce clear privilege errors, preserve user data, and never silently replace an existing service. Existing Linux/macOS service behavior is preserved.
- PowerShell 5.1+ build/package/start scripts produce a ZIP with oih.exe, launch instructions, license notices and a safe localhost default launcher. Building/package testing cannot rely on machine-specific absolute paths or uncommitted overrides. Native release artifacts must be built on Windows and included in the repository's release workflow without targeting the upstream repository.
- Native Windows CI gates package tests, vet, compiled SQLite/browser/API persistence smoke, audio roundtrip, path behavior and packaging; native Linux checks protect portability. Service lifecycle receives real SCM verification where privileges permit, with automated handler tests everywhere.
- A compiled application is exercised locally from a Chinese/space path: embedded UI, registration/login/session, SQLite migrations and restart persistence, App HTTP/WebSocket delivery, local media, audio codec, and orderly stop. Tests do not send real external messages. External-account actions remain explicit human acceptance, not invented evidence.

## Delivery and boundaries

Workspace F:/workspace/openilink-hub, branch codex/windows-native, baseline fork/main 1df2ebe. Prior PR1-3 remain independent and unmerged; copy only shared test-harness fixes/path fixes needed here with attribution. Changes, branch pushes and PR target PHE-yeji/openilink-hub only. No upstream mutation, deployment, auto-start registration left behind, or unrelated machine setup. Keep runtime data/secrets/toolchains/build logs outside commits. Produce a locally usable Windows ZIP and a reviewable PR.

## Evidence policy

Each Windows defect needs reproduced failure followed by a passing regression or actual build/runtime check. Full old root integration audit has known architecture failures; retain and disclose them, do not hide them as a full pass. Native Windows compiler and shipped module must replace the prior external-modfile workaround. CI/native Windows success is required before declaring Windows support complete.
