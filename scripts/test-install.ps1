# Tests install.ps1 with the latest release, the way `irm ... | iex` runs it.
# Writes only to a temporary folder, unless -TestPath is given: that also changes
# the user's PATH (and restores it), so it is meant for CI.
param([switch]$TestPath)
$ErrorActionPreference = 'Stop'
$script = Get-Content -Raw (Join-Path $PSScriptRoot '..\install.ps1')
$work = Join-Path ([IO.Path]::GetTempPath()) ('oxahost test ' + [Guid]::NewGuid())
$dir = Join-Path $work 'bin'
$exe = Join-Path $dir 'oxahost.exe'
$saved = @{}
foreach ($name in 'VERSION', 'INSTALL_DIR', 'NO_MODIFY_PATH', 'DOWNLOAD_URL') { $saved[$name] = [Environment]::GetEnvironmentVariable("OXAHOST_$name") }

function Check($what, $ok) {
    if (-not $ok) { throw "FAIL  $what" }
    Write-Host "ok    $what"
}
function Install { Invoke-Expression $script 6>&1 | Out-String }
function InstallError { try { Install | Out-Null; '' } catch { "$_" } }

try {
    New-Item -ItemType Directory $work | Out-Null
    $env:OXAHOST_INSTALL_DIR = $dir
    $env:OXAHOST_NO_MODIFY_PATH = '1'
    $env:OXAHOST_VERSION = $env:OXAHOST_DOWNLOAD_URL = $null

    Check 'installs' ((Install) -match 'Installed oxahost \d')
    Check 'the program runs' ((& $exe --version) -match '^oxahost \d')
    Check 'updates' ((Install) -match 'Installed oxahost \d')
    Check 'leaves nothing else behind' (@(Get-ChildItem $dir).Count -eq 1)

    # `login --api` waits for an answer on its standard input.
    $info = New-Object Diagnostics.ProcessStartInfo $exe, 'login --api'
    $info.UseShellExecute = $false
    $info.RedirectStandardInput = $info.RedirectStandardError = $true
    $running = [Diagnostics.Process]::Start($info)
    try {
        Check 'updates while the program is running' (((Install) -match 'Installed') -and -not $running.HasExited)
    }
    finally { $running.StandardInput.Close(); $running.WaitForExit() }
    Install | Out-Null
    Check 'the next update removes the old file' (@(Get-ChildItem $dir).Count -eq 1)

    Set-Content $exe 'old'
    $env:OXAHOST_VERSION = '99.0.0'
    Check 'refuses an unknown version' ((InstallError) -match 'could not download')
    Check 'keeps the old file then' ((Get-Content $exe) -eq 'old')
    $env:OXAHOST_VERSION = 'v0.1.0'
    Install | Out-Null
    Check 'installs a chosen version' ((& $exe --version) -eq 'oxahost 0.1.0')
    $env:OXAHOST_VERSION = $null

    # A mirror whose files do not match their checksums.
    $listener = New-Object Net.Sockets.TcpListener ([Net.IPAddress]::Loopback), 0
    $listener.Start(); $port = $listener.LocalEndpoint.Port; $listener.Stop()
    $mirror = Start-Job -ArgumentList $port {
        param($port)
        $server = New-Object Net.HttpListener
        $server.Prefixes.Add("http://127.0.0.1:$port/")
        $server.Start()
        while ($true) {
            $c = $server.GetContext()
            $text = if ($c.Request.Url.AbsolutePath -eq '/checksums.txt') {
                ('0' * 64) + "  oxahost_windows_amd64.zip`n" + ('0' * 64) + "  oxahost_windows_arm64.zip`n"
            } else { 'not the release' }
            $bytes = [Text.Encoding]::ASCII.GetBytes($text)
            $c.Response.OutputStream.Write($bytes, 0, $bytes.Length)
            $c.Response.Close()
            if ($c.Request.Url.AbsolutePath -eq '/stop') { $server.Stop(); return }
        }
    }
    try {
        for ($i = 0; $i -lt 100; $i++) {
            try { Invoke-WebRequest -UseBasicParsing "http://127.0.0.1:$port/checksums.txt" | Out-Null; break } catch { Start-Sleep -Milliseconds 200 }
        }
        Set-Content $exe 'old'
        $env:OXAHOST_DOWNLOAD_URL = "http://127.0.0.1:$port"
        Check 'refuses a wrong checksum' ((InstallError) -match 'checksum of .* is wrong')
        Check 'keeps the old file then' ((Get-Content $exe) -eq 'old')
    }
    finally {
        $env:OXAHOST_DOWNLOAD_URL = $null
        # Asked to stop, as Stop-Job would wait minutes for the blocked server. It
        # may close the connection before it answers.
        try { Invoke-WebRequest -UseBasicParsing "http://127.0.0.1:$port/stop" | Out-Null } catch { }
        Wait-Job $mirror -Timeout 20 | Remove-Job -Force
    }

    Remove-Item -Recurse $dir
    foreach ($percent in 20, 50, 80, 99) {
        $part = $script.TrimEnd().Substring(0, [int][Math]::Floor($script.TrimEnd().Length * $percent / 100))
        try { Invoke-Expression $part *> $null } catch { }
        Check "does nothing when cut off at $percent%" (-not (Test-Path $dir))
    }

    if ($TestPath) {
        $env:OXAHOST_NO_MODIFY_PATH = $null
        $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
        $had = $key.GetValueNames() -contains 'Path'
        $before = $key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        $kind = if ($had) { $key.GetValueKind('Path') } else { 'ExpandString' }
        $session = $env:Path
        try {
            $key.SetValue('Path', '%USERPROFILE%\some bin;C:\x', 'ExpandString')
            Install | Out-Null
            Check 'adds the folder to PATH, keeping the rest as it was' ($key.GetValue('Path', '', 'DoNotExpandEnvironmentNames') -eq "%USERPROFILE%\some bin;C:\x;$dir")
            Check 'keeps the type of the PATH value' ($key.GetValueKind('Path') -eq 'ExpandString')
            Check 'works in the same terminal' ((Get-Command oxahost).Source -eq $exe)
            Install | Out-Null
            Check 'adds it only once' ($key.GetValue('Path', '', 'DoNotExpandEnvironmentNames') -eq "%USERPROFILE%\some bin;C:\x;$dir")
            Check 'leaves no variable behind' ($key.GetValueNames() -notcontains 'OXAHOST_INSTALLER')
        }
        finally {
            if ($had) { $key.SetValue('Path', $before, $kind) } else { $key.DeleteValue('Path') }
            $key.Dispose()
            $env:Path = $session
        }
    }
}
finally {
    foreach ($name in $saved.Keys) { Set-Item "env:OXAHOST_$name" $saved[$name] }
    Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
}
