#requires -Version 5.1
[CmdletBinding()]
param(
    [string]$ExePath = '',
    [string]$DataDir = $env:OIH_DATA_DIR,
    [string]$Bind = '127.0.0.1:9800',
    [string]$DbPath = '',
    [string]$Origin = 'http://localhost:9800'
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$saved = @{}
$exitCode = 1
try {
    if ($env:OS -ne 'Windows_NT') { throw 'This launcher requires Windows.' }
    if (-not $ExePath) {
        $ExePath = Join-Path $PSScriptRoot 'oih.exe'
        if (-not (Test-Path -LiteralPath $ExePath -PathType Leaf)) { $ExePath = Join-Path $PSScriptRoot '../../dist/windows-amd64/oih.exe' }
    }
    $exe = (Resolve-Path -LiteralPath $ExePath -ErrorAction Stop).Path
    if ($Bind -notmatch '^(?:\[[0-9A-Fa-f:]+\]|[A-Za-z0-9.-]*):([0-9]+)$' -or [int]$Matches[1] -lt 1 -or [int]$Matches[1] -gt 65535) { throw 'Bind must be host:port (or [IPv6]:port) with port 1..65535.' }
    $originUri = $null
    if (-not [Uri]::TryCreate($Origin, [UriKind]::Absolute, [ref]$originUri) -or $originUri.Scheme -notin @('http','https') -or
        $originUri.UserInfo -or $originUri.AbsolutePath -ne '/' -or $originUri.Query -or $originUri.Fragment) { throw 'Origin must be an absolute http(s) origin without a path, credentials, or query.' }
    $Origin = $originUri.GetLeftPart([UriPartial]::Authority)
    if (-not $DataDir) {
        $profileDir = [Environment]::GetFolderPath('UserProfile')
        if (-not $profileDir) { throw 'Cannot locate user profile; pass -DataDir.' }
        $legacy = Join-Path $profileDir '.local/share/openilink-hub'
        if (Test-Path -LiteralPath (Join-Path $legacy 'openilink.db') -PathType Leaf) { $DataDir = $legacy }
        else {
            $localDir = $env:LOCALAPPDATA
            if (-not $localDir) { $localDir = Join-Path $profileDir 'AppData/Local' }
            $DataDir = Join-Path $localDir 'openilink-hub'
        }
    }
    $DataDir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($DataDir)
    if (-not $DbPath) { $DbPath = Join-Path $DataDir 'openilink.db' }
    if ($DbPath -match '^(?i)postgres(?:ql)?://') { throw 'This launcher expects a SQLite file path for -DbPath.' }
    $DbPath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($DbPath)
    [void][IO.Directory]::CreateDirectory($DataDir)
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($DbPath))
    $configPath = Join-Path $DataDir 'config.env'
    $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User
    $acl = New-Object Security.AccessControl.FileSecurity
    $acl.SetOwner($sid)
    $acl.SetAccessRuleProtection($true, $false)
    foreach ($identity in @($sid, (New-Object Security.Principal.SecurityIdentifier('S-1-5-18')), (New-Object Security.Principal.SecurityIdentifier('S-1-5-32-544')))) {
        $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($identity, 'FullControl', 'Allow')))
    }
    if (-not (Test-Path -LiteralPath $configPath)) {
        if ((Test-Path -LiteralPath $DbPath -PathType Leaf) -and -not $env:SECRET) {
            throw 'Existing database has no config.env. Restore its original config.env, or supply its exact existing 64-character lowercase hex SECRET in this process. For legacy non-hex secrets, continue using the raw EXE with that original SECRET and migrate deliberately; a new key would break stored credentials.'
        }
        $secret = $env:SECRET
        if ($secret -and $secret -cnotmatch '\A[0-9a-f]{64}\z') { throw 'Supplied SECRET must be the exact existing 64-character lowercase hex key. Legacy non-hex keys require raw EXE operation and deliberate migration; do not replace them with a random key.' }
        if (-not $secret) {
            $bytes = New-Object byte[] 32
            $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
            try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
            $secret = ([BitConverter]::ToString($bytes)).Replace('-', '').ToLowerInvariant()
        }
        $contents = [Text.Encoding]::UTF8.GetBytes("SECRET=$secret`n")
        # Atomic CreateNew with a protected ACL: no readable intermediate secret file.
        if ($PSVersionTable.PSVersion.Major -le 5) {
            $file = New-Object IO.FileStream($configPath, [IO.FileMode]::CreateNew, [Security.AccessControl.FileSystemRights]::Write, [IO.FileShare]::None, 4096, [IO.FileOptions]::None, $acl)
        } else {
            $file = [IO.FileSystemAclExtensions]::Create((New-Object IO.FileInfo($configPath)), [IO.FileMode]::CreateNew, [Security.AccessControl.FileSystemRights]::Write, [IO.FileShare]::None, 4096, [IO.FileOptions]::None, $acl)
        }
        try { $file.Write($contents, 0, $contents.Length) } finally { $file.Dispose() }
    } else {
        if ((Get-Item -LiteralPath $configPath -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'config.env cannot be a symbolic link or reparse point.' }
        # S-1-5-80 + SHA1(UTF16LE(uppercase service name)): stable service SID,
        # unrelated to the machine/user SID. Retain only its explicit read grant.
        $serviceSid = 'S-1-5-80-3272589097-765017175-178069351-2048606728-2878669356'
        $existingRules = (Get-Acl -LiteralPath $configPath).GetAccessRules($true, $false, [Security.Principal.SecurityIdentifier])
        if ($existingRules | Where-Object { $_.IdentityReference.Value -eq $serviceSid -and $_.AccessControlType -eq 'Allow' -and ($_.FileSystemRights -band [Security.AccessControl.FileSystemRights]::ReadData) }) {
            $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule((New-Object Security.Principal.SecurityIdentifier($serviceSid)), 'Read', 'Allow')))
        }
        # Write only changed access/owner sections, without Set-Acl requesting
        # audit privileges on Windows PowerShell 5.1.
        if ($PSVersionTable.PSVersion.Major -le 5) { [IO.File]::SetAccessControl($configPath, $acl) }
        else { [IO.FileSystemAclExtensions]::SetAccessControl((New-Object IO.FileInfo($configPath)), $acl) }
    }
    $configBytes = [IO.File]::ReadAllBytes($configPath)
    $configText = [Text.Encoding]::UTF8.GetString($configBytes)
    if ($configBytes.Length -ne 72 -or $configText -cnotmatch '\ASECRET=([0-9a-f]{64})\n\z') { throw 'Invalid config.env: expected exactly 72 UTF-8 bytes: SECRET=<64 lowercase hex characters> followed by LF, without BOM. Preserve the original secret; do not delete an existing config to reset it.' }
    $secret = $Matches[1]
    foreach ($name in @('SECRET','OIH_DATA_DIR','STORAGE_PATH','STORAGE_ENDPOINT','STORAGE_PUBLIC_URL')) { $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
    $env:SECRET = $secret; $env:OIH_DATA_DIR = $DataDir
    $env:STORAGE_PATH = Join-Path $DataDir 'media'; $env:STORAGE_ENDPOINT = ''; $env:STORAGE_PUBLIC_URL = ''
    Write-Host "OpeniLink Hub: $Origin (listening on $Bind)"
    Write-Host "Data: $DataDir"
    & $exe -listen $Bind -db $DbPath -origin $Origin -rpid $originUri.DnsSafeHost
    $exitCode = $LASTEXITCODE
} catch {
    [Console]::Error.WriteLine('Start failed: ' + $_.Exception.Message)
    $exitCode = 1
} finally {
    foreach ($name in $saved.Keys) { [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process') }
    $secret = $null; $configText = $null; $contents = $null; $bytes = $null
}
exit $exitCode
