; No online components. This source consumes only the checked local payload directory.
#ifndef PayloadRoot
  #error Define PayloadRoot pointing to the output of prepare_payload.py.
#endif
#ifndef ReleaseVersion
  #error Define ReleaseVersion for the exact editor candidate or preview.
#endif

[Setup]
AppId={{3F619537-EE36-4CBD-89C3-977AEB48DB95}
AppName=Swage Studio
AppVersion={#ReleaseVersion}
AppPublisher=Swage Studio
DefaultDirName={localappdata}\Programs\Swage Studio
DefaultGroupName=Swage Studio
DisableDirPage=yes
DisableProgramGroupPage=yes
UsePreviousAppDir=no
PrivilegesRequired=lowest
ArchitecturesAllowed=x64os
ArchitecturesInstallIn64BitMode=x64os
OutputBaseFilename=Swage-Studio-{#ReleaseVersion}-Windows-x64-Setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
MinVersion=10.0
CloseApplications=no
RestartApplications=no
UninstallDisplayIcon={app}\SwageStudio.exe
Uninstallable=yes

[Files]
Source: "{#PayloadRoot}\SwageStudio.exe"; DestDir: "{app}"; Flags: ignoreversion solidbreak
Source: "{#PayloadRoot}\swage_studio.zip"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadRoot}\swage_studio-extension.zip"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadRoot}\editor-payload.json"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PayloadRoot}\START-HERE.txt"; DestDir: "{app}"; Flags: ignoreversion isreadme
Source: "{#PayloadRoot}\studio-scripts\*"; DestDir: "{app}\studio-scripts"; Flags: ignoreversion recursesubdirs createallsubdirs

[Registry]
Root: HKCU; Subkey: "Software\Swage Studio"; ValueType: string; ValueName: "BlenderPath"; ValueData: "{code:SelectedBlender}"; Flags: uninsdeletevalue uninsdeletekeyifempty
Root: HKCU; Subkey: "Software\Swage Studio"; ValueType: string; ValueName: "ProfileMode"; ValueData: "{code:SelectedProfile}"; Flags: uninsdeletevalue uninsdeletekeyifempty

[Icons]
Name: "{group}\Swage Studio"; Filename: "{app}\SwageStudio.exe"; WorkingDir: "{app}"
Name: "{group}\Swage Studio Guide"; Filename: "{app}\SwageStudio.exe"; Parameters: "--guide"; WorkingDir: "{app}"

[Run]
Filename: "{app}\SwageStudio.exe"; Description: "Open Swage Studio in Blender"; WorkingDir: "{app}"; Flags: postinstall nowait skipifsilent unchecked

[Code]
var
  BlenderPage: TInputFileWizardPage;
  ProfilePage: TInputOptionWizardPage;

function InitializeSetup(): Boolean;
begin
  Result := not WizardSilent or
    ((ExpandConstant('{param:SwageEditorOnly|}') = '1') and
     (ExpandConstant('{param:ProfileMode|}') = 'isolated') and
     (ExpandConstant('{param:BlenderPath|}') <> ''));
end;

procedure InitializeWizard();
var Prior: String;
begin
  BlenderPage := CreateInputFilePage(wpWelcome, 'Choose Blender',
    'Blender must be installed separately.',
    'Choose the official 64-bit blender.exe from Blender 4.3 or later. Setup does not download Blender. Continue only if you trust this executable.');
  BlenderPage.Add('Installed Blender executable:',
    'Blender executable (blender.exe)|blender.exe', '.exe');
  if WizardSilent then
    BlenderPage.Values[0] := ExpandConstant('{param:BlenderPath|}')
  else if RegQueryStringValue(HKCU, 'Software\Swage Studio', 'BlenderPath', Prior) and
     FileExists(Prior) then
    BlenderPage.Values[0] := Prior;
  ProfilePage := CreateInputOptionPage(BlenderPage.ID, 'Choose your Blender profile',
    'Isolated Swage profile is recommended.',
    'Isolated mode loads the bundled Swage add-on separately from your personal Blender preferences. Personal mode uses your usual Blender and never installs the add-on into that profile for you.',
    True, False);
  ProfilePage.Add('Isolated Swage Studio profile (recommended)');
  ProfilePage.Add('Personal Blender profile (install and enable the add-on manually)');
  ProfilePage.Values[0] := True;
end;

function SelectedBlender(Unused: String): String;
begin
  Result := BlenderPage.Values[0];
end;

function SelectedProfile(Unused: String): String;
begin
  if (not WizardSilent) and ProfilePage.Values[1] then
    Result := 'personal'
  else
    Result := 'isolated';
end;

function ValidateChosenBlender(Chosen: String): Boolean;
var
  Validator: String;
  ExitCode: Integer;
begin
  Result := False;
  if (not FileExists(Chosen)) or (CompareText(ExtractFileName(Chosen), 'blender.exe') <> 0) or
     (Pos('"', Chosen) <> 0) then Exit;
  Validator := ExpandConstant('{tmp}\SwageStudio.exe');
  if not FileExists(Validator) then
    ExtractTemporaryFile('SwageStudio.exe');
  if not Exec(Validator, '--validate "' + Chosen + '"', ExpandConstant('{tmp}'),
      SW_HIDE, ewWaitUntilTerminated, ExitCode) then Exit;
  Result := ExitCode = 0;
end;

function NextButtonClick(CurPageID: Integer): Boolean;
begin
  Result := True;
  if CurPageID <> BlenderPage.ID then Exit;
  Result := ValidateChosenBlender(SelectedBlender(''));
  if not Result then
    MsgBox('Setup could not verify a supported 64-bit Blender. Choose a trusted Blender 4.3 or newer.', mbError, MB_OK);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Expected: String;
begin
  Result := '';
  Expected := ExpandConstant('{localappdata}\Programs\Swage Studio');
  if CompareText(AddBackslash(ExpandConstant('{app}')), AddBackslash(Expected)) <> 0 then begin
    Result := 'Swage Studio installs only to its own per-user folder.';
    Exit;
  end;
  if not ValidateChosenBlender(SelectedBlender('')) then
    Result := 'Setup cannot verify the selected official 64-bit Blender executable.';
end;
