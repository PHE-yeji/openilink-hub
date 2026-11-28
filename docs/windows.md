# Native Windows amd64

The Windows package runs directly on 64-bit Windows 10/11 with Windows PowerShell 5.1 or PowerShell 7. It includes the frontend, SQLite, and SILK codec. Running the package does not require Go, Node.js, a C compiler, WSL, Docker, or codec DLLs. Building from source requires the tools listed below.

## Start the ZIP package

Extract the complete ZIP to a writable folder. In PowerShell opened in that folder:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\start.ps1
```

Open `http://localhost:9800`. Register an account; the first account becomes administrator. Keep the foreground console open; use Ctrl+C to stop. This command applies execution policy only to that PowerShell process. The scripts do not install tools, change machine execution policy, add firewall rules, or register automatic startup.

The launcher listens on `127.0.0.1:9800` and explicitly sets the WebAuthn origin to `http://localhost:9800` and RP ID to `localhost`. Prefer that browser address consistently. The raw `oih.exe` can have broader application defaults; use the launcher for these localhost defaults.

## Data and secret

By default, data is stored under `%LOCALAPPDATA%\openilink-hub`, falling back to the user's `AppData\Local\openilink-hub` folder when LOCALAPPDATA is unavailable. An existing `~\.local\share\openilink-hub\openilink.db` selects that legacy data directory instead. Moving or replacing the extracted program folder does not move data. `-DataDir` overrides `OIH_DATA_DIR`; otherwise that environment variable overrides the default. Back up the entire data directory, including `config.env`, along with any separately configured database path.

On a fresh first run, the launcher creates `config.env` with exactly `SECRET=<64 lowercase hex characters>` and LF: 72 UTF-8 bytes, without BOM. CRLF, missing LF, and uppercase hex are rejected without rewriting the file. It uses 32 bytes from the Windows cryptographic random generator. The file has inheritance disabled and grants access only to the creating user, SYSTEM, and Administrators. An existing explicit read grant for the exact `NT SERVICE\openilink-hub` SID is retained when the service installer has added it. It is not an encrypted backup: protect copies of the file. The launcher never prints the secret or places it on the EXE command line. Subsequent starts preserve its value and reject malformed content.

If a database already exists and `config.env` is absent, startup stops instead of silently changing the encryption key. Restore the original file. If the existing key is already 64 lowercase hex characters, supply that exact value as the process's `SECRET` before the first launcher run; the launcher persists it with the protected ACL. Do not paste secrets into commands captured in shared shell history or logs.

Older raw-binary databases may use the original `change-me-in-production` default or another non-hex key. Do not replace that key with a random value: encrypted bot credentials require the original key. Keep running the raw EXE with its original `SECRET` and explicit `-db`, `-listen`, `-origin`, and `-rpid` settings while arranging deliberate credential migration or re-binding. The strict launcher format does not automatically migrate those keys.

The launcher passes the stored secret to the child process and restores its caller's environment when the EXE exits. It explicitly selects local media storage under `<DataDir>\media`; inherited S3 endpoint settings do not change this choice. Bind, database, and origin are also passed explicitly rather than taken from inherited `LISTEN`, `DATABASE_URL`, or `RP_ORIGIN` values.

## Launcher options

All supplied relative filesystem paths resolve from the caller's working directory; bundled defaults resolve from the script directory. Paths with spaces and Chinese characters work.

```powershell
.\start.ps1 -DataDir '.\my data' -DbPath '.\my data\database\hub.db'
.\start.ps1 -Bind '127.0.0.1:9900' -Origin 'http://localhost:9900'
```

`start.ps1` accepts `-ExePath`, `-DataDir`, `-Bind`, `-DbPath`, and `-Origin`. The executable defaults to the adjacent `oih.exe`, or the repository's `dist\windows-amd64\oih.exe` when running the source script. The database defaults to `<DataDir>\openilink.db`. `-DbPath` accepts a SQLite file, creates its parent directory, and does not accept PostgreSQL URLs. Choose an origin matching the browser address and port when changing the bind. IPv6 binds use `[address]:port`. Binding to a LAN interface requires an explicit bind and corresponding origin; configure network access and HTTPS yourself. Non-localhost passkeys generally require a secure browser context.

## Windows service contract

The console launcher and Windows SCM service share the same secret contract: `<DataDir>\config.env`, strict `SECRET=<64 lowercase hex characters>` plus LF (72 bytes, no BOM). The service must load this file from its explicitly pinned data directory before parsing application configuration, preserve the key, and fail on missing/malformed configuration instead of falling back to a default or generating a different key. The Windows service uses the virtual account `NT SERVICE\openilink-hub`; its installer must grant that exact SID read access to the protected config file. The launcher preserves an existing explicit read grant for that SID. Directory inheritance alone does not grant access to this file. Raw console startup can load an existing `config.env` when `SECRET` is empty; use explicit data/database settings to select the intended configuration.

Use the same explicit data directory and database when switching between console and service operation, stop one before starting the other, and retain the same `config.env`. A service running as another account needs access granted deliberately; the launcher does not edit accounts or install services. Service installation and lifecycle are handled by the EXE, separately from these scripts. Do not run the console launcher against a live service's database.

The native service enables `<DataDir>\media` as local storage by default, matching the launcher. An explicitly configured service `STORAGE_PATH` or S3 endpoint retains normal application precedence. Installation pins the WebAuthn origin/RP ID into the service arguments: by default `http://localhost:<listen port>` and `localhost`; explicit `RP_ORIGIN` and `RP_ID` in the installing process override them. This keeps custom service ports consistent across SCM restarts.

For background operation, stop the foreground instance, keep the program outside its data directory, and open a terminal with service-management rights in the program folder. Set `OIH_DATA_DIR` to the exact data path printed by your console launcher, then:

```powershell
.\oih.exe install 127.0.0.1:9800
Start-Service openilink-hub
Get-Service openilink-hub
# Optional automatic startup:
Set-Service openilink-hub -StartupType Automatic
# Stop and remove registration; data, key and logs are preserved:
Stop-Service openilink-hub
.\oih.exe uninstall
```

The installer never elevates automatically or replaces an existing service. It grants the service SID Modify access only to the data directory and Read access to the saved key. The executable and its parent directories must already permit that service SID to read/execute the program; keep the program files protected from service writes. Runtime output is appended to `<DataDir>\service.log`.

## Build from source

Install these prerequisites yourself and put them on the current shell's PATH:

- Native Windows amd64 Go 1.25 or later, meeting the checked-in `go.mod` version.
- Node.js 22 or later.
- Exactly the pnpm version pinned in `web/package.json` (currently 10.32.1).
- An amd64 MinGW GCC or LLVM/clang MinGW compiler, such as `x86_64-w64-mingw32-gcc.exe` or `x86_64-w64-mingw32-clang.exe`. MSVC `cl.exe` is not a supported CGO toolchain. `-CC` takes one executable path or compiler wrapper, without inline flags.

From the repository root:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows\build.ps1 -OutputPath .\dist\windows-amd64\oih.exe -CC x86_64-w64-mingw32-clang
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows\test.ps1
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows\smoke.ps1 -ExePath .\dist\windows-amd64\oih.exe
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\windows\package.ps1 -ExePath .\dist\windows-amd64\oih.exe -OutputPath .\dist\openilink-hub-windows-amd64.zip
```

`build.ps1` defaults `-CC` to the current `CC`, or `gcc` if unset. It checks tools and versions, disables automatic Go toolchain/Corepack/pnpm manager installation, runs `pnpm install --frozen-lockfile` then `pnpm run build` in `web`, and builds the root Go package with `CGO_ENABLED=1`, `GOOS=windows`, `GOARCH=amd64`, `-mod=readonly`, `-trimpath`, and static external linking. Dependency downloads for the checked-in lockfile/module are allowed; no tool or machine setup is performed. Git hooks are disabled for this build process. The checked-in `go.mod` and repository-local SILK replacement are mandatory: external `-modfile` flags are rejected, Go workspaces are disabled, and other ambient Go build flags are cleared during compilation. The caller's environment and working directory are restored afterward. An unsuccessful frontend/compiler/build step returns nonzero and does not replace a prior good executable.

Optional `-Version`, `-Commit`, and `-BuildDate` set the EXE's `version` command metadata. Defaults are `dev`, `none`, and `unknown`. Values must begin with an ASCII letter or digit and contain only letters, digits, `.`, `_`, `+`, `:`, `/`, or `-`; this includes tags, Git SHAs, and UTC timestamps such as `2026-11-28T15:00:00Z`. They are passed as Go arguments without a shell. Pin toolchain versions as well as dependencies when comparing builds; this script does not claim byte-identical ZIP timestamps.

`package.ps1` packages an existing Windows amd64 PE file. It does not rebuild it or certify runtime behavior. The ZIP contains root `oih.exe`, `start.ps1`, `START-HERE.txt`, `LICENSE`, `docs/windows.md`, and SILK notices under `third_party/silk`, including wrapper MIT `LICENSE`, Skype BSD-3-Clause `LICENSE-SKYPE`, and `NOTICE.md`. The archive stores relative paths only and excludes user data and secrets. It prints a SHA256 for the ZIP.

`test.ps1 [-ExePath <exe>]` parses entry points using the invoking PowerShell engine, checks failure exit codes, and exercises launcher secret persistence, ACLs/service SID retention, strict config bytes, legacy-database refusal, argument paths, duplicate tool matches, failed frontend artifact preservation, and package contents with a local test fixture. It invokes the launcher under Windows PowerShell 5.1 and also PowerShell 7 when available. After a build, it additionally starts and restarts the real EXE through the launcher under both engines and checks secret reuse and absence from output/arguments. The real-EXE check uses the default built EXE or `-ExePath`; it reports a skip if that file is absent. Run the test itself with `powershell.exe` to verify parsing under Windows PowerShell 5.1 specifically.

`smoke.ps1 -ExePath <exe> [-WorkRoot <folder>]` copies the real EXE into a new Chinese/space directory, starts hidden children with isolated data and environment, and gives them a PATH containing only Windows system directories. It checks embedded UI and its JS asset, registration, failed/successful login, session cookies, real SQLite format/migrations, user and session persistence after an abrupt restart, and authenticated local-media byte integrity. A disconnected bot with empty credentials is inserted offline through Windows' built-in `winsqlite3.dll` for the media check; no bot is bound and no external messages are sent. It cleans child processes and the unique test data folder in `finally`, retaining `scripts-smoke-*.log` child logs under WorkRoot (default: the user's temporary directory). Console Ctrl+C, SCM graceful stop, audio codec roundtrip, and real account/provider delivery are separate acceptance checks.
