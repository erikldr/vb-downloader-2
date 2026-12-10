; Instalador do VB Downloader (Inno Setup 6, gratuito).
; Gere com: build.ps1  (ou ISCC /DVersao=2.0.0 instalador\vb-downloader.iss)

#ifndef Versao
  #define Versao "2.0.0"
#endif

[Setup]
AppId={{8C3F2A51-6D7E-4B8A-9C21-5E0F7A4D3B19}
AppName=VB Downloader
AppVersion={#Versao}
AppPublisher=Erik Rocha
AppComments=Download automático de A Voz do Brasil
DefaultDirName={autopf}\VB Downloader
DefaultGroupName=VB Downloader
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=..\dist
OutputBaseFilename=vb-downloader-{#Versao}-instalador
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
UninstallDisplayIcon={app}\vbd.exe
UninstallDisplayName=VB Downloader
CloseApplications=no

[Languages]
Name: "pt"; MessagesFile: "compiler:Languages\BrazilianPortuguese.isl"

[Tasks]
Name: "atalho"; Description: "Criar atalho na área de trabalho"

[Files]
Source: "..\dist\vbd.exe"; DestDir: "{app}"; Flags: ignoreversion

[INI]
Filename: "{app}\VB Downloader.url"; Section: "InternetShortcut"; Key: "URL"; String: "http://localhost:8765"

[Icons]
Name: "{group}\VB Downloader"; Filename: "{app}\VB Downloader.url"
Name: "{autodesktop}\VB Downloader"; Filename: "{app}\VB Downloader.url"; Tasks: atalho

[Run]
Filename: "{app}\vbd.exe"; Parameters: "instalar"; Flags: runhidden waituntilterminated; StatusMsg: "Instalando o serviço..."
Filename: "{app}\vbd.exe"; Parameters: "iniciar"; Flags: runhidden waituntilterminated; StatusMsg: "Iniciando o serviço..."
Filename: "http://localhost:8765/config"; Description: "Abrir a configuração agora"; Flags: postinstall shellexec nowait skipifsilent

[UninstallRun]
Filename: "{app}\vbd.exe"; Parameters: "desinstalar"; Flags: runhidden waituntilterminated; RunOnceId: "RemoverServico"

[UninstallDelete]
Type: files; Name: "{app}\VB Downloader.url"

[Code]
// Em atualizações, para o serviço antes de trocar o executável.
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Codigo: Integer;
begin
  Exec(ExpandConstant('{sys}\sc.exe'), 'stop VBDownloader', '', SW_HIDE, ewWaitUntilTerminated, Codigo);
  if Codigo = 0 then
    Sleep(4000);
  Result := '';
end;
