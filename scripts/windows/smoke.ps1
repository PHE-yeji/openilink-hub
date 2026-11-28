#requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$ExePath,
    [string]$WorkRoot = [IO.Path]::GetTempPath()
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$script:child = $null
$script:outTask = $null
$script:errTask = $null
$script:run = 0
$sandbox = $null
$client = $null
$anonymous = $null
function Stop-SmokeChild {
    if ($null -eq $script:child) { return }
    try {
        # Hidden console children have no attached console for Ctrl+C. This is an
        # abrupt-restart persistence check; SCM/console graceful stop is separate.
        if (-not $script:child.HasExited) { $script:child.Kill() }
        if (-not $script:child.WaitForExit(10000)) { throw 'Smoke child did not terminate.' }
        [IO.File]::WriteAllText((Join-Path $WorkRoot "scripts-smoke-$id-$($script:run)-stdout.log"), $script:outTask.GetAwaiter().GetResult())
        [IO.File]::WriteAllText((Join-Path $WorkRoot "scripts-smoke-$id-$($script:run)-stderr.log"), $script:errTask.GetAwaiter().GetResult())
    } finally { $script:child.Dispose(); $script:child = $null }
}
function Start-SmokeChild {
    $script:run++
    $info = New-Object Diagnostics.ProcessStartInfo
    $info.FileName = $copiedExe
    $info.WorkingDirectory = $sandbox
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.WindowStyle = [Diagnostics.ProcessWindowStyle]::Hidden
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    # Paths passed to Go's Windows argument parser; no shell and no secret in argv.
    $info.Arguments = '-listen 127.0.0.1:' + $port + ' -db "' + $db + '" -origin ' + $base + ' -rpid localhost'
    $info.EnvironmentVariables.Clear()
    foreach ($name in @('SystemRoot','WINDIR','COMSPEC','PATHEXT')) {
        $value = [Environment]::GetEnvironmentVariable($name, 'Process')
        if ($value) { $info.EnvironmentVariables[$name] = $value }
    }
    # Deliberately exclude all Go/Node/C compiler folders and developer overrides.
    $info.EnvironmentVariables['PATH'] = "$env:SystemRoot\System32;$env:SystemRoot"
    foreach ($name in @('USERPROFILE','HOME','LOCALAPPDATA','APPDATA','TEMP','TMP','OIH_DATA_DIR')) { $info.EnvironmentVariables[$name] = $data }
    $info.EnvironmentVariables['SECRET'] = $key
    $info.EnvironmentVariables['STORAGE_PATH'] = $media
    $info.EnvironmentVariables['HTTP_PROXY'] = ''; $info.EnvironmentVariables['HTTPS_PROXY'] = ''; $info.EnvironmentVariables['NO_PROXY'] = '*'
    $script:child = New-Object Diagnostics.Process
    $script:child.StartInfo = $info
    if (-not $script:child.Start()) { throw 'Could not launch the compiled EXE.' }
    $script:outTask = $script:child.StandardOutput.ReadToEndAsync()
    $script:errTask = $script:child.StandardError.ReadToEndAsync()
    $deadline = [DateTime]::UtcNow.AddSeconds(45)
    while ([DateTime]::UtcNow -lt $deadline) {
        if ($script:child.HasExited) { throw "EXE exited during startup: $($script:child.ExitCode). See scripts-smoke child logs." }
        try {
            $response = $anonymous.GetAsync("$base/api/info").GetAwaiter().GetResult()
            try { if ([int]$response.StatusCode -eq 200) { return } } finally { $response.Dispose() }
        } catch { }
        Start-Sleep -Milliseconds 200
    }
    throw 'Timed out waiting for /api/info.'
}
function Request-Smoke([string]$Method, [string]$Path, [object]$Body, [int]$Expected = 200, [switch]$NoAuth) {
    $request = New-Object Net.Http.HttpRequestMessage((New-Object Net.Http.HttpMethod($Method)), "$base$Path")
    if ($null -ne $Body) { $request.Content = New-Object Net.Http.StringContent(($Body | ConvertTo-Json -Compress), [Text.Encoding]::UTF8, 'application/json') }
    $http = $client
    if ($NoAuth) { $http = $anonymous }
    try {
        $response = $http.SendAsync($request).GetAwaiter().GetResult()
        try {
            if ([int]$response.StatusCode -ne $Expected) { throw "$Method $Path returned $([int]$response.StatusCode); expected $Expected." }
            return ,($response.Content.ReadAsByteArrayAsync().GetAwaiter().GetResult())
        } finally { $response.Dispose() }
    } finally { $request.Dispose() }
}
try {
    if ($env:OS -ne 'Windows_NT' -or -not [Environment]::Is64BitProcess) { throw 'Run the smoke in 64-bit Windows PowerShell 5.1+.' }
    $exe = (Resolve-Path -LiteralPath $ExePath -ErrorAction Stop).Path
    $WorkRoot = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($WorkRoot)
    [void][IO.Directory]::CreateDirectory($WorkRoot)
    $id = [Guid]::NewGuid().ToString('N')
    $sandbox = Join-Path $WorkRoot (([string][char]0x4e2d + [char]0x6587) + ' smoke ' + $id)
    $data = Join-Path $sandbox 'isolated data'
    $media = Join-Path $data 'media'
    # Missing, nested DB parent deliberately exercises main's path creation.
    $db = Join-Path $data 'nested database/openilink.db'
    [void][IO.Directory]::CreateDirectory($data)
    $copiedExe = Join-Path $sandbox 'oih.exe'
    Copy-Item -LiteralPath $exe -Destination $copiedExe
    $key = ([Guid]::NewGuid().ToString('N') + [Guid]::NewGuid().ToString('N'))
    $listener = New-Object Net.Sockets.TcpListener([Net.IPAddress]::Loopback, 0)
    $listener.Start()
    $port = $listener.LocalEndpoint.Port
    $listener.Stop()
    $base = "http://localhost:$port"
    Add-Type -AssemblyName System.Net.Http
    $handler = New-Object Net.Http.HttpClientHandler
    $handler.UseProxy = $false
    $handler.CookieContainer = New-Object Net.CookieContainer
    $client = New-Object Net.Http.HttpClient($handler)
    $client.Timeout = [TimeSpan]::FromSeconds(5)
    $anonHandler = New-Object Net.Http.HttpClientHandler
    $anonHandler.UseProxy = $false
    $anonymous = New-Object Net.Http.HttpClient($anonHandler)
    $anonymous.Timeout = [TimeSpan]::FromSeconds(3)
    Start-SmokeChild
    $html = [Text.Encoding]::UTF8.GetString((Request-Smoke 'GET' '/' $null))
    if ($html -notmatch '<div\s+id="root"' -or $html -notmatch '<script[^>]+src="([^"]+)"') { throw 'Embedded React UI or built script is missing.' }
    $assetPath = $Matches[1]
    $asset = Request-Smoke 'GET' $assetPath $null
    if ($asset.Length -lt 100) { throw 'Embedded frontend script was empty.' }
    [void](Request-Smoke 'GET' '/api/me' $null 401 -NoAuth)
    $username = 'smoke_' + $id.Substring(0, 12)
    $password = [Guid]::NewGuid().ToString('N')
    $registered = [Text.Encoding]::UTF8.GetString((Request-Smoke 'POST' '/api/auth/register' @{username=$username;password=$password;display_name='Windows smoke'})) | ConvertFrom-Json
    if (-not $registered.ok -or -not $registered.user.id) { throw 'Registration did not create a user.' }
    $uid = [string]$registered.user.id
    if ($uid -notmatch '\A[0-9a-f-]{36}\z') { throw 'Unexpected user ID; refusing unsafe fixture SQL.' }
    $me = [Text.Encoding]::UTF8.GetString((Request-Smoke 'GET' '/api/me' $null)) | ConvertFrom-Json
    if ($me.id -ne $uid) { throw 'Registration session did not authenticate.' }
    [void](Request-Smoke 'POST' '/api/auth/logout' @{})
    [void](Request-Smoke 'GET' '/api/me' $null 401)
    [void](Request-Smoke 'POST' '/api/auth/login' @{username=$username;password='wrong-password'} 401)
    [void](Request-Smoke 'POST' '/api/auth/login' @{username=$username;password=$password})
    Stop-SmokeChild
    $header = [IO.File]::ReadAllBytes($db)
    if ($header.Length -lt 16 -or [Text.Encoding]::ASCII.GetString($header, 0, 16) -ne "SQLite format 3`0") { throw 'Expected a real migrated SQLite database.' }
    # Seed one offline bot while stopped, using Windows' own SQLite API. Empty
    # credentials prevent startup from connecting a provider or sending messages.
    if (-not ('OihSmokeSqlite' -as [type])) {
        Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class OihSmokeSqlite {
    [DllImport("winsqlite3.dll", CallingConvention=CallingConvention.Cdecl)]
    public static extern int sqlite3_open_v2(byte[] file, out IntPtr db, int flags, IntPtr vfs);
    [DllImport("winsqlite3.dll", CallingConvention=CallingConvention.Cdecl)]
    public static extern int sqlite3_exec(IntPtr db, [MarshalAs(UnmanagedType.LPStr)] string sql, IntPtr callback, IntPtr arg, out IntPtr error);
    [DllImport("winsqlite3.dll", CallingConvention=CallingConvention.Cdecl)]
    public static extern int sqlite3_close(IntPtr db);
    [DllImport("winsqlite3.dll", CallingConvention=CallingConvention.Cdecl)]
    public static extern void sqlite3_free(IntPtr ptr);
}
'@
    }
    $sqlite = [IntPtr]::Zero
    $errorPtr = [IntPtr]::Zero
    $botID = [Guid]::NewGuid().ToString()
    try {
        if ([OihSmokeSqlite]::sqlite3_open_v2([Text.Encoding]::UTF8.GetBytes($db + [char]0), [ref]$sqlite, 2, [IntPtr]::Zero) -ne 0) { throw 'Cannot open smoke SQLite fixture.' }
        $sql = "INSERT INTO bots (id,user_id,name,provider,provider_id,status,credentials) VALUES ('$botID','$uid','offline smoke','ilink','','disconnected','{}');"
        if ([OihSmokeSqlite]::sqlite3_exec($sqlite, $sql, [IntPtr]::Zero, [IntPtr]::Zero, [ref]$errorPtr) -ne 0) { throw 'Cannot insert offline media fixture.' }
    } finally {
        if ($errorPtr -ne [IntPtr]::Zero) { [OihSmokeSqlite]::sqlite3_free($errorPtr) }
        if ($sqlite -ne [IntPtr]::Zero) { [void][OihSmokeSqlite]::sqlite3_close($sqlite) }
    }
    $mediaFolder = Join-Path $media "$botID/2026-01-01"
    [void][IO.Directory]::CreateDirectory($mediaFolder)
    $payload = New-Object byte[] 1024
    for ($i = 0; $i -lt $payload.Length; $i++) { $payload[$i] = $i % 256 }
    [IO.File]::WriteAllBytes((Join-Path $mediaFolder 'fixture.bin'), $payload)
    Start-SmokeChild
    # Reuse the pre-restart cookie: session persistence must come from SQLite.
    $me = [Text.Encoding]::UTF8.GetString((Request-Smoke 'GET' '/api/me' $null)) | ConvertFrom-Json
    if ($me.id -ne $uid -or $me.username -ne $username) { throw 'SQLite user/session did not survive restart.' }
    $mediaPath = "/api/v1/media/$botID/2026-01-01/fixture.bin"
    [void](Request-Smoke 'GET' $mediaPath $null 401 -NoAuth)
    $actual = Request-Smoke 'GET' $mediaPath $null
    if ([Convert]::ToBase64String($actual) -ne [Convert]::ToBase64String($payload)) { throw 'Local media API changed binary bytes.' }
    [void](Request-Smoke 'POST' '/api/auth/logout' @{})
    [void](Request-Smoke 'POST' '/api/auth/login' @{username=$username;password=$password})
    Write-Host 'PASS: embedded UI/assets, register/login/session, SQLite migrations/restart persistence, authenticated local media and byte integrity.'
    Write-Host 'Executed from a Chinese/space path with isolated data/environment and no developer PATH. No external account actions.'
} catch {
    [Console]::Error.WriteLine('Smoke failed: ' + $_.Exception.Message)
    exit 1
} finally {
    Stop-SmokeChild
    if ($client) { $client.Dispose() }
    if ($anonymous) { $anonymous.Dispose() }
    if ($sandbox -and (Test-Path -LiteralPath $sandbox)) {
        $expectedPrefix = [IO.Path]::GetFullPath($WorkRoot).TrimEnd('\') + '\' + ([string][char]0x4e2d + [char]0x6587) + ' smoke '
        if (-not [IO.Path]::GetFullPath($sandbox).StartsWith($expectedPrefix, [StringComparison]::OrdinalIgnoreCase)) { throw 'Refusing unexpected smoke cleanup path.' }
        Remove-Item -LiteralPath $sandbox -Recurse -Force
    }
}
