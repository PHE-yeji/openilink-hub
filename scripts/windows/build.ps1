#requires -Version 5.1
[CmdletBinding()]
param(
    [string]$OutputPath = '',
    [string]$CC = $env:CC,
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9._+:/-]*$')][string]$Version = 'dev',
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9._+:/-]*$')][string]$Commit = 'none',
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9._+:/-]*$')][string]$BuildDate = 'unknown'
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
$saved = @{}
$location = Get-Location
function Invoke-Checked([string]$Command, [string[]]$Arguments) {
    & $Command @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Command failed with exit code $LASTEXITCODE." }
}
try {
    if ($env:OS -ne 'Windows_NT' -or -not [Environment]::Is64BitOperatingSystem) { throw 'Build requires native Windows amd64.' }
    if (-not $OutputPath) { $OutputPath = Join-Path $PSScriptRoot '../../dist/windows-amd64/oih.exe' }
    $output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
    foreach ($name in @('GOTOOLCHAIN','COREPACK_ENABLE_NETWORK','COREPACK_ENABLE_AUTO_PIN','npm_config_manage_package_manager_versions')) {
        $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
    }
    $env:GOTOOLCHAIN = 'local'; $env:COREPACK_ENABLE_NETWORK = '0'; $env:COREPACK_ENABLE_AUTO_PIN = '0'
    $env:npm_config_manage_package_manager_versions = 'false'
    # Check both process and persisted Go flags before overriding anything.
    if ($env:GOFLAGS -match '(?i)-modfile(?:=|\s|$)') { throw 'External -modfile overrides are not accepted. Build the checked-in go.mod.' }
    $go = (Get-Command go -CommandType Application -ErrorAction Stop | Select-Object -First 1).Source
    $node = (Get-Command node -CommandType Application -ErrorAction Stop | Select-Object -First 1).Source
    $pnpm = (Get-Command pnpm -CommandType Application -ErrorAction Stop | Select-Object -First 1).Source
    if ([string]::IsNullOrWhiteSpace($CC)) { $CC = 'gcc' }
    $compiler = (Get-Command $CC -CommandType Application -ErrorAction Stop | Select-Object -First 1).Source
    Set-Location -LiteralPath $root
    $flags = (& $go env GOFLAGS | Out-String).Trim()
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read go env GOFLAGS.' }
    if ($flags -match '(?i)-modfile(?:=|\s|$)') { throw 'Persisted -modfile overrides are not accepted. Clear GOFLAGS first.' }
    $goVersion = (& $go version | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or $goVersion -notmatch 'go(\d+)\.(\d+).*windows/amd64' -or
        [int]$Matches[1] -lt 1 -or ([int]$Matches[1] -eq 1 -and [int]$Matches[2] -lt 25)) { throw 'Go 1.25+ windows/amd64 is required.' }
    $nodeVersion = (& $node --version | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or $nodeVersion -notmatch '^v(\d+)\.' -or [int]$Matches[1] -lt 22) { throw 'Node.js 22+ is required.' }
    $manifest = Get-Content -LiteralPath (Join-Path $root 'web/package.json') -Raw | ConvertFrom-Json
    $requiredPnpm = $manifest.packageManager -replace '^pnpm@', ''
    Set-Location -LiteralPath (Join-Path $root 'web')
    $pnpmVersion = (& $pnpm --version | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or $pnpmVersion -ne $requiredPnpm) { throw "pnpm $requiredPnpm is required; found '$pnpmVersion'. Install prerequisites yourself, then retry." }
    $target = (& $compiler -dumpmachine | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or $target -notmatch '^x86_64-.*(mingw|windows-gnu)') { throw 'CC must be an amd64 MinGW GCC or clang executable (or compiler wrapper).' }
    foreach ($name in @('GOOS','GOARCH','CGO_ENABLED','CC','GOFLAGS','GOWORK','HUSKY')) {
        $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
    }
    $env:GOOS = 'windows'; $env:GOARCH = 'amd64'; $env:CGO_ENABLED = '1'
    $env:CC = '"' + $compiler + '"'
    $env:GOFLAGS = ''; $env:GOWORK = 'off'; $env:HUSKY = '0'; $env:GOTOOLCHAIN = 'local'
    $module = (& $go env GOMOD | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or $module -ne (Join-Path $root 'go.mod')) { throw 'Go is not using the repository go.mod.' }
    if ([IO.Path]::GetExtension($output) -ne '.exe') { throw 'OutputPath must end in .exe.' }
    Write-Host "Building with $goVersion; Node $nodeVersion; pnpm $pnpmVersion; CC target $target"
    Set-Location -LiteralPath (Join-Path $root 'web')
    Invoke-Checked $pnpm @('install', '--frozen-lockfile')
    Invoke-Checked $pnpm @('run', 'build')
    if (-not (Test-Path -LiteralPath (Join-Path $root 'internal/web/dist/index.html') -PathType Leaf)) { throw 'Frontend build did not produce embedded index.html.' }
    Set-Location -LiteralPath $root
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($output))
    # Build to a temporary sibling so a failure cannot replace a previous good EXE.
    $temporary = $output + '.' + [Guid]::NewGuid().ToString('N') + '.exe'
    $linkFlags = "-s -w -extldflags=-static -X main.version=$Version -X main.commit=$Commit -X main.date=$BuildDate"
    Invoke-Checked $go @('build', '-mod=readonly', '-trimpath', '-buildvcs=false', "-ldflags=$linkFlags", '-o', $temporary, '.')
    Move-Item -LiteralPath $temporary -Destination $output -Force
    Write-Host "Built: $output"
} catch {
    [Console]::Error.WriteLine("Build failed: " + $_.Exception.Message)
    exit 1
} finally {
    if (Get-Variable temporary -ErrorAction SilentlyContinue) {
        if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary -Force }
    }
    foreach ($name in $saved.Keys) { [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process') }
    Set-Location -LiteralPath $location.Path
}
