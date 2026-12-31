[CmdletBinding()]
param(
    [string]$Version = "latest",
    [string]$Repo = "Necho-dev/bridgeSwarm",
    [string]$InstallDir = "",
    [string]$FromDir = "",
    [string]$DownloadBaseUrl = "",
    [switch]$Setup,
    [switch]$NoPath
)

$ErrorActionPreference = "Stop"

if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    $InstallDir = Join-Path $env:LOCALAPPDATA "bridgeSwarm\bin"
}

function Get-TargetArch {
    try {
        $arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
        switch ($arch) {
            "arm64" { return "arm64" }
            "x64"   { return "amd64" }
        }
    } catch {
        # Fallback for older Windows PowerShell 5.1 environments.
    }
    $envArch = ($env:PROCESSOR_ARCHITECTURE + "").ToLowerInvariant()
    switch ($envArch) {
        "arm64" { return "arm64" }
        "amd64" { return "amd64" }
        default { throw "Unsupported Windows architecture: $envArch" }
    }
}

function Resolve-LatestVersion([string]$RepoName) {
    $url = "https://api.github.com/repos/$RepoName/releases/latest"
    $resp = Invoke-RestMethod -Uri $url -Headers @{ "User-Agent" = "bridgeSwarm-installer" }
    if (-not $resp.tag_name) {
        throw "Failed to resolve latest release from $url"
    }
    return [string]$resp.tag_name
}

function Verify-Sha256([string]$FilePath, [string]$ChecksumsPath) {
    $fileName = Split-Path -Leaf $FilePath
    $expected = $null
    foreach ($line in (Get-Content -Path $ChecksumsPath)) {
        $trimmed = $line.Trim()
        if ([string]::IsNullOrWhiteSpace($trimmed)) { continue }
        $parts = $trimmed -split '\s+', 2
        if ($parts.Length -eq 2) {
            $name = $parts[1].TrimStart('*')
            if ($name -eq $fileName) {
                $expected = $parts[0].ToLowerInvariant()
                break
            }
        }
    }
    if (-not $expected) {
        throw "Checksum entry not found for $fileName in $ChecksumsPath"
    }
    $actual = (Get-FileHash -Path $FilePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actual -ne $expected) {
        throw "SHA256 mismatch for $fileName (expected $expected, got $actual)"
    }
}

function Ensure-UserPath([string]$Dir) {
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $entries = @()
    if (-not [string]::IsNullOrWhiteSpace($userPath)) {
        $entries = $userPath -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }
    }
    $normTarget = $Dir.TrimEnd('\').ToLowerInvariant()
    $exists = $false
    foreach ($e in $entries) {
        if ($e.TrimEnd('\').ToLowerInvariant() -eq $normTarget) {
            $exists = $true
            break
        }
    }
    if (-not $exists) {
        $newPath = if ([string]::IsNullOrWhiteSpace($userPath)) { $Dir } else { "$userPath;$Dir" }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        Write-Host "Added $Dir to User PATH."
    }
    $sessionEntries = ($env:Path -split ';') | ForEach-Object { $_.TrimEnd('\').ToLowerInvariant() }
    if ($sessionEntries -notcontains $normTarget) {
        $env:Path = "$Dir;$env:Path"
    }
}

$arch = Get-TargetArch
$rawVersion = $Version
if ($rawVersion -eq "latest") {
    if (-not [string]::IsNullOrWhiteSpace($FromDir)) {
        throw "-Version <v> is required when using -FromDir"
    }
    $rawVersion = Resolve-LatestVersion -RepoName $Repo
}

$cleanVersion = $rawVersion.TrimStart('v')
$tagVersion = "v$cleanVersion"
$archiveName = "bswarm-$cleanVersion-windows-$arch.zip"

$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("bswarm-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null

try {
    $archivePath = Join-Path $tmpDir $archiveName
    $checksumsPath = Join-Path $tmpDir "checksums.txt"

    if (-not [string]::IsNullOrWhiteSpace($FromDir)) {
        $srcArchive = Join-Path $FromDir $archiveName
        $srcChecksums = Join-Path $FromDir "checksums.txt"
        if (-not (Test-Path $srcArchive)) { throw "Archive not found: $srcArchive" }
        if (-not (Test-Path $srcChecksums)) { throw "checksums.txt not found: $srcChecksums" }
        Copy-Item -Path $srcArchive -Destination $archivePath -Force
        Copy-Item -Path $srcChecksums -Destination $checksumsPath -Force
    } else {
        $baseUrl = if (-not [string]::IsNullOrWhiteSpace($DownloadBaseUrl)) {
            $DownloadBaseUrl.TrimEnd('/')
        } else {
            "https://github.com/$Repo/releases/download/$tagVersion"
        }
        Write-Host "Downloading $archiveName ($tagVersion)..."
        Invoke-WebRequest -Uri "$baseUrl/$archiveName" -OutFile $archivePath -UseBasicParsing
        Invoke-WebRequest -Uri "$baseUrl/checksums.txt" -OutFile $checksumsPath -UseBasicParsing
    }

    Verify-Sha256 -FilePath $archivePath -ChecksumsPath $checksumsPath

    $extractDir = Join-Path $tmpDir "extract"
    Expand-Archive -Path $archivePath -DestinationPath $extractDir -Force

    $binSrc = Join-Path $extractDir "bswarm.exe"
    if (-not (Test-Path $binSrc)) {
        throw "Expected binary 'bswarm.exe' not found in archive"
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $bswarmDest = Join-Path $InstallDir "bswarm.exe"
    $bridgeDest = Join-Path $InstallDir "bridgeswarm.exe"

    Copy-Item -Path $binSrc -Destination $bswarmDest -Force

    if (Test-Path $bridgeDest) {
        Remove-Item -Path $bridgeDest -Force
    }
    try {
        New-Item -ItemType HardLink -Path $bridgeDest -Target $bswarmDest | Out-Null
    } catch {
        Copy-Item -Path $bswarmDest -Destination $bridgeDest -Force
    }

    if (-not $NoPath) {
        Ensure-UserPath -Dir $InstallDir
    }

    & $bswarmDest version
    & $bridgeDest version

    if ($Setup) {
        & $bswarmDest install
    } else {
        Write-Host ""
        Write-Host "Installed bswarm.exe and bridgeswarm.exe to $InstallDir."
        Write-Host "Next step: run 'bswarm install' to register MCP, skills, and the Hive Board service."
    }
} finally {
    if (Test-Path $tmpDir) {
        Remove-Item -Path $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
