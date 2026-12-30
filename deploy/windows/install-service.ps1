# Registers GitOL as a Windows service. Run from an elevated PowerShell prompt.
param(
    [string]$InstallDir = "C:\Program Files\GitOL",
    [string]$ConfigPath = "C:\ProgramData\GitOL\config.toml",
    [string]$Binary = "gitol.exe"
)
$ErrorActionPreference = "Stop"
$exe = Join-Path $InstallDir $Binary
if (-not (Test-Path $exe)) { throw "gitol binary not found at $exe" }
if (-not (Test-Path $ConfigPath)) { throw "config not found at $ConfigPath; run 'gitol init' first" }
New-Service -Name "GitOL" -BinaryPathName "`"$exe`" serve --config `"$ConfigPath`"" -DisplayName "GitOL" -Description "GitOL cloud-native Git hosting service" -StartupType Automatic
Start-Service -Name "GitOL"
Write-Host "GitOL service installed and started."
