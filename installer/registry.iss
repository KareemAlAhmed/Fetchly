; Included by Fetchly.iss and FetchlyUpdate.iss.
;
; The browser extension's native messaging host (core\fetchly-host.exe, described by
; core\fetchly-host.json), so the extension can start Fetchly when the browser has a download for it. Only Fetchly's own
; extension may use it (allowed_origins in the json). HKA: this user's keys for a
; per-user install, the machine's for an install for all users; the browsers read both.
; Opera reads Chrome's key.
[Registry]
Root: HKA; Subkey: "Software\Google\Chrome\NativeMessagingHosts\com.fetchly.host"; ValueType: string; ValueName: ""; ValueData: "{app}\core\fetchly-host.json"; Flags: uninsdeletekey
Root: HKA; Subkey: "Software\Microsoft\Edge\NativeMessagingHosts\com.fetchly.host"; ValueType: string; ValueName: ""; ValueData: "{app}\core\fetchly-host.json"; Flags: uninsdeletekey
Root: HKA; Subkey: "Software\BraveSoftware\Brave-Browser\NativeMessagingHosts\com.fetchly.host"; ValueType: string; ValueName: ""; ValueData: "{app}\core\fetchly-host.json"; Flags: uninsdeletekey
Root: HKA; Subkey: "Software\Chromium\NativeMessagingHosts\com.fetchly.host"; ValueType: string; ValueName: ""; ValueData: "{app}\core\fetchly-host.json"; Flags: uninsdeletekey
; Start with Windows: Fetchly writes this value itself (Settings > Startup, on by default, the
; current user's Run key, "Fetchly.exe --background"); the uninstaller only removes it.
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: none; ValueName: "Fetchly"; Flags: uninsdeletevalue