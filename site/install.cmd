@echo off
setlocal
chcp 65001 >nul

echo [codive] Starting the verified PowerShell installer...
where powershell.exe >nul 2>&1
if errorlevel 1 (
    echo [ERROR] Windows PowerShell is required. Run install.ps1 from PowerShell instead.
    exit /b 1
)

powershell.exe -NoLogo -NoProfile -ExecutionPolicy Bypass -Command ^
  "$ErrorActionPreference = 'Stop'; try { $script = (Invoke-WebRequest -UseBasicParsing 'https://recscse.github.io/codive/install.ps1').Content; Invoke-Expression $script; if ($LASTEXITCODE -and $LASTEXITCODE -ne 0) { exit $LASTEXITCODE } } catch { Write-Error $_; exit 1 }"
exit /b %errorlevel%
