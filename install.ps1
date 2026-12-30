# Installs or updates oxahost on Windows:
#
#   irm https://raw.githubusercontent.com/AzizJabri/oxahost-cli/main/install.ps1 | iex
#
# It downloads the latest release from GitHub, checks it against the release's
# checksums.txt, puts one file, oxahost.exe, in %LOCALAPPDATA%\Programs\oxahost
# and adds that folder to your user PATH. It needs no administrator rights.
#
# Optional environment variables:
#   OXAHOST_VERSION         install this version, e.g. 0.1.0
#   OXAHOST_INSTALL_DIR     install into this folder
#   OXAHOST_NO_MODIFY_PATH  if set, leave PATH alone
#   OXAHOST_DOWNLOAD_URL    download from here instead of GitHub (a mirror, or tests)

# A script block: its settings stay out of the caller's session, and a download
# that was cut off is a syntax error instead of half an installation.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads very slow
    $repo = 'https://github.com/AzizJabri/oxahost-cli'

    if ($env:OS -ne 'Windows_NT') { throw "oxahost install: on Linux and macOS use install.sh, see $repo#install" }
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    # A 32-bit PowerShell reports the real processor in PROCESSOR_ARCHITEW6432.
    $cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($cpu) { 'AMD64' { 'amd64' } 'ARM64' { 'arm64' } default { throw "oxahost install: there is no build for $cpu processors" } }

    $version = if ($env:OXAHOST_VERSION) { $env:OXAHOST_VERSION } else { 'latest' }
    $url = if ($env:OXAHOST_DOWNLOAD_URL) { $env:OXAHOST_DOWNLOAD_URL }
        elseif ($version -eq 'latest') { "$repo/releases/latest/download" }
        else { "$repo/releases/download/v" + ($version -replace '^v', '') }
    $dir = if ($env:OXAHOST_INSTALL_DIR) { $env:OXAHOST_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\oxahost' }
    $dir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($dir).TrimEnd('\')
    $exe = Join-Path $dir 'oxahost.exe'
    $archive = "oxahost_windows_$arch.zip"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('oxahost-' + [Guid]::NewGuid())
    New-Item -ItemType Directory $tmp | Out-Null
    try {
        Write-Host "Downloading oxahost ($version, windows $arch)..."
        foreach ($file in 'checksums.txt', $archive) {
            try { Invoke-WebRequest -UseBasicParsing "$url/$file" -OutFile (Join-Path $tmp $file) }
            catch { throw "oxahost install: could not download $url/$file ($($_.Exception.Message))" }
        }
        $line = Get-Content (Join-Path $tmp 'checksums.txt') | Where-Object { ($_ -split '\s+')[1] -eq $archive }
        if (-not $line) { throw "oxahost install: checksums.txt does not list $archive" }
        $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp $archive)).Hash
        if ($got -ne ($line -split '\s+')[0]) { throw "oxahost install: the checksum of $archive is wrong, so nothing was installed" }

        # Tried before it replaces an old version.
        Expand-Archive (Join-Path $tmp $archive) (Join-Path $tmp 'new')
        $new = Join-Path $tmp 'new\oxahost.exe'
        $installed = & $new --version
        if ($LASTEXITCODE -ne 0) { throw 'oxahost install: the downloaded program does not run on this system' }

        # Windows does not overwrite a running program, but lets it be renamed.
        New-Item -ItemType Directory -Force $dir | Out-Null
        Remove-Item "$exe.*.old" -ErrorAction SilentlyContinue
        $old = "$exe.$([Guid]::NewGuid()).old"
        if (Test-Path $exe) { Move-Item $exe $old }
        try { Copy-Item $new $exe }
        catch {
            if (Test-Path $old) { Move-Item -Force $old $exe }
            throw
        }
        Remove-Item $old -ErrorAction SilentlyContinue # fails while it runs; the next update does it
        Write-Host "Installed $installed in $dir"
    }
    finally { Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue }

    if (-not $env:OXAHOST_NO_MODIFY_PATH) {
        # Read and written unexpanded, so that entries like %USERPROFILE%\bin survive.
        $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
        try {
            $path = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
            $entries = $path -split ';' | ForEach-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') }
            if ($entries -notcontains $dir) {
                $kind = if ($key.GetValueNames() -contains 'Path') { $key.GetValueKind('Path') } else { 'ExpandString' }
                $key.SetValue('Path', (@($path.TrimEnd(';'), $dir) | Where-Object { $_ }) -join ';', $kind)
                # Setting any variable this way tells running programs to reload the environment.
                [Environment]::SetEnvironmentVariable('OXAHOST_INSTALLER', '1', 'User')
                # Not $null, which PowerShell passes as '': newer versions then keep an empty variable.
                [Environment]::SetEnvironmentVariable('OXAHOST_INSTALLER', [NullString]::Value, 'User')
                Write-Host 'Added it to your PATH. Terminals that are already open need a restart, except this one.'
            }
        }
        finally { $key.Dispose() }
        if (($env:Path -split ';' | ForEach-Object { $_.TrimEnd('\') }) -notcontains $dir) { $env:Path = "$env:Path;$dir" }
    }
    Write-Host "`nTo get started, run: oxahost login"
}
