# Native Windows Implementation Plan

> **For agentic workers:** Use bounded parallel tasks with disjoint files; implement each with failing regression/build evidence and final fresh review.

**Goal:** Ship and verify a complete native Windows amd64 build/package of OpeniLink Hub on the user's reference machine.

**Architecture:** Preserve Go/React/SQLite and native SILK. Add platform-specific configuration/service integration and portable scripts. Use checked-in dependency sources, native Windows CI, and compiled SQLite runtime checks.

**Tech Stack:** Go1.25+, CGO/MinGW, React/pnpm10.32.1, PowerShell5.1+, SQLite, Windows SCM.

**Spec:** ../specs/2026-11-28-windows-native-design.md

## Global constraints

Only fork PHE-yeji/openilink-hub; codex/windows-native. No upstream writes, merge, deployment or machine-wide dependency installs. Preserve unrelated code and prior PR branches. No external modfile for acceptance. No feature stubs or disabled SILK. No permanent local service registration after tests.

## Review focus

- Chinese/space paths and command quoting must survive actual child process/service startup.
- Existing Windows database/data overrides must be preserved; explicit database parent creation must not create unrelated directories.
- Windows service stop waits for shutdown; service failures must report nonzero status and retain logs.
- CGO output must not depend on build-tool DLLs or a developer PATH at runtime.
- Package extraction/start/restart must work without development tools; failures must not claim success.

### Task1: Native codec and files (parent)

- [ ] Run original module without external override to capture native Windows compile failure.
- [ ] Add licensed pinned third_party/silk with only C.size_t allocation portability fix, go.mod local replacement and provenance.
- [ ] Run real SILK roundtrip and file tests on Windows; replace hardcoded /tmp writes with checked t.TempDir output.
- [ ] Reproduce and fix Windows rooted/reserved/alternate-stream storage keys; keep valid nested relative keys and binary media integrity.
- [ ] Build executable with native compiler, inspect runtime DLL imports, and test it from isolated PATH.

### Task2: Data location and SQLite (configuration worker)

- [ ] Own internal/config/* and new main test helpers only as agreed; production main orchestration belongs service worker.
- [ ] Add failing Windows default/legacy/override/fallback tests, implement data resolution and a database-parent helper called by main.
- [ ] SQLite roundtrip in Chinese/space paths and explicit missing parent; report exact helper interface to service worker.

### Task3: Windows lifecycle (service worker)

- [ ] Own internal/daemon/* and main.go. Read config worker interface before final integration.
- [ ] Add build-tagged native SCM install/uninstall/run implementation using x/sys/windows/svc and mgr. Do not shell out through sc.exe.
- [ ] Refactor server lifetime into a context-bound run function usable by console and SCM; await cleanup before returning.
- [ ] Test argument quoting, configuration/log paths, stop/interrogate/failure handler behavior; verify real transient SCM lifecycle if possible without elevation.

### Task4: Windows distribution (scripts worker)

- [ ] Own scripts/windows/*, docs/windows.md, README Windows section only, and root launcher templates if required.
- [ ] Implement PS5.1 build/package/start scripts with checked exit codes, relative paths, native CGO, no external modfile; ZIP must carry license notices.
- [ ] Add native smoke script for compiled EXE (SQLite/UI/auth/restart/media), safe hidden test processes and cleanup.
- [ ] Run script parse/package smoke and report invocation contract to parent; parent owns .github workflows and release configuration.

### Task5: Acceptance, CI and publication (parent)

- [ ] Integrate disjoint changes; add native Windows and Linux CI and native Windows ZIP release artifacts, fork-correct release destination.
- [ ] Run ordinary go test suites/vet, frontend build/test, native audio, compiled smoke and service tests; record skips/failures accurately.
- [ ] Fresh whole-branch code review and resolve Important findings through red/green regressions.
- [ ] Produce local Windows ZIP, push tested branch, create fork-only PR, observe native Windows/Linux checks to completion and fix regressions.
- [ ] Check artifact runtime from a Chinese/space path without compilers; retain evidence, clean temporary services/processes, deliver exact start command and PR/package links.
