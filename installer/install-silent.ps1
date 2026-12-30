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
  [string]$InstallDir = "$env:ProgramFiles\vextn",
  # MSI do motor de rede para instalacao 100% offline. Por omissao procura engine\engine-<arch>.msi
  # ao lado deste script; se nao existir, descarrega o asset da release (verificado por SHA-256).
  [string]$EngineMsi = ""
)

$ErrorActionPreference = "Stop"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
  throw "Execute este script numa janela PowerShell como Administrador."
}

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
$assetName = "vextn-connect-windows-$arch.exe"
$cliAssetName = "vextn-connect-cli-windows-$arch.exe"

if ($Version -eq "latest") {
  $baseUrl = "https://github.com/$Repo/releases/latest/download"
} else {
  $baseUrl = "https://github.com/$Repo/releases/download/$Version"
}

$tmpDir = Join-Path $env:TEMP ("vextn-install-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null

# O .exe e uma aplicacao GUI: "&" nao espera por ela. Start-Process -Wait garante ordem e exit code.
function Invoke-Vextn {
  param([string]$Exe, [string[]]$Arguments)
  $quoted = $Arguments | ForEach-Object { if ($_ -match '\s') { '"' + $_ + '"' } else { $_ } }
  $p = Start-Process -FilePath $Exe -ArgumentList $quoted -Wait -PassThru -WindowStyle Hidden
  return $p.ExitCode
}

function Get-ExpectedHash($sumsFile, $name) {
  $line = Get-Content $sumsFile | Where-Object { $_ -match "\s+\*?$([regex]::Escape($name))$" } | Select-Object -First 1
  if (-not $line) { throw "Checksum para $name nao encontrado em SHA256SUMS.txt" }
  return ($line -split '\s+')[0].Trim().ToLowerInvariant()
}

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

  # Versao de consola (status/diagnose com saida visivel no PowerShell).
  $cliTmp = Join-Path $tmpDir $cliAssetName
  Invoke-WebRequest -Uri "$baseUrl/$cliAssetName" -OutFile $cliTmp -UseBasicParsing
  $expectedCliHash = Get-ExpectedHash $sumsTmp $cliAssetName
  $actualCliHash = (Get-FileHash -Path $cliTmp -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($actualCliHash -ne $expectedCliHash) {
    throw "Falha de integridade SHA-256 em $cliAssetName! Esperado $expectedCliHash, obtido $actualCliHash"
  }

  New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
  $targetExe = Join-Path $InstallDir "vextn-connect.exe"
  Copy-Item -Path $exeTmp -Destination $targetExe -Force
  Copy-Item -Path $cliTmp -Destination (Join-Path $InstallDir "vextn-connect-cli.exe") -Force

  # Motor de rede embutido (offline): MSI local, ou asset da release como plano B.
  $engineDir = Join-Path $InstallDir "engine"
  New-Item -ItemType Directory -Path $engineDir -Force | Out-Null
  $engineTarget = Join-Path $engineDir "engine-$arch.msi"
  if ($EngineMsi -eq "") {
    $local = Join-Path $PSScriptRoot "engine\engine-$arch.msi"
    if ($PSScriptRoot -and (Test-Path $local)) { $EngineMsi = $local }
  }
  if ($EngineMsi -ne "" -and (Test-Path $EngineMsi)) {
    Write-Host "A usar o motor de rede local: $EngineMsi" -ForegroundColor Cyan
    Copy-Item -Path $EngineMsi -Destination $engineTarget -Force
  } else {
    $engineAsset = "vextn-engine-windows-$arch.msi"
    Write-Host "A transferir o motor de rede ($engineAsset)..." -ForegroundColor Cyan
    Invoke-WebRequest -Uri "$baseUrl/$engineAsset" -OutFile $engineTarget -UseBasicParsing
    $want = Get-ExpectedHash $sumsTmp $engineAsset
    $got = (Get-FileHash -Path $engineTarget -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($got -ne $want) { Remove-Item $engineTarget -Force; throw "Falha de integridade SHA-256 no motor! Esperado $want, obtido $got" }
  }

  # Instala o motor em silencio (sem login, sem arranque, sem interface propria) ANTES da ativacao.
  Write-Host "A instalar o motor de rede em modo silencioso..." -ForegroundColor Cyan
  $rc = Invoke-Vextn $targetExe @("install-engine", "--msi", $engineTarget)
  if ($rc -ne 0) { throw "Falha ao instalar o motor de rede (exit $rc)" }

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
    $rc = Invoke-Vextn $targetExe @("activate", "--code-file", $codeFile)
    if ($rc -ne 0) { throw "Falha na ativacao (exit $rc)" }
  } elseif ($Server -ne "" -and $AuthKey -ne "") {
    Write-Host "A ativar maquina em $Server..." -ForegroundColor Cyan
    $cmdArgs = @("activate", "--server", $Server, "--authkey", $AuthKey)
    if ($Routes -ne "") { $cmdArgs += @("--routes", $Routes) }
    if ($Hostname -ne "") { $cmdArgs += @("--hostname", $Hostname) }
    $rc = Invoke-Vextn $targetExe $cmdArgs
    if ($rc -ne 0) { throw "Falha na ativacao (exit $rc)" }
  } else {
    [void](Invoke-Vextn $targetExe @("install-watchdog"))
    Write-Host "vextn Connect instalado em $targetExe. Abra a aplicacao para colar o Codigo de Ativacao." -ForegroundColor Green
  }
} finally {
  Remove-Item -Path $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
}
