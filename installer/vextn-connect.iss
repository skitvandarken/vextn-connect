; Inno Setup Script — vextn Connect (Windows)
#ifndef AppVersion
  #define AppVersion "0.1.0"
#endif
#ifndef EngineMsi
  ; MSI oficial do motor de rede (descarregado e verificado no build; ver release.yml)
  #define EngineMsi "engine\engine-amd64.msi"
#endif
#ifndef SourceExe
  #define SourceExe "..\dist\vextn-connect-windows-amd64.exe"
#endif
#ifndef SourceCli
  #define SourceCli "..\dist\vextn-connect-cli-windows-amd64.exe"
#endif

[Setup]
AppId={{7E4B6D9A-5E81-4A12-B1D9-5C0D6E8F9A01}
AppName=vextn Connect
AppVersion={#AppVersion}
AppPublisher=SpaceAll · vextn
AppPublisherURL=https://vextn.com
AppSupportURL=https://portal.vextn.com
DefaultDirName={autopf}\vextn
DefaultGroupName=vextn
DisableProgramGroupPage=yes
PrivilegesRequired=admin
CloseApplications=yes
RestartApplications=no
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
SetupIconFile=..\winres\vextn.ico
UninstallDisplayIcon={app}\vextn-connect.exe
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
OutputDir=..\dist
OutputBaseFilename=vextn-connect-setup-{#AppVersion}-amd64

[Languages]
Name: "portuguese"; MessagesFile: "compiler:Languages\Portuguese.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "Criar atalho no Ambiente de Trabalho"; GroupDescription: "Atalhos:"
Name: "autostart"; Description: "Iniciar vextn Connect na bandeja ao iniciar sessao"; GroupDescription: "Arranque:"

[Files]
Source: "{#SourceExe}"; DestDir: "{app}"; DestName: "vextn-connect.exe"; Flags: ignoreversion
; Versao de consola para suporte/scripts: status --json e diagnose --json mostram saida no PowerShell.
Source: "{#SourceCli}"; DestDir: "{app}"; DestName: "vextn-connect-cli.exe"; Flags: ignoreversion
; Motor embutido: a instalacao funciona offline. O MSI ja vem comprimido, por isso sem recompressao.
Source: "{#EngineMsi}"; DestDir: "{app}\engine"; DestName: "engine-amd64.msi"; Flags: ignoreversion nocompression

[Icons]
Name: "{group}\vextn Connect"; Filename: "{app}\vextn-connect.exe"
Name: "{group}\Desinstalar vextn Connect"; Filename: "{uninstallexe}"
Name: "{autodesktop}\vextn Connect"; Filename: "{app}\vextn-connect.exe"; Tasks: desktopicon

[Registry]
Root: HKLM; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "vextnConnect"; ValueData: """{app}\vextn-connect.exe"""; Flags: uninsdeletevalue; Tasks: autostart

[Run]
; 1) Motor de rede em modo silencioso, sem ecras de login/arranque e sem interface propria.
Filename: "{app}\vextn-connect.exe"; Parameters: "install-engine"; StatusMsg: "A instalar ou atualizar o motor de rede..."; Flags: runhidden waituntilterminated
Filename: "{app}\vextn-connect.exe"; Parameters: "install-watchdog"; Flags: runhidden waituntilterminated
Filename: "{app}\vextn-connect.exe"; Description: "Abrir vextn Connect"; Flags: nowait postinstall skipifsilent

[UninstallRun]
Filename: "{app}\vextn-connect.exe"; Parameters: "uninstall-watchdog"; Flags: runhidden waituntilterminated; RunOnceId: "RemoveWatchdog"
