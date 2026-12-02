# codive installer for Windows PowerShell.
# Usage: irm https://recscse.github.io/codive/install.ps1 | iex

$ErrorActionPreference = "Stop"
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

Write-Host "[codive] Installing the local-first code context engine..." -ForegroundColor Green

$InstallDir = Join-Path $env:LOCALAPPDATA "codive\bin"
New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
$TargetBin = Join-Path $InstallDir "codive.exe"
$TempDir = Join-Path $env:TEMP ("codive-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $TempDir -Force | Out-Null
$Installed = $false

try {
    # Download and verify the exact release asset before extracting it.
    try {
        $Tag = (Invoke-RestMethod -Uri "https://api.github.com/repos/recscse/codive/releases/latest" -UseBasicParsing).tag_name
        if ([string]::IsNullOrWhiteSpace($Tag)) { throw "GitHub returned no latest release tag." }
        $AssetName = "codive_${Tag}_windows_amd64.zip"
        $DownloadUrl = "https://github.com/recscse/codive/releases/download/$Tag/$AssetName"
        $ZipPath = Join-Path $TempDir $AssetName
        $HashPath = Join-Path $TempDir "$AssetName.sha256"

        Invoke-WebRequest -Uri $DownloadUrl -OutFile $ZipPath -UseBasicParsing
        Invoke-WebRequest -Uri "$DownloadUrl.sha256" -OutFile $HashPath -UseBasicParsing

        $Expected = ((Get-Content -Raw $HashPath).Trim() -split '\s+')[0].ToLowerInvariant()
        $Actual = (Get-FileHash -Path $ZipPath -Algorithm SHA256).Hash.ToLowerInvariant()
        if ([string]::IsNullOrWhiteSpace($Expected) -or $Expected -ne $Actual) {
            throw "SHA-256 checksum verification failed for $AssetName."
        }

        Expand-Archive -Path $ZipPath -DestinationPath $TempDir -Force
        $DownloadedBin = Join-Path $TempDir "codive.exe"
        if (!(Test-Path $DownloadedBin)) { throw "The verified archive did not contain codive.exe." }
        Copy-Item $DownloadedBin $TargetBin -Force
        & $TargetBin version --no-color | Out-Null
        if ($LASTEXITCODE -ne 0) { throw "The downloaded codive binary failed its version smoke test." }
        $Installed = $true
    }
    catch {
        Write-Warning "Verified release download unavailable: $($_.Exception.Message)"
    }

    # Fall back to a Go source build.
    if (-not $Installed) {
        $Go = Get-Command go -ErrorAction SilentlyContinue
        if ($Go) {
            Write-Host "[codive] Building from source with Go..." -ForegroundColor Cyan
            $PreviousGOBIN = $env:GOBIN
            try {
                $env:GOBIN = $InstallDir
                & go install github.com/recscse/codive@latest
                if ($LASTEXITCODE -ne 0) { throw "go install exited with code $LASTEXITCODE." }
            }
            finally {
                $env:GOBIN = $PreviousGOBIN
            }
            if (Test-Path $TargetBin) {
                & $TargetBin version --no-color | Out-Null
                if ($LASTEXITCODE -eq 0) { $Installed = $true }
            }
        }
    }

    if (-not $Installed) {
        throw "Installation failed. A verified release binary could not be downloaded and the Go build fallback did not succeed. See https://github.com/recscse/codive/releases."
    }

    $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $PathEntries = @($UserPath -split ';' | Where-Object { $_ })
    if ($PathEntries -notcontains $InstallDir) {
        $NewPath = (@($PathEntries) + $InstallDir) -join ';'
        [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
    }
    if (($env:Path -split ';') -notcontains $InstallDir) {
        $env:Path = "$InstallDir;$env:Path"
    }

    Write-Host "[OK] codive installed and verified at $TargetBin" -ForegroundColor Green
    Write-Host "[NEXT] Run 'codive setup' from a repository directory." -ForegroundColor Cyan
}
catch {
    Write-Error $_
    exit 1
}
finally {
    Remove-Item $TempDir -Recurse -Force -ErrorAction SilentlyContinue
}
