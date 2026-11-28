#requires -Version 5.1
[CmdletBinding()]
param([string]$ExePath = '')
$ErrorActionPreference = 'Stop'
if (-not $ExePath) { $ExePath = Join-Path $PSScriptRoot '../../dist/windows-amd64/oih.exe' }
foreach ($name in @('build.ps1', 'package.ps1', 'start.ps1', 'smoke.ps1')) {
    $path = Join-Path $PSScriptRoot $name
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw "Required Windows entry point missing: $name" }
    $tokens = $null
    $errors = $null
    [void][System.Management.Automation.Language.Parser]::ParseFile($path, [ref]$tokens, [ref]$errors)
    if ($errors.Count -ne 0) { throw "PS5.1 parse failed: $name $errors" }
}
Write-Host 'Windows entry points parse successfully.'

$sandbox = Join-Path ([IO.Path]::GetTempPath()) ('oih-script-test-' + [Guid]::NewGuid().ToString('N'))
[void][IO.Directory]::CreateDirectory($sandbox)
$shell = Join-Path $env:SystemRoot 'System32/WindowsPowerShell/v1.0/powershell.exe'
function Assert-True($Condition, [string]$Message) {
    if (-not $Condition) { throw $Message }
}
function Invoke-TestScript([string]$Name, [string[]]$Arguments, [hashtable]$Environment = @{}) {
    $info = New-Object Diagnostics.ProcessStartInfo
    $info.FileName = $shell
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $allArguments = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', (Join-Path $PSScriptRoot $Name)) + $Arguments
    # Test inputs never contain literal quotes or trailing directory separators.
    $info.Arguments = ($allArguments | ForEach-Object { '"' + $_ + '"' }) -join ' '
    $info.WorkingDirectory = $sandbox
    foreach ($name in $Environment.Keys) {
        if ($null -eq $Environment[$name]) { $info.EnvironmentVariables.Remove($name) }
        else { $info.EnvironmentVariables[$name] = $Environment[$name] }
    }
    $process = New-Object Diagnostics.Process
    $process.StartInfo = $info
    try {
        [void]$process.Start()
        $stdout = $process.StandardOutput.ReadToEndAsync()
        $stderr = $process.StandardError.ReadToEndAsync()
        if (-not $process.WaitForExit(60000)) { $process.Kill(); throw "Test child timed out: $Name" }
        return @{ExitCode=$process.ExitCode; Output=$stdout.GetAwaiter().GetResult() + $stderr.GetAwaiter().GetResult()}
    } finally { $process.Dispose() }
}
function Test-RealLauncher([string]$RealExe) {
    $realData = Join-Path $sandbox ('real data ' + [IO.Path]::GetFileNameWithoutExtension($shell))
    $portListener = New-Object Net.Sockets.TcpListener([Net.IPAddress]::Loopback, 0)
    $portListener.Start(); $port = $portListener.LocalEndpoint.Port; $portListener.Stop()
    $origin = "http://localhost:$port"
    $previousHash = $null
    foreach ($iteration in @(1,2)) {
        $info = New-Object Diagnostics.ProcessStartInfo
        $info.FileName = $shell
        $info.UseShellExecute = $false; $info.CreateNoWindow = $true
        $info.RedirectStandardOutput = $true; $info.RedirectStandardError = $true
        $info.Arguments = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + (Join-Path $PSScriptRoot 'start.ps1') + '" -ExePath "' + $RealExe + '" -DataDir "' + $realData + '" -Bind 127.0.0.1:' + $port + ' -Origin ' + $origin
        $info.EnvironmentVariables.Remove('SECRET')
        $info.EnvironmentVariables['PATH'] = "$env:SystemRoot\System32;$env:SystemRoot"
        $process = New-Object Diagnostics.Process
        $process.StartInfo = $info
        $outTask = $null; $errTask = $null; $output = ''; $key = $null
        try {
            [void]$process.Start()
            $outTask = $process.StandardOutput.ReadToEndAsync(); $errTask = $process.StandardError.ReadToEndAsync()
            $ready = $false
            $deadline = [DateTime]::UtcNow.AddSeconds(20)
            while ([DateTime]::UtcNow -lt $deadline -and -not $process.HasExited) {
                try {
                    # Probe the explicit IPv4 bind; .NET Framework can spend the
                    # short timeout retrying IPv6 localhost before IPv4 fallback.
                    $request = [Net.HttpWebRequest]::Create("http://127.0.0.1:$port/api/info")
                    $request.Proxy = $null; $request.Timeout = 1000
                    $response = $request.GetResponse()
                    try { $ready = [int]$response.StatusCode -eq 200 } finally { $response.Dispose() }
                    if ($ready) { break }
                } catch { $lastHttpError = $_.Exception.Message }
                Start-Sleep -Milliseconds 100
            }
            Assert-True $ready "Real EXE readiness failed: $lastHttpError"
            $config = Join-Path $realData 'config.env'
            $raw = [IO.File]::ReadAllBytes($config)
            Assert-True ($raw.Length -eq 72 -and [Text.Encoding]::UTF8.GetString($raw) -cmatch '\ASECRET=[0-9a-f]{64}\n\z') 'Real launcher created an SCM-incompatible config.'
            $key = [Text.Encoding]::UTF8.GetString($raw).Substring(7,64)
            $currentHash = (Get-FileHash -LiteralPath $config).Hash
            if ($previousHash) { Assert-True ($currentHash -eq $previousHash) 'Real launcher changed the database secret on restart.' }
            $previousHash = $currentHash
            $native = @(Get-CimInstance Win32_Process -Filter "ParentProcessId = $($process.Id)" | Where-Object Name -eq 'oih.exe')
            Assert-True ($native.Count -eq 1) 'Cannot identify the test EXE child.'
            Assert-True (-not $native[0].CommandLine.Contains($key) -and $native[0].CommandLine -notmatch '\s-secret\b') 'Real launcher placed the secret in the native command line.'
            Assert-True (Test-Path -LiteralPath (Join-Path $realData 'openilink.db')) 'Real launcher did not create its SQLite database.'
        } finally {
            if ($process.Id) {
                foreach ($child in @(Get-CimInstance Win32_Process -Filter "ParentProcessId = $($process.Id)" | Where-Object Name -eq 'oih.exe')) {
                    $owned = Get-Process -Id $child.ProcessId -ErrorAction SilentlyContinue
                    if ($owned) { $owned.Kill(); [void]$owned.WaitForExit(5000); $owned.Dispose() }
                }
                if (-not $process.WaitForExit(5000)) { $process.Kill(); [void]$process.WaitForExit(5000) }
                if ($outTask) { $output += $outTask.GetAwaiter().GetResult() }
                if ($errTask) { $output += $errTask.GetAwaiter().GetResult() }
            }
            $process.Dispose()
            if ($key) { Assert-True (-not $output.Contains($key)) 'Real launcher printed its secret.' }
            if (-not $ready) {
                $failedConfig = Join-Path $realData 'config.env'
                if (Test-Path -LiteralPath $failedConfig) {
                    $failedText = [IO.File]::ReadAllText($failedConfig)
                    if ($failedText -cmatch '\ASECRET=([0-9a-f]{64})\n\z') { $output = $output.Replace($Matches[1], '[redacted]') }
                }
                Write-Host "Launcher startup diagnostics: $output"
            }
        }
    }
    Write-Host 'PASS: real EXE launcher first-run/restart, secret reuse, no secret in output/argv, SCM config compatibility, system-only PATH.'
}
try {
    # A compiled managed amd64 fixture lets us exercise the real launcher and
    # package without Go/Node/compiler prerequisites or production credentials.
    $fixture = Join-Path $sandbox 'fixture.exe'
    $sourcePath = Join-Path $sandbox 'fixture.cs'
    [IO.File]::WriteAllText($sourcePath, @'
using System;
using System.IO;
using System.Security.Cryptography;
using System.Text;
public static class LauncherFixture {
    public static int Main(string[] args) {
        string secret = Environment.GetEnvironmentVariable("SECRET") ?? "";
        if (secret.Length != 64) return 31;
        string output = Environment.GetEnvironmentVariable("OIH_TEST_OUTPUT");
        string hash;
        using (var sha = SHA256.Create()) hash = Convert.ToBase64String(sha.ComputeHash(Encoding.UTF8.GetBytes(secret)));
        File.WriteAllLines(output, new [] { hash, Environment.GetEnvironmentVariable("OIH_DATA_DIR"), Environment.GetEnvironmentVariable("STORAGE_PATH"), Environment.GetEnvironmentVariable("STORAGE_ENDPOINT") ?? "", string.Join("\n", args) });
        return 17;
    }
}
'@)
    $compilePath = Join-Path $sandbox 'compile.ps1'
    [IO.File]::WriteAllText($compilePath, @'
param($SourcePath, $OutputPath)
$ErrorActionPreference = 'Stop'
$provider = New-Object Microsoft.CSharp.CSharpCodeProvider
$parameters = New-Object CodeDom.Compiler.CompilerParameters
$parameters.CompilerOptions = '/platform:x64'
$parameters.OutputAssembly = $OutputPath
$parameters.GenerateExecutable = $true
$parameters.GenerateInMemory = $false
$result = $provider.CompileAssemblyFromSource($parameters, [IO.File]::ReadAllText($SourcePath))
if ($result.Errors.HasErrors) { throw ($result.Errors | Out-String) }
$provider.Dispose()
'@)
    & $shell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $compilePath -SourcePath $sourcePath -OutputPath $fixture
    Assert-True ($LASTEXITCODE -eq 0) 'Could not compile local .NET fixture.'
    $shells = @($shell)
    $pwsh = Get-Command pwsh -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($pwsh) { $shells += $pwsh.Source }
    $realExe = $null
    if (Test-Path -LiteralPath $ExePath -PathType Leaf) {
        $realFolder = Join-Path $sandbox (([string][char]0x4e2d + [char]0x6587) + ' real app')
        [void][IO.Directory]::CreateDirectory($realFolder)
        $realExe = Join-Path $realFolder 'oih.exe'
        Copy-Item -LiteralPath $ExePath -Destination $realExe
    }
    foreach ($shell in $shells) {
    Write-Host "Testing launcher with $shell"
    $data = Join-Path $sandbox (([string][char]0x4e2d + [char]0x6587) + ' data')
    $db = Join-Path $sandbox 'separate database/hub.db'
    $report = Join-Path $sandbox 'child.txt'
    $environment = @{ SECRET=$null; OIH_TEST_OUTPUT=$report; LISTEN='0.0.0.0:9999'; DATABASE_URL='postgres://invalid'; STORAGE_ENDPOINT='invalid'; OIH_DATA_DIR=$null }
    $arguments = @('-ExePath', $fixture, '-DataDir', $data, '-DbPath', $db)
    $result = Invoke-TestScript 'start.ps1' $arguments $environment
    Assert-True ($result.ExitCode -eq 17) "Launcher must preserve native exit code 17: $($result.Output)"
    $config = Join-Path $data 'config.env'
    $text = [IO.File]::ReadAllText($config)
    Assert-True ($text -cmatch '\ASECRET=[0-9a-f]{64}\n\z') 'Fresh config must contain one random hex key.'
    Assert-True (-not $result.Output.Contains($text.Substring(7, 64))) 'Launcher printed its secret.'
    $hash = (Get-FileHash -LiteralPath $config -Algorithm SHA256).Hash
    $lines = [IO.File]::ReadAllLines($report)
    Assert-True ($lines[1] -eq $data -and $lines[2] -eq (Join-Path $data 'media') -and $lines[3] -eq '') 'Launcher did not pin data/local storage.'
    $received = $lines[4..($lines.Length - 1)] -join "`n"
    Assert-True ($received.Contains("-db`n$db") -and $received.Contains("-listen`n127.0.0.1:9800") -and $received.Contains("-origin`nhttp://localhost:9800")) 'Launcher lost argument boundaries or safe defaults.'
    Assert-True (Test-Path -LiteralPath ([IO.Path]::GetDirectoryName($db)) -PathType Container) 'Explicit DB parent was not created.'
    $acl = Get-Acl -LiteralPath $config
    Assert-True $acl.AreAccessRulesProtected 'Config ACL must disable inheritance.'
    $allowed = @([Security.Principal.WindowsIdentity]::GetCurrent().User.Value, 'S-1-5-18', 'S-1-5-32-544')
    foreach ($rule in $acl.Access) {
        $ruleSid = $rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value
        Assert-True ($ruleSid -in $allowed) 'Config ACL granted an unexpected principal access.'
    }
    $firstReport = $lines[0]
    $serviceSid = New-Object Security.Principal.SecurityIdentifier('S-1-5-80-3272589097-765017175-178069351-2048606728-2878669356')
    $testAcl = New-Object Security.AccessControl.FileSecurity
    $testAcl.SetSecurityDescriptorSddlForm($acl.GetSecurityDescriptorSddlForm([Security.AccessControl.AccessControlSections]::Access), [Security.AccessControl.AccessControlSections]::Access)
    $testAcl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($serviceSid, 'Read', 'Allow')))
    if ($PSVersionTable.PSVersion.Major -le 5) { [IO.File]::SetAccessControl($config, $testAcl) }
    else { [IO.FileSystemAclExtensions]::SetAccessControl((New-Object IO.FileInfo($config)), $testAcl) }
    $result = Invoke-TestScript 'start.ps1' $arguments $environment
    Assert-True ($result.ExitCode -eq 17) "Launcher restart failed: $($result.Output)"
    Assert-True ((Get-FileHash -LiteralPath $config).Hash -eq $hash) 'Restart rotated the stored secret.'
    Assert-True ([IO.File]::ReadAllLines($report)[0] -eq $firstReport) 'Restart passed a different secret to the child.'
    $serviceRules = @((Get-Acl -LiteralPath $config).GetAccessRules($true, $false, [Security.Principal.SecurityIdentifier]) | Where-Object { $_.IdentityReference.Value -eq $serviceSid.Value -and $_.AccessControlType -eq 'Allow' })
    Assert-True ($serviceRules.Count -eq 1 -and ($serviceRules[0].FileSystemRights -band [Security.AccessControl.FileSystemRights]::Read)) 'Launcher removed the service SID read permission.'
    foreach ($invalid in @(("SECRET=" + ('a' * 64)), ("SECRET=" + ('a' * 64) + "`r`n"), ("SECRET=" + ('A' * 64) + "`n"))) {
        [IO.File]::WriteAllText($config, $invalid)
        $result = Invoke-TestScript 'start.ps1' $arguments $environment
        Assert-True ($result.ExitCode -ne 0 -and [IO.File]::ReadAllText($config) -ceq $invalid) 'Launcher accepted noncanonical config or changed its bytes.'
    }
    [IO.File]::WriteAllText($config, 'SECRET=malformed')
    $result = Invoke-TestScript 'start.ps1' $arguments $environment
    Assert-True ($result.ExitCode -ne 0 -and [IO.File]::ReadAllText($config) -eq 'SECRET=malformed') 'Malformed config must fail and remain unchanged.'
    Remove-Item -LiteralPath $config
    [IO.File]::WriteAllText($db, 'existing database fixture')
    $result = Invoke-TestScript 'start.ps1' $arguments $environment
    Assert-True ($result.ExitCode -ne 0 -and $result.Output.Contains('Existing database') -and -not (Test-Path -LiteralPath $config)) 'Existing database must never receive an unrequested replacement key.'
    $environment.SECRET = ('a' * 64)
    $result = Invoke-TestScript 'start.ps1' $arguments $environment
    Assert-True ($result.ExitCode -eq 17 -and [IO.File]::ReadAllText($config) -ceq ("SECRET=" + ('a' * 64) + "`n")) 'Explicit existing hex secret was not preserved.'
    Remove-Item -LiteralPath $data -Recurse -Force
    Remove-Item -LiteralPath $db -Force
    if ($realExe) { Test-RealLauncher $realExe }
    }
    if (-not $realExe) { Write-Host 'SKIP: real launcher EXE missing; build first or pass -ExePath to exercise native startup.' }
    $shell = $shells[0]
    $result = Invoke-TestScript 'build.ps1' -Arguments @() -Environment @{GOFLAGS='-modfile=outside.mod'}
    Assert-True ($result.ExitCode -ne 0 -and $result.Output.Contains('External -modfile')) "External module rejection failed: $($result.Output)"
    $result = Invoke-TestScript 'build.ps1' @('-Version','bad;metadata')
    Assert-True ($result.ExitCode -ne 0) 'Unsafe build metadata was accepted.'
    $result = Invoke-TestScript 'build.ps1' -Arguments @() -Environment @{PATH="$env:SystemRoot\System32;$env:SystemRoot";GOFLAGS=$null}
    Assert-True ($result.ExitCode -ne 0) 'Missing build tools must fail.'
    $toolA = Join-Path $sandbox 'tools first'; $toolB = Join-Path $sandbox 'tools second'
    [void][IO.Directory]::CreateDirectory($toolA); [void][IO.Directory]::CreateDirectory($toolB)
    $root = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
    $goFixture = "@echo off`r`nif `"%~1`"==`"version`" (echo go version go1.25.0 windows/amd64& exit /b 0)`r`nif `"%~2`"==`"GOMOD`" (echo $root\go.mod& exit /b 0)`r`nexit /b 0`r`n"
    $pnpmFixture = "@echo off`r`nif `"%~1`"==`"--version`" (echo 10.32.1& exit /b 0)`r`nexit /b 23`r`n"
    foreach ($folder in @($toolA,$toolB)) {
        [IO.File]::WriteAllText((Join-Path $folder 'go.cmd'), $goFixture)
        [IO.File]::WriteAllText((Join-Path $folder 'node.cmd'), "@echo off`r`necho v24.0.0`r`nexit /b 0`r`n")
        [IO.File]::WriteAllText((Join-Path $folder 'pnpm.cmd'), $pnpmFixture)
        [IO.File]::WriteAllText((Join-Path $folder 'gcc.cmd'), "@echo off`r`necho x86_64-w64-windows-gnu`r`nexit /b 0`r`n")
    }
    $previousExe = Join-Path $sandbox 'preserve.exe'
    [IO.File]::WriteAllText($previousExe, 'previous good artifact')
    $result = Invoke-TestScript 'build.ps1' @('-OutputPath',$previousExe,'-CC','gcc') @{PATH="$toolA;$toolB;$env:SystemRoot\System32;$env:SystemRoot";GOFLAGS=$null}
    Assert-True ($result.ExitCode -ne 0 -and $result.Output.Contains('exit code 23')) "Duplicate tool resolution/failure propagation regression: $($result.Output)"
    Assert-True ([IO.File]::ReadAllText($previousExe) -eq 'previous good artifact') 'Failed frontend build overwrote an existing artifact.'
    [IO.File]::WriteAllText($db, 'not an executable')
    $result = Invoke-TestScript 'package.ps1' @('-ExePath',$db,'-OutputPath',(Join-Path $sandbox 'invalid.zip'))
    Assert-True ($result.ExitCode -ne 0 -and -not (Test-Path -LiteralPath (Join-Path $sandbox 'invalid.zip'))) 'Package accepted a non-PE input.'
    $zipPath = Join-Path $sandbox 'package.zip'
    $result = Invoke-TestScript 'package.ps1' @('-ExePath',$fixture,'-OutputPath',$zipPath)
    Assert-True ($result.ExitCode -eq 0) "Package failed: $($result.Output)"
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [IO.Compression.ZipFile]::OpenRead($zipPath)
    try {
        $entries = @($zip.Entries | ForEach-Object { $_.FullName.Replace('\','/') })
        foreach ($name in @('oih.exe','start.ps1','START-HERE.txt','docs/windows.md','LICENSE','third_party/silk/LICENSE','third_party/silk/NOTICE.md','third_party/silk/LICENSE-SKYPE')) {
            Assert-True ($name -in $entries) "Missing ZIP entry: $name"
        }
        foreach ($name in $entries) { Assert-True ($name -notmatch '(^[/\\]|(^|/)\.\.(/|$)|:|config\.env|\.db$)') "Unsafe/data ZIP entry: $name" }
    } finally { $zip.Dispose() }
    Write-Host 'PASS: PS5.1 parse, launcher paths/defaults/exit code, persisted secret/ACL, legacy and malformed refusal, module/metadata/tool failures, ZIP structure/licenses.'
} finally {
    $resolvedSandbox = [IO.Path]::GetFullPath($sandbox)
    $expectedPrefix = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\') + '\oih-script-test-'
    if (-not $resolvedSandbox.StartsWith($expectedPrefix, [StringComparison]::OrdinalIgnoreCase)) { throw 'Refusing unexpected test cleanup path.' }
    if (Test-Path -LiteralPath $resolvedSandbox) { Remove-Item -LiteralPath $resolvedSandbox -Recurse -Force }
}
