; Fetchly installer (Inno Setup 6). Build it with build.ps1, which publishes the
; app into out\app first and then runs the Inno Setup compiler on this file.
;
; It installs for the current user by default (no admin prompt, into
; %LOCALAPPDATA%\Programs\Fetchly); the first page lets the user choose "all
; users" (Program Files) instead. Both work: yt-dlp updates itself in a copy in
; the user's profile, never in the install folder.

#define AppName "Fetchly"
#define AppExe "Fetchly.exe"
#define SrcDir "out\app"
#define AppVersion GetStringFileInfo(SrcDir + "\" + AppExe, "ProductVersion")
#define FileVersion GetVersionNumbersString(SrcDir + "\" + AppExe)

[Setup]
; AppId identifies the app for upgrades and the uninstaller: never change it.
AppId={{1E7D19FB-4D61-42EC-8F16-E33101CE1A7B}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppName}
VersionInfoVersion={#FileVersion}
DefaultDirName={autopf}\{#AppName}
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
OutputDir=out
OutputBaseFilename=Fetchly-Setup-{#AppVersion}
SetupIconFile=..\Fetchly\Fetchly\Assets\fetchly.ico
UninstallDisplayIcon={app}\{#AppExe}
UninstallDisplayName={#AppName}
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
; Close a running Fetchly (and its download engine) before replacing its files.
CloseApplications=force
RestartApplications=no

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[InstallDelete]
; An upgrade replaces the whole app folder, so files an older version had and
; this one dropped do not linger. Downloads and settings live elsewhere.
Type: filesandordirs; Name: "{app}\*"

[Files]
Source: "{#SrcDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

#include "registry.iss"

[Icons]
Name: "{autoprograms}\{#AppName}"; Filename: "{app}\{#AppExe}"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExe}"; Tasks: desktopicon

[Run]
Filename: "{app}\{#AppExe}"; Description: "{cm:LaunchProgram,{#AppName}}"; Flags: nowait postinstall skipifsilent

[UninstallRun]
; Stop Fetchly and its engine so their files can be removed (/T: with its child processes).
Filename: "{sys}\taskkill.exe"; Parameters: "/F /T /IM {#AppExe}"; Flags: runhidden; RunOnceId: "StopFetchly"

[UninstallDelete]
; The app's own copy of yt-dlp. Settings, the download list and the downloaded
; files are kept, so a reinstall picks up where the user left off.
Type: filesandordirs; Name: "{localappdata}\Fetchly\tools"
