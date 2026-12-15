[Setup]
AppId=PresenceLink
AppName=PresenceLink
AppVersion={#AppVersion}
VersionInfoVersion={#AppVersion}.0
AppPublisher=Tymofii Saukh
AppPublisherURL=https://github.com/imnottimaq/PresenceLink
DefaultDirName={localappdata}\Programs\PresenceLink
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
DisableProgramGroupPage=yes
WizardStyle=modern
Compression=lzma2
SolidCompression=yes
OutputDir=..\dist
OutputBaseFilename=PresenceLink-{#AppVersion}-windows-x64-setup
CloseApplications=no
RestartApplications=no
LicenseFile=..\LICENSE

[Types]
Name: "custom"; Description: "Choose the role for this PC"; Flags: iscustom

[Components]
Name: "host"; Description: "Discord PC - the computer running Discord desktop"; Types: custom; Flags: exclusive
Name: "game"; Description: "Gaming PC - the computer running your games"; Flags: exclusive

[InstallDelete]
Type: files; Name: "{app}\GamingPC.exe"; Components: host
Type: files; Name: "{app}\DiscordPC.exe"; Components: game

[Files]
Source: "..\dist\DiscordPC.exe"; DestDir: "{app}"; Components: host; Flags: ignoreversion
Source: "..\dist\GamingPC.exe"; DestDir: "{app}"; Components: game; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\licenses\*-LICENSE.txt"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{userprograms}\PresenceLink"; Filename: "{app}\DiscordPC.exe"; Components: host
Name: "{userprograms}\PresenceLink"; Filename: "{app}\GamingPC.exe"; Components: game

[Run]
Filename: "{app}\DiscordPC.exe"; Description: "Start PresenceLink and show pairing code"; Components: host; Flags: nowait postinstall skipifsilent
Filename: "{app}\GamingPC.exe"; Description: "Start PresenceLink and pair with the Discord PC"; Components: game; Flags: nowait postinstall skipifsilent

[Code]
procedure RemoveOwnedStartup(Role, ExeName: String);
var
  Key, ValueName, Current, Path: String;
begin
  Key := 'Software\Microsoft\Windows\CurrentVersion\Run';
  ValueName := 'DiscordLANBridge' + Role;
  Path := ExpandConstant('{app}\') + ExeName;
  if RegQueryStringValue(HKCU, Key, ValueName, Current) and
    ((CompareText(Current, '"' + Path + '" --background') = 0) or
     (CompareText(Current, Path + ' --background') = 0)) then
    RegDeleteValue(HKCU, Key, ValueName);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  if not (WizardIsComponentSelected('host') or WizardIsComponentSelected('game')) then
    Result := 'Choose the role for this PC.'
  else if CheckForMutexes('Local\DiscordLANBridgeSupervisorHost,Local\DiscordLANBridgeSupervisorGame') then
    Result := 'Choose Quit bridge in the PresenceLink tray menu before installing.';
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then begin
    if WizardIsComponentSelected('host') then
      RemoveOwnedStartup('Game', 'GamingPC.exe')
    else
      RemoveOwnedStartup('Host', 'DiscordPC.exe');
  end;
end;

function InitializeUninstall(): Boolean;
begin
  Result := not CheckForMutexes('Local\DiscordLANBridgeSupervisorHost,Local\DiscordLANBridgeSupervisorGame');
  if not Result then
    SuppressibleMsgBox('Choose Quit bridge in the PresenceLink tray menu before uninstalling.', mbError, MB_OK, IDOK);
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then begin
    RemoveOwnedStartup('Host', 'DiscordPC.exe');
    RemoveOwnedStartup('Game', 'GamingPC.exe');
  end;
end;
