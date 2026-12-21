; Fetchly update (Inno Setup 6). Build it with build-update.ps1, which publishes
; the app, compares it with the previous release and puts only the files that
; changed into out\update\files (and the ones to remove into out\update\remove.iss).
;
; It updates an installed Fetchly in place: the same folder, the same install
; mode (for all users or just this one), the same uninstall entry. It does not
; install Fetchly where there is none; the full installer (build.ps1) does that.

#define AppName "Fetchly"
#define AppExe "Fetchly.exe"
#define AppIdText "{1E7D19FB-4D61-42EC-8F16-E33101CE1A7B}"
#define SrcDir "out\update\files"
#define FullApp "out\app"
#define AppVersion GetStringFileInfo(FullApp + "\" + AppExe, "ProductVersion")
#define FileVersion GetVersionNumbersString(FullApp + "\" + AppExe)
; MinVersion: the oldest installed version this update applies to (set by build-update.ps1).
#ifndef MinFrom
  #error MinFrom is not set: build this with build-update.ps1
#endif

[Setup]
; The same AppId as the full installer: this is what finds the installed app.
AppId={{1E7D19FB-4D61-42EC-8F16-E33101CE1A7B}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppName}
VersionInfoVersion={#FileVersion}
VersionInfoDescription={#AppName} {#AppVersion} update
DefaultDirName={autopf}\{#AppName}
UsePreviousAppDir=yes
DisableDirPage=yes
DisableProgramGroupPage=yes
DisableReadyPage=yes
; The installed mode is reused (an install for all users asks for admin rights again).
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
UsePreviousPrivileges=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
OutputDir=out
OutputBaseFilename=Fetchly-Update-{#AppVersion}
SetupIconFile=..\Fetchly\Fetchly\Assets\fetchly.ico
UninstallDisplayIcon={app}\{#AppExe}
UninstallDisplayName={#AppName}
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
; Close a running Fetchly (and its download engine) before replacing its files.
CloseApplications=force
RestartApplications=no

[Messages]
WelcomeLabel1=Update {#AppName} to {#AppVersion}
WelcomeLabel2=This updates the {#AppName} installed on this computer to version {#AppVersion}. Fetchly will be closed if it is running; downloads in progress are paused and can be resumed afterwards.%n%nYour settings, download list and downloaded files are kept.

[InstallDelete]
; Files the previous release had and this one dropped (none, usually).
#include "out\update\remove.iss"

[Files]
#if DirExists(SrcDir)
Source: "{#SrcDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs
#endif

#include "registry.iss"

[Run]
Filename: "{app}\{#AppExe}"; Description: "{cm:LaunchProgram,{#AppName}}"; Flags: nowait postinstall skipifsilent
; Fetchly's own "Restart to update" runs this silently with /RELAUNCH=1: open Fetchly again
; afterwards, as the user (not as administrator, for an install for all users).
Filename: "{app}\{#AppExe}"; Flags: nowait runasoriginaluser; Check: Relaunch

[Code]
const
  UninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{#AppIdText}_is1';

// The version of the installed Fetchly, or '' when there is none.
function InstalledVersion(): String;
begin
  Result := '';
  if not RegQueryStringValue(HKLM64, UninstallKey, 'DisplayVersion', Result) then
    if not RegQueryStringValue(HKCU, UninstallKey, 'DisplayVersion', Result) then
      Result := '';
end;

// True when Fetchly started this update itself (Restart to update) and wants to be opened again.
function Relaunch(): Boolean;
begin
  Result := ExpandConstant('{param:RELAUNCH|0}') = '1';
end;

function InitializeSetup(): Boolean;
var
  Installed: String;
  Have, Need: Int64;
begin
  Result := False;
  Installed := InstalledVersion();
  if Installed = '' then begin
    SuppressibleMsgBox('Fetchly is not installed on this computer, so there is nothing to update.' + #13#10#13#10 +
      'Install it with the full installer (Fetchly-Setup) instead.', mbError, MB_OK, IDOK);
    Exit;
  end;
  if not StrToVersion(Installed, Have) or not StrToVersion('{#MinFrom}', Need) then begin
    SuppressibleMsgBox('The installed Fetchly reports version "' + Installed + '", which this update cannot read.' + #13#10 +
      'Install {#AppVersion} with the full installer instead.', mbError, MB_OK, IDOK);
    Exit;
  end;
  if ComparePackedVersion(Have, Need) < 0 then begin
    SuppressibleMsgBox('The installed Fetchly is version ' + Installed + '; this update needs {#MinFrom} or later.' + #13#10#13#10 +
      'Install {#AppVersion} with the full installer instead.', mbError, MB_OK, IDOK);
    Exit;
  end;
  Result := True;
end;
