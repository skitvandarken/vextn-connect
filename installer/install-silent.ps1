<#
.SYNOPSIS
  Instalacao silenciosa e resiliente do vextn-connect em Windows (workstations e servidores).
.EXAMPLE
  .\install-silent.ps1 -Code "vextn1:..."
.EXAMPLE
  .\install-silent.ps1 -Server "https://acme.ctrl.vextn.com" -AuthKey "tskey-auth-..." -Routes "10.10.0.0/24"
#>
[CmdletBinding()]
param(
  [string]$Version = "latest",
  [string]$Repo = "skitvandarken/vextn-connect",
  [string]$Code = "",
  [string]$Server = "",
  [string]$AuthKey = "",
  [string]$Routes = "",
  [string]$Hostname = "",
  [string]$InstallDir = "$env:ProgramFiles\vextn"
)

$ErrorActionPreference = "Stop"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
  throw "Execute este script numa janela PowerShell como Administrador."
}

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
$assetName = "vextn-connect-windows-$arch.exe"

if ($Version -eq "latest") {
  $baseUrl = "https://github.com/$Repo/releases/latest/download"
} else {
  $baseUrl = "https://github.com/$Repo/releases/download/$Version"
}

$tmpDir = Join-Path $env:TEMP ("vextn-install-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null

try {
  $exeTmp = Join-Path $tmpDir $assetName
  $sumsTmp = Join-Path $tmpDir "SHA256SUMS.txt"

  Write-Host "A transferir $assetName ($Version)..." -ForegroundColor Cyan
  Invoke-WebRequest -Uri "$baseUrl/$assetName" -OutFile $exeTmp -UseBasicParsing
  Invoke-WebRequest -Uri "$baseUrl/SHA256SUMS.txt" -OutFile $sumsTmp -UseBasicParsing

  $expectedLine = Get-Content $sumsTmp | Where-Object { $_ -match "\s+\*?$([regex]::Escape($assetName))$" } | Select-Object -First 1
  if (-not $expectedLine) {
    throw "Checksum para $assetName nao encontrado em SHA256SUMS.txt"
  }
  $expectedHash = ($expectedLine -split '\s+')[0].Trim().ToLowerInvariant()
  $actualHash = (Get-FileHash -Path $exeTmp -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($actualHash -ne $expectedHash) {
    throw "Falha de integridade SHA-256! Esperado $expectedHash, obtido $actualHash"
  }
  Write-Host "SHA-256 verificado: $actualHash" -ForegroundColor Green

  New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
  $targetExe = Join-Path $InstallDir "vextn-connect.exe"
  Copy-Item -Path $exeTmp -Destination $targetExe -Force

  # Atalho no Menu Iniciar
  $startMenu = Join-Path $env:ProgramData "Microsoft\Windows\Start Menu\Programs\vextn"
  New-Item -ItemType Directory -Path $startMenu -Force | Out-Null
  $wsh = New-Object -ComObject WScript.Shell
  $lnk = $wsh.CreateShortcut((Join-Path $startMenu "vextn Connect.lnk"))
  $lnk.TargetPath = $targetExe
  $lnk.WorkingDirectory = $InstallDir
  $lnk.Save()

  # Arranque na bandeja do sistema
  Set-ItemProperty -Path "HKLM:\Software\Microsoft\Windows\CurrentVersion\Run" -Name "vextnConnect" -Value "`"$targetExe`""

  if ($Code -ne "") {
    Write-Host "A ativar maquina com codigo vextn..." -ForegroundColor Cyan
    $codeFile = Join-Path $tmpDir "code.tmp"
    Set-Content -Path $codeFile -Value $Code -NoNewline
    & $targetExe activate --code-file $codeFile
    if ($LASTEXITCODE -ne 0) { throw "Falha na ativacao (exit $LASTEXITCODE)" }
  } elseif ($Server -ne "" -and $AuthKey -ne "") {
    Write-Host "A ativar maquina em $Server..." -ForegroundColor Cyan
    $cmdArgs = @("activate", "--server", $Server, "--authkey", $AuthKey)
    if ($Routes -ne "") { $cmdArgs += @("--routes", $Routes) }
    if ($Hostname -ne "") { $cmdArgs += @("--hostname", $Hostname) }
    & $targetExe @cmdArgs
    if ($LASTEXITCODE -ne 0) { throw "Falha na ativacao (exit $LASTEXITCODE)" }
  } else {
    & $targetExe install-watchdog
    Write-Host "vextn Connect instalado em $targetExe. Abra a aplicacao para colar o Codigo de Ativacao." -ForegroundColor Green
  }
} finally {
  Remove-Item -Path $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}
