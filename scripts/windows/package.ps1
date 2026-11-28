#requires -Version 5.1
[CmdletBinding()]
param(
    [string]$ExePath = '',
    [string]$OutputPath = ''
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
$stage = $null
$temporary = $null
try {
    if (-not $ExePath) { $ExePath = Join-Path $PSScriptRoot '../../dist/windows-amd64/oih.exe' }
    if (-not $OutputPath) { $OutputPath = Join-Path $PSScriptRoot '../../dist/openilink-hub-windows-amd64.zip' }
    $exe = (Resolve-Path -LiteralPath $ExePath -ErrorAction Stop).Path
    $output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
    if ([IO.Path]::GetExtension($output) -ne '.zip') { throw 'OutputPath must end in .zip.' }
    # Fail before packaging a wrong architecture or a text file named .exe.
    $stream = [IO.File]::OpenRead($exe)
    $reader = New-Object IO.BinaryReader($stream)
    try {
        if ($reader.ReadUInt16() -ne 0x5a4d) { throw 'ExePath is not a PE executable.' }
        $stream.Position = 0x3c
        $stream.Position = $reader.ReadInt32()
        if ($reader.ReadUInt32() -ne 0x4550 -or $reader.ReadUInt16() -ne 0x8664) { throw 'ExePath must be Windows amd64 PE.' }
    } finally { $reader.Dispose() }
    $silk = Join-Path $root 'third_party/silk'
    if (-not (Test-Path -LiteralPath $silk -PathType Container)) { throw 'Missing checked-in third_party/silk license notices.' }
    foreach ($name in @('LICENSE', 'LICENSE-SKYPE', 'NOTICE.md')) {
        if (-not (Test-Path -LiteralPath (Join-Path $silk $name) -PathType Leaf)) { throw "Required SILK notice is missing: $name" }
    }
    $notices = @(Get-ChildItem -LiteralPath $silk -Recurse -File | Where-Object { $_.Name -match '(?i)^(LICENSE|COPYING|NOTICE|PATENTS|AUTHORS|PROVENANCE)([._-].*)?$' -or $_.Name -match '(?i)^(readme|upstream)(\..*)?$' })
    if (-not ($notices | Where-Object { $_.Name -match '(?i)^(LICENSE|COPYING)' })) { throw 'SILK license is missing.' }
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($output))
    $stage = Join-Path ([IO.Path]::GetTempPath()) ('oih-package-' + [Guid]::NewGuid().ToString('N'))
    [void][IO.Directory]::CreateDirectory($stage)
    Copy-Item -LiteralPath $exe -Destination (Join-Path $stage 'oih.exe')
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'start.ps1') -Destination $stage
    Copy-Item -LiteralPath (Join-Path $root 'LICENSE') -Destination $stage
    [void][IO.Directory]::CreateDirectory((Join-Path $stage 'docs'))
    Copy-Item -LiteralPath (Join-Path $root 'docs/windows.md') -Destination (Join-Path $stage 'docs/windows.md')
    foreach ($notice in $notices) {
        $relative = $notice.FullName.Substring($root.Length + 1)
        $destination = Join-Path $stage $relative
        [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($destination))
        Copy-Item -LiteralPath $notice.FullName -Destination $destination
    }
    [IO.File]::WriteAllText((Join-Path $stage 'START-HERE.txt'), "OpeniLink Hub - Windows amd64`r`n`r`nOpen PowerShell in this folder and run:`r`npowershell.exe -NoProfile -ExecutionPolicy Bypass -File .\start.ps1`r`n`r`nThen open http://localhost:9800 and register your account.`r`nThe first account is the administrator. Read docs/windows.md for configuration.`r`n", (New-Object Text.UTF8Encoding($false)))
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $temporary = $output + '.' + [Guid]::NewGuid().ToString('N') + '.tmp'
    [IO.Compression.ZipFile]::CreateFromDirectory($stage, $temporary, [IO.Compression.CompressionLevel]::Optimal, $false)
    Move-Item -LiteralPath $temporary -Destination $output -Force
    Write-Host "Packaged: $output"
    Write-Host ("SHA256: " + (Get-FileHash -LiteralPath $output -Algorithm SHA256).Hash)
} catch {
    [Console]::Error.WriteLine('Package failed: ' + $_.Exception.Message)
    exit 1
} finally {
    if ($temporary -and (Test-Path -LiteralPath $temporary)) { Remove-Item -LiteralPath $temporary -Force }
    # Only remove the exact unique staging directory created by this invocation.
    if ($stage -and (Test-Path -LiteralPath $stage)) {
        $expectedPrefix = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\') + '\oih-package-'
        if (-not [IO.Path]::GetFullPath($stage).StartsWith($expectedPrefix, [StringComparison]::OrdinalIgnoreCase)) { throw 'Refusing unexpected package cleanup path.' }
        Remove-Item -LiteralPath $stage -Recurse -Force
    }
}
