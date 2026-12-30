# Fetchly: notes for the next session

Fetchly is a Windows download manager: an Avalonia app with a Go download engine, modelled on XDM (Xtreme Download Manager, https://github.com/subhra74/xdm). This file says where things stand and what to build next. Read it before starting work.

## Project layout

| Path | What it is |
|---|---|
| `Fetchly/Fetchly/` | The app: Avalonia 12, .NET 10, MVVM (CommunityToolkit). `Dialogs/` (DownloadFilesDialog, SettingsDialog), `ViewModels/` (MainViewModel, JobRowViewModel), `Services/ApiService.cs` (talks to the engine), `Settings/AppSettings.cs`. |
| `mediadetect/` | The engine, Go. `cmd/mediadetectd` is the background service the app starts; `cmd/mediadetect` is a command-line tool for testing. `download/` holds the download engine, `server/` the HTTP API and jobs, `plugins/` the detection (yt-dlp and others). API reference: `mediadetect/docs/API.md`. |
| `installer/` | `build.ps1` (full installer), `build-update.ps1` + `FetchlyUpdate.iss` (update package), `releases/<version>.json` (file record of each release). |
| `Design/` | An HTML design mock of the app. |

The app talks to the engine over `http://127.0.0.1:<port>/v1/...`: `scan`, `downloads` (create, list, get, pause, resume, cancel, delete), `events` (live progress), `settings`.

## Build, test, release

- Engine tests: `cd mediadetect; go test ./...`. Set `MEDIADETECT_TRACE_SLOW=1` to print `[retry]`, `[race]`, `[steal]` and `[rates]` traces.
- Real-download check with the CLI tool: build `./cmd/mediadetect` to the scratchpad, then set `DENO_PATH`, `YTDLP_PATH` and `FFMPEG_PATH` (the exes are in `mediadetect/`) and run `md.exe -get 2+8 -o <dir> https://www.youtube.com/watch?v=7UcAM2-tg7o` (720p plus audio, about 60 MB). The user's line does about 650 KB/s.
- **Releases ship as an update, not a full installer.** Bump `<Version>` in `Fetchly/Fetchly/Fetchly.csproj`, then run `powershell -ExecutionPolicy Bypass -File installer\build-update.ps1`. The result is `installer\out\Fetchly-Update-<ver>.exe`, about 5 MB. The full installer (`build.ps1`) is only for first installs.
- Current version: **1.0.36**, built 2026-12-30, installed and confirmed by the user (see its entry below; the GitHub release is the user's upload). Last release: **1.0.35** (2026-12-25: queues + popup names, spaces in names, Chrome bubble hidden; the update applies to 1.0.13 or later; the first automatic update from 1.0.34). **Releases:** https://github.com/KareemAlAhmed/Fetchly. `AppUpdater.DefaultFeed` = `https://github.com/KareemAlAhmed/Fetchly/releases/latest/download/latest.json`. The repo is public (made so on 2026-12-21; it must stay public, since installed copies download without signing in). Release v1.0.35 is live with both assets (2026-12-25; v1.0.34 before it); checked from here: same bytes as built, signature verified. GitHub's API can answer with a stale copy for about a minute after an upload. Each release is a GitHub release tagged `v<version>` with two assets, `Fetchly-Update-<version>.exe` and `latest.json`, from `installer\out`, uploaded by the user (no `gh` CLI here). 1.0.34 itself must be installed by hand (1.0.33 has the placeholder address); 1.0.35 was the first automatic update: the user confirmed it updated itself from 1.0.34 and works (2026-12-25). `.gitignore` (new) keeps `keys/` and `*.pem` out if the source is ever pushed.
- **The user also has IDM installed,** with its "IDM Integration Module" extension in Edge (it loads even in a fresh test profile). It catches browser downloads too, so it competes with Fetchly's take-over. Browser tests: start the test Edge with `--disable-extensions-except=<browser-extension> --load-extension=<browser-extension>`, or IDM grabs the test downloads (it once saved a test file to Downloads\Compressed and added it to IDM's list).

## Rules

- XDM is GPL-3.0. Take its ideas and its UI as a model; never copy its code.
- Don't kill processes by name on this machine; stop only the ones you started.
- Python isn't installed. Use the Edit tool, or Go/PowerShell, for scripted edits.

## Where the download engine stands (done)

- 1.0.1–1.0.3: deno for YouTube, rescue of slow requests, IDM-style dynamic segmentation (8 connections by default, settable 1–16 in Settings).
- 1.0.4: a video and its audio download together and show as one file.
- 1.0.5 (stage 1): a 403 while data is flowing counts as a connection limit, not an expired link. yt-dlp's chunk size is used per format. Video and audio share one connection pool, audio first.
- 1.0.6 (stage 2):
  - One retry policy: give up only after 15 s with no data at all and several failures in a row.
  - HLS/DASH use the shared connections over HTTP/1.1.
  - Tail racing for plain files, and racing of slow stream segments.
  - A "No data for N s. Still trying…" notice on the row.
- 1.0.11 (2026-12-17), after the user said scans are slow and speed unreliable:
  - **Stalled links are refreshed, not restarted.** A traced YouTube download ran at ~610 KB/s to 94%, then googlevideo stopped answering ("timeout awaiting response headers"), and the yt-dlp fallback started over from 0 at ~100 KB/s. Now `download.Stalled` / `NeedsFreshLink` (network errors, 5xx, 429) send a resumable download back to the server (`Options.RefreshLinks`), which re-scans the page and continues from the temp files (`server/refresh.go`, up to 3 refreshes; the last run may still fall back to yt-dlp). Test: `TestStalledLinkIsRefreshedMidDownload`.
  - **Faster scans of player sites.** `detect.EarlyDetector`: yt-dlp runs first for known hosts (`plugins/ytdlp.go` `earlyHosts`) and the page is not fetched when it finds media (the 1.3 MB YouTube page cost 2–5 s on the user's line). `player_skip=webpage` was tried: it breaks extraction (0 formats), don't use it.
  - **yt-dlp folder build.** The one-file yt-dlp.exe needs ~1.35 s just to start (it unpacks itself); the folder build (`yt-dlp_win.zip`) ~0.5 s. `Services/YtDlpTool.cs` fetches it from GitHub's latest release into `%LOCALAPPDATA%\Fetchly\tools\yt-dlp-<version>\` (SHA2-256SUMS checked, `.ok` marker when it works) on the daily update check, and `Prepare()` prefers it, from the next app start. GitHub downloads are slow on the user's line (minutes for 20 MB).
  - yt-dlp itself still takes 3.5–7 s on YouTube; that is YouTube's own requests.
- 1.0.12 (2026-12-17), the user still saw 22 KB/s on a YouTube download. Measured: the line does ~560 KB/s steadily (Cloudflare, one connection); Fetchly got 540–570 KB/s on the 60 MB test video with 4 and with 8 connections (no difference); on the user's small video yt-dlp alone got 313 KB/s for the video stream, so YouTube's per-video serving varies. A "tls: bad record MAC" error showed up once (corruption on the user's Wi-Fi/ISP path). Changes: response-header timeout 30 s → 12 s (`download.DefaultHTTPClient`), so a dead googlevideo link is refreshed sooner; the yt-dlp folder-build fetch waits until no download is running (it took 6 minutes from GitHub and competed with the user's download).
- 1.0.13 (2026-12-17): **scan prefetch from the popup.** When the popup opens on a YouTube video, `background.js` `prefetch()` posts `/browser/v1/prefetch {page_url}`; `server/prefetch.go` starts a plain scan (at most 2 running, kept 4 min) and `handleBrowserScan` / `handleScan` take it (waiting if it still runs) for the same plain URL. Measured: scan 6.8 s cold → 1.3 s when ⤓ is clicked 4 s after opening the popup. Test: `TestBrowserPrefetchIsReusedByTheHandoff`. The user must reload the unpacked extension (version 1.0.3) for it. The user asked why XDM scans faster: XDM's extension usually has the stream addresses already (no scan); its paste-a-link path uses youtube-dl/yt-dlp like Fetchly.
- 1.0.14 (2026-12-17): **faster YouTube scans + scanning New download + focused progress window.** Measured: the user's slow scans (20 s+) came from (a) Windows Update (DoSvc) using most of the line during testing, and (b) yt-dlp 2026.12.12 downloading YouTube's 2.5 MB player script on every run (it writes no cache) to solve the JS challenge with deno. Fix: `detect.YouTubeQuickClient = "visionos"`; `plugins/ytdlp.go` scans YouTube with `--extractor-args youtube:player_client=visionos` first (no player script, no deno, still 1080p + direct links: 5.4 s vs 33.7 s) and repeats with the default clients only if no video was found; `download.ViaYtDlp` uses `visionos,default` for YouTube so format ids from a quick scan resolve. App: a URL (paste/Detect or hand-off) opens `NewDownloadViewModel.Scanning(...)` immediately (indeterminate bar, fields disabled), `Fill()` fills it when the scan lists one file, `GiveWayToList()` closes it for the multi-file list, `ScanFailed()` shows the error. `Started` records `_progressToShow`; after the New download window closes `RunNewDownload` calls `OpenProgressFor(id, focus: true)` (Activate + Topmost toggle) so the progress window comes to the front. UI-tested: dialog after 0.5 s, filled in after 10 s, progress window in the foreground.
- 1.0.15 (2026-12-17): **speed limit + clipboard watching** (items 1–2 of Next work 3). Engine: `download/speedlimit.go`, a global `SpeedLimit` (bytes/s, 0 = off, minimum `MinSpeedLimit` 8 KB/s). It is applied on the connections `DefaultHTTPClient` dials (`limitedDial` wraps `net.Conn` reads), not by wrapping the transport, because `rangeClient` needs a plain `*http.Transport`. Each read takes at most a tenth of a second's worth and books its bytes in arrival order, which shares the limit fairly between connections. A change ends the waits booked at the old rate. yt-dlp downloads get `--limit-rate` at their start. Scans and ffmpeg-fetched streams are not limited. API: `PUT /v1/settings {speed_limit}` (fields optional now; `bad_speed_limit`), flag `-speed-limit`. Tests: `TestSpeedLimitCapsAllConnectionsTogether` (512 KB at 256 KB/s ≈ 2 s over 4 connections), `TestSpeedLimitLiftedMidDownload`, `TestSpeedLimitSetting`. App: Settings → "Speed limit" (No limit, 50 KB/s … 10 MB/s; `AppSettings.SpeedLimitKB`, passed to the engine at start by `CoreProcess`); "Limited to …" under the total speed. `Services/ClipboardWatcher.cs` polls `GetClipboardSequenceNumber` every 0.5 s and reads text only on a change. It offers links to files (video/audio/archives/programs/pdf/epub by extension) and to video pages on YouTube, Vimeo, Dailymotion, TikTok, Instagram, X, Facebook, Twitch and SoundCloud; other links are ignored. `MainViewModel.OnLinkCopied` skips the link when an add-download dialog is open (`_addDialogs`) or a Fetchly window is active, then brings the main window forward (`BringForward`, shared with the browser hand-off) and opens the scanning New download. Setting "Open New download when I copy a download link" (`WatchClipboard`, on by default). UI-tested: an ordinary link opened nothing; a YouTube link opened New download; a 50 KB/s limit held a download at 16–43 KB/s.
- 1.0.16 (2026-12-17): **browser logins (cookies)**, item 4 of Next work 3. Measured on the user's PC: `yt-dlp --cookies-from-browser` fails for chrome/edge ("Failed to decrypt with DPAPI", Chrome's app-bound encryption, yt-dlp issue 10927) and for opera while it runs ("Could not copy Chrome cookie database"), so the cookies come from the extension. **The user chose "browser actions only"**: cookies leave the browser only with a hand-off the user makes. The engine never asks for them, because anything grabbing port 9614 could then pull logins. Pasted and clipboard links get no login. A pull bridge would need a one-time pairing code; it was offered and not chosen then (done in 1.0.29 at the user's request). Extension 1.0.4: `siteCookies(url)` (chrome.cookies for the site's domain and subdomains) is sent as `cookies` with `kind: "page"` hand-offs (popup button, right-click "Find videos"). Engine:
- 1.0.17 (2026-12-18): **scheduler + "when done"**, items 5–6 of Next work 3. Engine:
- 1.0.36 (2026-12-30): **right-click menus, multi-select, queue behaviour, small clips in the popup** (the user's second bug list). Extension 1.0.8: the user must reload it.
  - **Queues did "nothing" on Start/Stop.** The activity log showed why: the user put paused downloads in a queue (they stayed paused and Start ignored them), and a download that was running when moved kept running in a stopped queue. Now (`server/queues.go`): moving a download to a queue makes it wait in that line; one that was running stops (`requeueRequested`, `queuedAt` = now) unless the queue runs and has a slot free (`roomInLocked`). A paused or failed one is lined up too, except in main (moving there is not a request to start). Start lines up the queue's paused, "later" and failed downloads (`lineUpQueue`). Main still always runs (no Start/Stop).
  - Bug found on the way: `startJob` never reset `requeueRequested`, so a download once stopped by its queue would go back to the line for ever on a real failure instead of failing.
  - **New downloads always go to Main** (`QueueChoices.DefaultIn`): the sidebar's queue is no longer the default in New download, Batch or "Download all".
  - **Selection** (`ViewModels/MainViewModel.Selection.cs`): the list is `SelectionMode="Multiple"`. The window owns the selection (`OnListSelection`, `SelectRequested` puts it back after `Refresh` moves rows). `SelectedRows` = all, `SelectedRow` = the one when exactly one is selected (details pane, its buttons), else null.
  - **Menus:** `MenuFor(rows)` returns `MenuCommand`s, only what every selected download can do (the user's rule); `MenuFor(QueueItem)` for the sidebar's queues (Start/Stop, Edit…, Delete, New queue…). `MainWindow.axaml.cs` turns them into a `MenuFlyout` (`ContextRequested`: mouse, Menu key, Shift+F10). "Move to queue" → New queue… makes one, shows it and moves them in. The queue bar's "Rename…" is "Edit…" for the user's own queues.
  - **Extension popup:** files of 1 MB or less are folded under "N small clips · Show" (all shown when there is nothing else), and do not count on the badge or go with "More formats". Order: the video the page shows (`findMainVideo` runs in the page's frames; marked "The video on this page"), streams, then files by size. A player fed by a script (blob:) with no stream found gives a "Page" row (Fetchly reads the page). The list's 100-item limit drops small clips first: a flood of previews used to push the real video off.
  - Tested: engine tests (`queues_test.go`, 4 new). UI: **Avalonia.Headless** in the scratchpad, the real MainWindow with real pointer and key input and a throwaway engine (own `-state`, `-browser-addr ""`, `MEDIADETECT_TOKEN`; `CoreProcess._starting` set by reflection). This works while the installed Fetchly runs, and nothing shows on screen. Extension: Edge `--headless=new` with a throwaway profile, driven over CDP from deno, local test pages. Not tried on real sites.
- 1.0.35 (2026-12-25): **queues + three bug fixes** (the user's list after using it a while). Extension 1.0.7 (new permission `downloads.ui`: the user must reload it).
  - Bug 1, popup showed an id instead of the name: `popup.js` ports `detect/names.go` (`meaninglessName`, `dropSiteName`); a meaningless file name shows the tab's title without the site name. Checked against Go's `MeaninglessName` on 16 names.
  - Bug 2, `%20` in New download's name: `server/browser.go` `baseName` percent-decodes (`url.PathUnescape`, only if valid UTF-8; slashes stripped after decoding, so `..%2F` can't climb); `dispositionName` gets it too; `background.js` `fileNameFrom` decodes `filename=`; the app's scanning title is `NameInLink(url)`. Test `TestBaseNameDecodesEscapes`. The user's exact link was not reproduced: ask for one if it persists.
  - Bug 3, Chrome's download bubble showed first: `background.js` hides the browser's download UI (`chrome.downloads.setUiOptions({enabled:false})`) while take-over is on, and shows it again while a download the browser kept is running (`keptRunning`). Not tried in a browser by me.
  - **Queues** (the user called them playlists; chose: name "Queues", Start/Stop button, independent limits, a built-in Main queue). Engine `server/queues.go`: built-in `main` (renamable, never stopped or deleted, limit = `max_active`) and up to 50 user queues {id `q…`, name ≤60, max 1–16, running}, saved to `<StateDir>/queues.json`. Jobs carry `queue` ("" = main; view says "main"); `schedule()` runs per queue, oldest `queuedAt` first, up to that queue's limit (0 while stopped). Stop sends the queue's running downloads back to queued keeping their place (`requeueRequested`; a manual pause wins). Deleting moves its downloads to main. `moveInQueue` reorders within the job's own queue. API: `GET/POST /v1/queues`, `PATCH /v1/queues/{qid}` {name,max} (main: name only), `POST /v1/queues/{qid}/start|stop`, `DELETE /v1/queues/{qid}`, `POST /v1/downloads/{id}/queue` {queue}, `queue` in `POST /v1/downloads`; "queues" event and snapshot field. The app-wide schedule (`/v1/queue/start|stop`) is unchanged and covers all queues. Tests `server/queues_test.go`.
  - App: sidebar QUEUES (+ makes one, `Dialogs/QueueDialog`), picking one filters the list to its line (running, then waiting in order) and shows a bar with Start/Stop, its own "at a time", Rename…, Delete; the header's "at a time" is the main queue's. Details pane: Queue picker moves the download. New download: "Add to" (shown once a user queue exists; defaults to the sidebar's queue; warns when it is stopped). Batch and "Download all" join the sidebar's queue. `Models/QueueInfo.cs` (`QueueChoices` feeds the pickers), `ViewModels/MainViewModel.Queues.cs`.
  - `Fetchly.csproj`: `IncludeSourceRevisionInInformationalVersion=false`, since git made the version "1.0.35+<commit>", which `build-update.ps1` could not parse.
  - The app UI was not run by me (the installed Fetchly was running); engine tests pass.
- 1.0.33 (2026-12-20): **start with Windows + close to tray** (items 1 and 2 of the user's follow-up list after 1.0.32).
  - `Settings/AppSettings.Startup.cs`: `LoadCloseToTray` (key `CloseToTray`, default on). `Autostart` (key `StartWithWindows`, default on) writes HKCU `...\CurrentVersion\Run` value `Fetchly` = `"<exe>" --background`; `Apply()` runs at each start, so the entry follows the exe. **Debug builds never write the Run key**, so a dev run cannot replace the installed copy's entry. The uninstaller removes the value (`installer\registry.iss`, formerly browserhost.iss).
  - `MainWindow.OnClosing`: with `CloseReason == WindowClosing` (X, Alt+F4) and CloseToTray on, it cancels and calls `Hide()` (the place is saved first). Real quits go through `desktop.Shutdown()` (CloseReason ApplicationShutdown): the tray's Quit, "When done: Close Fetchly" (which was `MainWindow.Close()` and would only have hidden it), and the update's restart.
  - Settings → STARTUP: two checkboxes with hints, plus an error line if the registry refuses.
  - **UI tests now:** closing the main window only hides it. A test must set `CloseToTray` to false in the backed-up settings, or quit some other way.
  - Not tested by me (the user's installed Fetchly was running); the user installed it and confirmed it works.
- 1.0.32 (2026-12-20): **a browser download opens only its dialog** (the user, after trying 1.0.31: "why should the Fetchly window also be open; just the New download dialog must appear").
  - `Dialogs/DialogHost.cs`: `ShowAsync(dialog, owner)` is modal over the owner, or, with no owner, stands alone: CenterScreen, in the taskbar, brought to front with a Topmost flash now and again after a Background-priority post. NewDownloadView and DownloadFilesView `ShowAsync` take `Window?`. An owned dialog drags its owner up when activated, and cannot show while the owner is minimized or hidden.
  - `MainViewModel.OpenDownloadDialog(link, handoff, alone)`: browser hand-offs (`OnBrowserRequest`) and the clipboard watcher (`OnLinkCopied`) pass `alone: true`. The dialog has no owner unless the main window is visible, active and not minimized. `BringForward` is gone.
  - `Program.cs`: `--background` sets `StartHidden`, so App assigns `desktop.MainWindow` in a dispatcher post, after the lifetime would have shown it. One instance per session: Mutex `Local\Fetchly.App`. A second start sets the event `Local\Fetchly.Show` and exits (a `--background` one just exits); `App.ListenForShowRequests` shows the window. Note that the dev build and the installed one share these names.
  - `App.AddTrayIcon`: Avalonia TrayIcon (Assets/fetchly.ico). A click or "Open Fetchly" calls `App.ShowMainWindow`; "Quit" closes the main window if shown, else `Shutdown`. Closing the main window still quits.
  - fetchly-host starts Fetchly with `--background`.
- 1.0.31 (2026-12-20): **every browser download goes to Fetchly** (the user: "every download on the browser must be done through Fetchly"). Replaces the old "browser monitoring", which took only some file types and gave up when Fetchly was closed.
  - Extension 1.0.6 (`background.js`, "every browser download goes to Fetchly"): `chrome.downloads.onDeterminingFilename` is the hold. The browser cannot finish a download until the listener calls `suggest`, however fast its bytes come. A pause in `onCreated` lost that race: a 2 MB file from a local server was complete before the pause landed. `takeOver` pauses (to save bandwidth), makes sure Fetchly is up (`fetchlyUp`), sends `kind: "download"` (25 s timeout), then cancels and erases the browser's item; `suggest` is called only for downloads the browser keeps. It keeps `blob:`/`data:`/`filesystem:` downloads, the extension's own, and anything Fetchly refuses or cannot be started for. The last kept download and the reason go to `storage.session.lastKept`, shown in the popup under the switch, now named "Send browser downloads to Fetchly" (storage key still `monitor`, default on). The popup also has a "Start Fetchly" button when Fetchly is not running (op `start`).
  - Starting Fetchly: the native messaging host `mediadetect/cmd/fetchly-host` (Go, built by build.ps1 into `mediadetect\fetchly-host.exe`, shipped as `core\fetchly-host.exe` with `core\fetchly-host.json`, whose path is relative and whose allowed_origins lists only our extension id). One message `{"op":"start"}`: if no Fetchly.exe is running (toolhelp snapshot by name, since Fetchly has no single-instance guard), it starts `..\Fetchly.exe` with CREATE_BREAKAWAY_FROM_JOB (retrying without it if the job forbids breakaway). Registered by `installer\browserhost.iss` (included by Fetchly.iss and FetchlyUpdate.iss) under HKA `Software\{Google\Chrome, Microsoft\Edge, BraveSoftware\Brave-Browser, Chromium}\NativeMessagingHosts\com.fetchly.host`, uninsdeletekey. Opera reads Chrome's key. The extension waits up to 30 s for `hello` to report the window; downloads arriving together share one start.
  - Engine: `server/probe.go` `probeDownload`. For `kind: "download"`, `handleBrowserSend` first fetches the link once with the browser's headers and `Range: bytes=0-0` (15 s). An error status, or `text/html` when the browser did not expect a page, gives 422 `not_fetchable`, and the extension resumes the browser's own download. This covers forms posted to the server, one-time pages and logins the cookies do not carry. The answer fills in the name (Content-Disposition, filename* first), type and size. Test: `TestBrowserDownloadIsCheckedFirst`.
  - Tested in a real Edge (throwaway profile, extension loaded unpacked, host registered in HKCU and removed after; `scratchpad/edgetest2.ps1`, `scratchpad/dlsite` on 127.0.0.1:47500, `edgewatch.js`/`edgecdp.js` read the worker through `--remote-debugging-port`). With Fetchly closed, a download started Fetchly in 1.7 s; the engine probed the link, the New download dialog showed the file (2.1 MB) and the browser kept nothing. A `blob:` download stayed in the browser, with its reason noted. Known limit: a single-use link is spent by the probe.
- 1.0.30 (2026-12-20): **Fetchly updates itself** (user's choices: GitHub Releases; download quietly, then ask; repo not made yet).
  - Feed: `latest.json` = {"feed": base64(inner JSON {version, file, size, sha256, min_from, published, notes}), "sig": base64(ECDSA P-256 ASN.1 over SHA-256(inner))}. Made by `installer\tools\signfeed` (Go; `-genkey` once, done: **`keys\update-signing-key.pem`, never shipped; losing it means no installed copy accepts updates**), called as step 5 of `build-update.ps1` (`-Notes`).
  - App: `Services/AppUpdater.cs`: `DefaultFeed` (GitHub `releases/latest/download/latest.json`; the `UpdateFeed` setting overrides it for tests), public key embedded, https only (http only to loopback). `CheckAsync` verifies the signature and ignores versions ≤ current (no downgrade). The update file is a bare `.exe` name resolved next to the feed. `DownloadAsync` → `%LOCALAPPDATA%\Fetchly\updates`, size cap, SHA-256 must match, the `.part` is deleted on any failure, older updates deleted. `StartInstallAsync` re-hashes, then runs it `/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /RELAUNCH=1 /LOG=…\install.log` (shell execute: an all-users install asks for admin itself); the app then shuts down (the engine stops; downloads resume after).
  - `FetchlyUpdate.iss`: `[Run]` entry with `Check: Relaunch` (`{param:RELAUNCH|0}` = 1) and `runasoriginaluser`, so Fetchly opens again after a silent update, not as admin. **Not tested with a real install** (it would replace the user's installed copy); the first real update exercises it.
  - `MainViewModel.AutoUpdateAppAsync` once a session at the first health load, if `AppAutoUpdate` (default on) and a day since `AppUpdateLastCheck`; `CheckAppUpdateAsync` downloads and shows the update bar (row 2 of MainWindow, under the problem banner): "Fetchly x is ready to install." + notes, Later / Restart to update. Too old for the update (`min_from`): the bar says to use the full installer. Settings → TOOLS → Fetchly: version, Check for updates (automation name "Check for Fetchly updates"), progress, Restart to update, "Download Fetchly updates automatically".
  - Tested (`scratchpad/updatetest.ps1`, `scratchpad/servedir` on 127.0.0.1:47400, `scratchpad/fakeupdate` notes its arguments): tampered update → refused, nothing kept; forged feed → "not signed by Fetchly"; older version → "1.0.29 is the newest"; good release found automatically, same bytes, bar with notes; Restart to update → Fetchly and its engine exited, the update ran with the arguments above. Bugs found and fixed on the way: a sync-over-async hash check deadlocked the UI thread; a failed download kept its `.part`, and a late progress report hid the error.
- 1.0.29 (2026-12-20): **paired browser bridge: logins for pasted links** (the user asked for it after 1.0.28; in 1.0.16 they had chosen "browser actions only", and the bridge was the offered follow-up).
  - Design (`mediadetect/server/bridge.go` header comment): the extension keeps a WebSocket to `GET /browser/v1/bridge` on the browser port (Chrome 116+ keeps the service worker alive while a WebSocket is used; it pings every 20 s, an `alarms` alarm reconnects every 30 s). Pairing code: 16 random bytes, base32, groups of five, made in the app, copied into the extension popup. K = SHA-256("fetchly-pair-v1:"+code). Mutual proof per connection: engine `challenge` Ne → extension `hello` Nx + HMAC(K,"x|Ne|Nx") → engine `welcome` HMAC(K,"e|Nx|Ne") (or `error` bad_code/not_paired). Then `cookies` requests {id,url,ask,why} → cookies or error none/not_allowed/denied/timeout. A program without the code gets nothing either way (squatting the port, or posing as the extension).
  - **The extension decides**: a site's cookies (`siteCookies`) go out only for a site the user always allowed (`loginSites` in chrome.storage.local), or after its own question window (`approve.html`: Allow once / Always allow for <site> / Don't allow; buttons wake 1 s after it shows or gets focus, like ClickGuard; closing = no; 70 s = timeout). So a stolen code cannot reach sites the user never allowed, which keeps Chrome's app-bound cookie encryption meaningful.
  - Engine: `scanPasted` (used by `POST /v1/scan` and the one-step `POST /v1/downloads {url}`; not for hand-offs or prefetch): first a quiet request (ask=false, 3 s); without cookies, scan; if nothing was found and a warning has `detect.LoginNeeded`, ask with the window (75 s) and scan again. Refusals become a first warning (`bridgeRefusal`). Returned cookies are filtered to the asked site (`detect.SameSite`). Off when browser logins are off. `PUT /v1/settings {pairing}` (400 `bad_pairing`), GET shows `bridge`: off/waiting/connected, never the code. `MEDIADETECT_PAIRING` env at start (unset after reading). Minimal RFC 6455 in `server/ws.go` (no dependency). Activity log: "browser bridge: …" (paired, connected, asked, used/denied), never cookies.
  - App: `Settings/AppSettings.Pairing.cs` (`BrowserPairing`, DPAPI; `NewPairingCode`), `CoreProcess` env, `ApiService.SetPairingAsync` / `GetBridgeStatusAsync`, `MainViewModel.ApplyPairingAsync` / `BridgeStatusAsync`. Settings → BROWSER → "Logins for links you paste": Pair with the browser / New code, Unpair, the new code with Copy (shown once), a status line polled every 1.5 s while Settings is open (`WatchBridge`).
  - Extension 1.0.5: popup section "Logins for links pasted in Fetchly" (paste code → Pair; status; always-allowed sites with Remove; Unpair).
  - Tests: `server/bridge_test.go` (wrong code refused, web page Origin refused, the engine's proof, settings never show the code, new code drops the connection, unpair; denied → reason; allowed → rescan with only the site's cookie; always allowed → one scan, no question; browser logins off → not asked). End to end (`scratchpad/bridgetest.ps1`): the real background.js under deno (`scratchpad/fakeext/run.js` stubs the chrome APIs and answers the question window), the real engine, a fake yt-dlp that wants a login (`scratchpad/fakeytdlp`): deny → "you chose not to share", always → video found with the cookie, then no question; a wrong code → bad_code; an impostor server with a wrong proof got no answer. UIA (`scratchpad/pairtest.ps1`): Pair → Copy → the extension paired with the copied code → "connected" in 2 s; DPAPI in settings.json; reopened shows no code; Unpair. **Not tried:** a real Chrome (the question window's look, the service worker staying alive for hours).
- 1.0.28 (2026-12-20): **extension gaps** (Firefox skipped: the user's choice).
  - **HLS/DASH with the browser's headers.** `detect/replay.go`: `ReplayHeaders(p, c, url)` = the headers of the observed request to that URL (Cookie, Referer, User-Agent, Origin, Authorization: the extension's KEEP_HEADERS), else the hand-off's cookies for it (`CookieHeader`). `Client.GetWith` sends them (Get = GetWith nil). `plugins/hls.go` and `dash.go` fetch playlists with them and put them on every variant; a master's quality on another host gets `HeadersFor(h, from, to, cookies)`: with cookies, the ones for that host; without, Cookie and Authorization only on the same site (`SameSite`: same host or same last two labels, three under co.uk-style). Download side: `download.at(v, url)` moves headers the same way for quality playlists, segments, keys and DASH single files. Tests: `plugins/replay_test.go`, `detect/replay_test.go`.
  - **Picked files stay apart.** `MediaItem.Picked` (sniffed, `r.Wanted`): never merged by `mergeSameTitle`, a picked image is its own row (not hidden or lumped with page pictures), and with more than one picked file they keep their own names instead of the page title (a lone picked file with a meaningless name still takes it). A picked request without a browser file name is named from the link. Before, "Grab all links" gave every file the page title and folded same-type files into one row as "qualities". Sniffed skips HLS/DASH manifests (`isManifest`): the stream is listed by HLS/DASH, not also as an "Other file".
  - **File list = picker.** `DownloadFilesViewModel`: each row has a tick (`IsChecked`, all ticked at first), type filters (`Filters`: "All (n)" plus one per type when there are two or more; `PickFilter` hides other rows via `IsShown`), Select all / Select none (shown rows), and "Download selected (N)" / "Download later" (ticked, shown, not started). The type label comes from the engine kind (`FileRowViewModel.GroupOf`: Video, Audio, Image, Document, Compressed, Program, Other file) instead of lumping program/file under Documents; the row icon is `Icons.ForKind` (new `Icons.Program`; ForKind now knows archive and program, also in the main list).
  - Tested with UIA (`scratchpad/pickertest.ps1`, test site `/files/*` and `/locked/*`): 8 links of 7 types gave 8 rows and the right filters; Video (2) → untick one → "Download selected (1)" started only that file, then the button was disabled; All showed 6, Select none 0, Select all 7. A cookie-locked HLS stream handed off with the browser's Cookie opened New download with its qualities, and the master, the 720p playlist and both segments were fetched with the cookie (the remux of the fake segments failed, as expected).
- 1.0.27 (2026-12-19): **virus check after download** (XDM's antivirus option, done the browser way).
  - `Services/VirusCheck.cs`. Mode **Windows** (the default): `IAttachmentExecute::Save` (CLSID 4125DD96-…, on its own STA thread, client GUID 5b8f0a8e-…). It asks the registered antivirus to scan and writes the Mark of the Web (Zone.Identifier, ZoneId=3, ReferrerUrl/HostUrl = the page). Failure codes are read as Chrome reads them: E_FAIL = threat, INET_E_SECURITY_PROBLEM = blocked by policy; a missing file = removed. Mode **Program**: Fetchly writes the mark itself (`MarkFromInternet`, quietly skipped off NTFS), then runs the scanner with the arguments (`{file}` replaced; without it, the quoted path goes last). Exit 0 = clean, otherwise a problem with the code; a missing file = removed; 15-minute limit. Mode **Off**.
  - Engine: the job view has `page` (`pageOnly(opts.PageURL)`: scheme, host and path only, no query or fragment, so tokens and signed links stay on the server). Test: `server/page_test.go`.
  - App: `MainViewModel.CheckForVirusesAsync` runs when a row becomes completed during the session (all downloads, not only watched ones), at most 2 at a time. Row: `VirusText`, `IsVirusChecking`, `IsThreat`, `BlocksOpening` (a threat, or a risky type such as exe/msi/zip/iso/docm still being checked). Download complete shows the result, and Open is disabled while `BlocksOpening`; the details panel shows it; `OpenRowFile` refuses. A threat also shows a notice. Settings → SAFETY: Windows' antivirus (recommended) / this program (path, Browse…, arguments, default `"{file}"`) / Don't check (`VirusCheck`, `VirusProgram`, `VirusArgs`).
  - Download complete: "Don't show this again" moved to its own line (the Checksum button had squeezed it).
  - Tested with UIA. Windows mode: a test-site and a real internet download said "Checked for viruses: nothing found." and got ZoneId=3 with the page minus its `?token=…#…`. A fake scanner (`scratchpad/fakescan/scan.cmd`, exit code from FAKESCAN_CODE): exit 2 showed the problem, Open was disabled, the details panel said so, and Open file refused; exit 0 showed "Checked with scan: nothing found." and wrote the mark. The arguments arrived as set. **Not tested:** a real threat (EICAR would raise a Defender alert on the user's PC).
- 1.0.26 (2026-12-19): **checksum**. App only.
  - `Services/Checksums.cs`: `ComputeAsync` reads the file once (4 MB blocks, `FileShare.ReadWrite|Delete`) and feeds MD5, SHA-1, SHA-256 and SHA-512 side by side (`Parallel.ForEach` per block), with progress and cancel. `ParseExpected` finds the checksum in pasted text: a hex word ("SHA256:<hex>", "<hex>  file.iso", any case), hex in groups ("AB:CD…", "abcd efgh…"), or Base64 ("sha256-…"). The kind comes from the length (32/40/64/128 hex).
  - `Dialogs/ChecksumDialog` (not modal): the four checksums with Copy buttons, and a "Checksum from the download page" box (automation name "Checksum to compare"). The box is pre-filled when the clipboard holds just a checksum. The verdict says whether it matches, and the compared row is outlined green (`Fx.Ok`) or red (`Fx.Err`). Opened from the details panel ("Checksum…", for any completed row; `MainViewModel.ChecksumCommand` / `OpenChecksum(path)`) and from Download complete ("Checksum").
  - New icons: `Icons.Shield`, `Icons.Copy`.
  - Tested with UIA: a test-site download, then Checksum from Download complete. A clipboard MD5 was pre-filled and matched. All four Copy values equal `Get-FileHash`. "SHA256: " + uppercase, a sha1sum line, SHA-512 in groups and Base64 matched; one changed digit did not; "hello world" was refused.
- 1.0.25 (2026-12-19): **proxy**.
  - Engine: `detect/proxy.go` holds one proxy (`SetProxy`, `Proxy`, `ProxyShown` without the password). `init` sets `http.DefaultTransport.Proxy = ProxyFor`, so every Go client uses it: scans and size checks use the default transport, and downloads use clones of it (the function reads the current value, so clones made earlier follow changes). Loopback hosts are never proxied. Schemes: http, https, socks5, socks5h (a bare host:port means http).
  - yt-dlp: `YtDlpArgs` always passes `--proxy` (the URL, or "" so it never picks up Windows' proxy by itself). ffmpeg (`FetchStream` only, the other ffmpeg runs are local): `-http_proxy` for an http proxy; with SOCKS it fails with `ErrFFmpegSOCKS` instead of going around the proxy.
  - API: `PUT /v1/settings {"proxy": "..."}` (400 `bad_proxy`); GET shows it without the password. At startup it comes from the `MEDIADETECT_PROXY` environment variable (unset after reading; invalid = fatal, so the app validates first), never a flag. Activity log: "proxy: http://user@host:port" at start and on change, never the password.
  - Errors: `proxyProblem` rewords proxy failures (Go's proxyconnect, SOCKS, 407, yt-dlp's "Unable to connect to proxy") to "Could not get through the proxy host:port: …. Check Settings → Proxy." Failed jobs get code `proxy_failed`, and scans too; proxy warnings sort first.
  - App: `Settings/AppSettings.Proxy.cs` (`ProxyMode` System/None/Manual, `ProxyChoice.Problem()`, `EngineProxy`, `SystemProxy` = `HttpClient.DefaultProxy.GetProxy` for a typical site, which follows Windows settings including PAC; SOCKS from Windows is not used). The password is stored as "dpapi:" + base64 (CryptProtectData, current user). Manual SOCKS5 is sent as socks5h, so DNS goes through the proxy. Settings → CONNECTION: Windows settings (default) / No proxy / This proxy (HTTP or SOCKS5, host, port, user, password, Apply). The engine connection (`ApiService.MediaClient`, the shutdown client) uses `UseProxy = false`. The yt-dlp updater uses `AppSettings.ProxyHandler()`.
  - Also: the file list, New download and the progress window showed raw API replies ("API error 502: {json}"); they now use `ApiService.Describe`.
  - Tested: `detect/proxy_test.go` (parsing, args, a real HTTP proxy and a minimal SOCKS5 server, both with a login, wrong password → 407, a transport cloned before the change follows it) and `server/proxy_test.go`. End to end with `scratchpad/testproxy` (an HTTP proxy that requires a login) driven through Settings with UIA: a download went through it, the wrong password gave the proxy message, a restart kept it, and the password appeared in neither settings.json nor the log. yt-dlp with `--proxy` and a login checked directly.
- 1.0.24 (2026-12-19): **click guard: the cause of "downloads started alone"**.
  - Found with the activity log: in hand-off test runs where nobody meant to press anything, New download's Download fired after 2.5 s, 9 s, 26 s and 263 s. The added log detail said "mouse click": a real mouse press reached the button. The user was at the PC (the cursor moved during the runs), working in other apps. A dialog that comes up by itself (`BringForward`: Show + Activate + a Topmost toggle on the main window) sits over the app the user works in, and a click meant for that app presses the button under it. In real use, scans of 5–20 s (before 1.0.23) made New download, and then the file list with **Download all**, appear while the user was already clicking around the page: "it tries to download every media".
  - Fix: `Behaviors/ClickGuard.cs`, as in Firefox's download dialog: for 1 s after a window opens or is activated, presses on Buttons (tunnel PointerPressed) and Enter/Space are swallowed. Attached in New download, Download files, File exists, Download complete and Batch. Tested with posted WM_LBUTTONDOWN/UP (the real cursor is not moved): a click 0.44 s after the window appeared, with Download enabled, did nothing; the same click 4 s later started the download. Not tested: the case where another app had the focus (testing it would take the focus away from the user).
  - Log: New download says "Enter or Space key", "mouse click" (also touch/pen; a press seen in the last 3 s), or "pressed with no key or click in the window, via <Avalonia frames>" (`ApiService.InputPath`, e.g. UI Automation). The app's engine shutdown is tagged "Fetchly closing".
  - Note for UIA tests: `WindowPattern.Close` or `WM_CLOSE` on the main window while a dialog is open is not a cause (a false lead from the runs above).
- 1.0.23 (2026-12-19): **instant scans for files picked in the browser** (user: "scanning took ~5 s, IDM/XDM don't").
  - Cause: a `media`/`links`/`download` hand-off already carries the file's address, but `ScanPage` ran every detector and waited for all, yt-dlp included, on the page address. yt-dlp needs 1.5–2.4 s just to start, and took 22.7 s on an ordinary page where it found nothing. IDM/XDM use the address the browser saw and only check its size.
  - Fix: `plugins/ytdlp.go` `pickedInBrowser` returns no items when an observed request is `Wanted` (set only for non-`page` hand-offs). YouTube (popup "page" item), right-click "Find videos" (`page`) and pasted links still use yt-dlp. Test: `TestYtDlpSkipsFilesPickedInTheBrowser`.
  - Measured on the local test site: the hand-off went from send to scanned in 0.3 s (16 s before).
  - In that run, the activity log showed "New download: Download (click, 263.2 s after it opened)". No script clicked it, so someone at the PC probably did. That is also the likely explanation of the 2 "unexplained" earlier runs. The user was asked.
- 1.0.22 (2026-12-19): **activity log**, to catch "downloads started alone".
  - File: `%LOCALAPPDATA%\Fetchly\logs\activity.log` (`ApiService.ActivityLogPath`, passed to the engine as `-log` by `CoreProcess`). It rotates at 2 MB to `activity.log.old`. Settings → Tools → "Activity log" → "Open log" selects it in Explorer.
  - Engine (`server/activity.go`, `s.note`): engine start/stop, "window connected", every non-GET request with the action that sent it, browser sends (kind, host, tab title, item count; also a send with no window open), scans (item/choice counts), added downloads (id, name, folder, choice, on_exists, subtitles, action), removals, and each job's start and end state plus its error. Tests: `activity_test.go`.
  - App: the action is carried in the `X-Fetchly-Origin` header from an AsyncLocal scope, `using var _ = ApiService.Because("...")`. Tagged: New download's Download / Download later (Enter or Space key vs click, and seconds after the dialog opened), the file list's Download all / later / row button, Batch, Cancel/Pause/Resume/Remove/Move/Cancel all/Clear finished/Schedule, Link bar Detect, Browser hand-off <id>, Clipboard watcher, "File already there" answers. A request without a tag logs "by: no action named", which is the clue to look for.
  - Checked live: a browser hand-off logged the send, the scan "by: Browser hand-off <id>", and the stop. **Next:** when the user sees downloads start alone again, ask for the log.
- 1.0.21 (2026-12-19): **names from the page** (user report: non-YouTube downloads were named like an id).
  - Cause: the popup's ⤓ sends `kind: media` with the stream link and the tab title but no HTML, so the old `<title>` fallback had nothing, and the name came from the link (`master`, an id). Sniffed names from the browser could be junk too.
  - Fix: `detect.Page.Title` (from the hand-off's `page_title`, via the internal `scanRequest.title`). `detect/names.go`: `bestPageTitle` = tab title, else og:title/twitter:title, else `<title>`, with a trailing " - Site" / " | Site" dropped when it names the host (`siteLabel`, co.uk/com.eg aware). A non-image item takes it when `MeaninglessName(title)`: empty, generic words (videoplayback, master, index, …), numbers, ids (letters+digits ≥ 8 chars, random case like dQw4w9WgXcQ, hex runs). Tests: `detect/names_test.go`, `server/names_test.go`.
  - **"Downloads started alone" (fixed in 1.0.24, see there)** (user: after the popup's ⤓ on a non-YouTube page, rows appeared in Fetchly's list and ran). No code path starts a download without a click (rows come only from New download, the list's buttons/Download all, Batch). Reproduced with a local test site (`scratchpad/testsite`, a hand-off POSTed to 9614 with the extension Origin and `X-Fetchly-Extension: 1`) and an API trace: 2 early runs started a download and removed 4 completed rows (unexplained, possibly someone at the PC); 5 later runs, including a slow 16 s scan, were correct. Waiting for the user's details (site, steps).
- 1.0.20 (2026-12-18): **queue reordering + remembered window place**.
  - **Queue order (engine):** the downloads waiting to start (queued, or paused with `later`) start in `queuedAt` order. `POST /v1/downloads/{id}/move {"to": top|up|down|bottom}` (`server/reorder.go`) permutes the `queuedAt` values among them under `schedMu` (equal times are spread by 1 ns first), publishes the changed jobs and calls `schedule()`. 409 `job_not_waiting`, 400 `bad_move`. The view has `queued_at` only for waiting jobs. A later job gets `queuedAt` when created, and `enqueue` keeps it when the schedule starts it, so the order set while waiting holds. Test: `reorder_test.go`.
  - **Queue order (app):** `JobRowViewModel.SetQueuePlace` (from `Refresh`) shows "Queued · 2" / "Later · 2". The Queued filter now lists every waiting download (later ones too), sorted by place. The details panel has "2 of 3 waiting to start" with Top / Up / Down / Bottom buttons (`MoveCommand`, icons `ToTop`, `ChevronUp`, `ToBottom`). `Refresh` puts the selection back after moving rows (the ListBox dropped it).
  - **Window place:** `Views/MainWindow.axaml.cs` restores the last normal place (pixels) and size (DIPs) plus the maximized flag (`AppSettings.MainWindow` = "x,y,w,h,max|normal"), unless the title-bar area would be off every screen. A new place counts only once the window is still normal 0.4 s later, because maximizing moves and resizes it before `WindowState` changes. Saved in `OnClosing`.
  - Tested with UIA: move/resize → reopen at the same place; maximized → reopens maximized and un-maximizes to the saved place; three Batch "later" downloads moved with Top and Down.
- 1.0.19 (2026-12-18): **duplicate names + subtitles**.
  - **Duplicate names:** `POST /v1/downloads` takes `on_exists`: `rename` (default, "name (1).ext"), `overwrite` (downloads under a free name and renames over the old file only once complete, `job.replace`; a failed download never costs the old file; if the old file is locked, a note says it was saved under the numbered name), or `ask` (409 `file_exists` with the name and folder in the message). `jobStore.claimed` counts only unfinished jobs: a finished job's file is covered by the on-disk check, so Overwrite works on a file that is still a row in the list.
  - App: Settings → "When the file is already there" (`AppSettings.OnExists`: Add a number / Overwrite / Ask me). In Ask mode, `StartFn` catches `ApiService.IsFileExists` and shows `Dialogs/FileExistsDialog` (Cancel / Overwrite / Add a number), then sends again; Cancel keeps New download open (`OperationCanceledException` is caught silently). Batch and "Download all" never ask (`ManyOnExists`: ask → rename).
  - **Subtitles:** `plugins/ytdlp.go` parses yt-dlp `subtitles` (every language, not live_chat) and `automatic_captions` (only the spoken language: the `-orig` key, else `language`; skipped when written subtitles exist in that language) into `MediaItem.Subtitles` (`detect.Subtitle{Lang, Name, Auto}`, no URLs). The scan view shows them per item. The download request takes `subs` (keys checked against the scan, `bad_subs`).
  - The job runs `download.FetchSubtitles` (yt-dlp `--skip-download --write-subs --write-auto-subs --sub-langs ... --convert-subs srt -P <outDir>\.fetchly-subs-<id>`) alongside the download, waits for it after the file is done (10–20 s on YouTube; the row sits at 100% meanwhile), then `PlaceSubtitles` moves them to `<name>.<lang>.srt` (the -orig mark dropped). Notes report missing languages. Stopped with the download if it fails.
  - App: New download has a "Subtitles" row (None + languages, automatic ones marked) shown only when the video has some; the last language is remembered (`AppSettings.SubtitleLang`, base language, None remembered too).
  - Tested: engine tests (`onexists_test.go`, `subtitles_test.go` with the test binary as a fake yt-dlp, plugins/download tests), a real YouTube download with English SRT, and UIA checks of the Subtitles row and the Ask dialog.
- 1.0.18 (2026-12-18): **batch download + converter**, items 8 and 10 of Next work 3. App only; the engine is unchanged.
  - **Batch:** `Services/BatchLinks.cs`: `Expand(pattern with one *, from, to, digits)` takes numbers or letters, pads with zeros ("007" as From implies 3 digits), and allows at most 1000 links. `FromText` takes the http(s) links of pasted text, each once.
  - `Dialogs/BatchDialog` has two modes, "Numbered address" and "List of links", with a live preview and its error. Each link is scanned (`ScanLinkAsync`), three at a time. The first video/audio/other item goes to its category folder with `select: "best"`. "Download all" starts them; "Download later" marks them later, for the schedule. No progress window per file.
  - The dialog closes when all were added; otherwise it lists each failed link with its reason.
  - Entry points: the "Batch" button in the link bar, or pasting several links into the link bar and pressing Detect.
  - **Converter:** `Services/Converter.cs` uses the bundled `core\ffmpeg.exe`:
    - `ProbeAsync` parses `ffmpeg -i` for the duration and codecs (mjpeg/png cover art is not counted as video).
    - MP3: libmp3lame `-q:a 2`.
    - M4A: copy when the sound is AAC, else aac 192k.
    - MP4: remux when the streams are H.264 (+AAC), else libx264 veryfast crf 21 + aac 160k with faststart.
    - Progress comes from `-progress pipe:1` out_time_us.
    - The output goes next to the input, numbered when the name is taken; the original is kept.
    - Cancel kills that ffmpeg and deletes the partial file.
  - `Dialogs/ConvertDialog` is not modal. It shows format cards (MP4 only for files with video), progress, then Open / Show in folder. Closing it stops a conversion.
  - The "Convert…" button is in the details panel of a finished video/audio row (`JobRowViewModel.CanConvert`).
  - Checked against the real ffmpeg on generated clips: WebM VP9/Opus to MP3, M4A and MP4; MP4 to M4A by copy and MP4 by remux; cancel leaves no file. UI-tested: two pasted links opened Batch and both downloaded; three missing numbered links were listed as failures; mov_bbb.mp4 converted to MP3 in 0.4 s.
  - Bug fixed during testing: a late `Progress<T>` report overwrote "Done"; late reports are now ignored.
  - Testing note: the dev build shares `%LOCALAPPDATA%\Fetchly\engine` with the installed app. Do not test while the installed Fetchly runs, or both engines write the same list.
  - A job's `later` mark is set by "Download later" (`paused: true`) and by a schedule stop, and cleared by any resume. It is shown as `later` in the job view and kept in saved jobs.
  - `server/queue.go`: `POST /v1/queue/start` resumes paused jobs marked later; `POST /v1/queue/stop` marks and pauses running and queued jobs. Jobs paused by hand are never touched.
  - Test: `TestScheduleStartsAndStopsTheQueue`.

  App:
  - `Services/Scheduler.cs`: `Schedule` (On, Start/Stop "HH:mm", Days bitmask by DayOfWeek, AfterRun) is saved as JSON under `Schedule` in settings.json.
  - `ScheduleClock.Tick` gives Start or Stop. A stop at or before the start means the next morning. Opening the app inside a run starts it. With no stop time, a run counts as on until midnight. A stop only ends a run the schedule began, and turning the schedule off mid-run does not stop anything. Checked with a scratch console (overnight, weekdays, no stop, opened mid-run).
  - `MainViewModel.ScheduleTick` runs every 20 s and at once after a Settings change (`ScheduleChanged`). A start that resumed anything arms `WhenDone` with the schedule's AfterRun.
  - "When done" (Do nothing / Sleep / Shut down / Close Fetchly) is a combo in the list header. It is one-shot and not saved; it resets after it acts or is cancelled.
  - `CheckWhenDone`: nothing running or queued, and a download completed since it was armed, shows `Dialogs/WhenDoneDialog` (a 60 s countdown, topmost, Cancel by default, "… now").
  - The actions: `SetSuspendState` (powrprof) for sleep, `shutdown.exe /s /t 0` to shut down, closing the main window for Close Fetchly.
  - Rows show "Later"; the sidebar shows "Schedule starts today at 02:00" or "Schedule on until 08:00". Settings → SCHEDULE has a checkbox, start/stop text boxes with validation, day toggle buttons (`ToggleButton.day`) and the after-run choice.

  UI-tested with "Close Fetchly" as the action: the "Later" row started at its scheduled minute, completed, and the countdown closed Fetchly. Sleep and shut down were not run, for safety.
  - `detect/cookies.go`: `Cookie`, `CookieHeader`, `WriteCookieFile` (Netscape temp file, removed after yt-dlp exits), `LoginNeeded`, `SaysLoginNeeded`.
  - Per-scan `detect.Client.Cookies`; `Variant.Cookies` carries the login through the job, the saved jobs and the refresh.
  - `plugins/ytdlp.go`: YouTube's quick look stays without cookies (visionos cannot use them). If it says "sign in" and no login came, the scan stops with the LoginNeeded hint, with no slow second look. With a login, the usual clients run with `--cookies`. Other sites use the login from the start.
  - Format links on the same site get a `Cookie` header; `ViaYtDlp` takes the cookies.
  - `server`: `browserSend.Cookies` goes to `scanRequest.cookies` (never from the API). `doScan` puts the LoginNeeded warning first, which is the one the app shows. A prefetched scan that found nothing is not reused by a hand-off that brings cookies. `PUT /v1/settings {browser_logins}`; flag `-no-browser-logins`.
  - App: Settings → Browser → "Use my browser login for videos that need one" (`AppSettings.BrowserLogins`, on).
  - Tests: `TestYtDlpSaysWhenALoginIsNeeded`, `TestYtDlpUsesTheBrowserLogin`, `TestYouTubeQuickLookGoesWithoutTheLogin` (the test binary is the fake yt-dlp, `FAKE_YTDLP=1`), `TestBrowserLoginGoesWithThePage`, `TestCookieHeaderMatchesLikeABrowser`.
  - Checked against the real YouTube: the age-restricted video `Tq92D6wQ1mg` without a login gives the hint. Not tested with a real signed-in browser (the user must reload the extension and try).

---

## Next work 1: browser extension (first, before any dialog)

Status: first version built on 2026-12-17 (Fetchly 1.0.7), waiting for the user to try it in a real browser. The user decided the extension comes before the dialogs, and that its popup, modelled on XDM's "Integration Module" popup, is the way to pick from several files.

### What exists (1.0.7)

- **`browser-extension/`** (Manifest V3; build.ps1 copies it to the app folder; Settings > Browser shows the folder and how to load it):
  - `background.js` watches each tab's requests for media and keeps a list per tab in `chrome.storage.session`, with the count on the icon badge. YouTube's chunked requests are skipped; on a YouTube video page the popup lists the video itself (a "page" item, address without playlist), which Fetchly reads with yt-dlp.
  - It also runs browser monitoring (`downloads.onCreated`: pause, ask Fetchly, then cancel or resume) and the right-click menu items "Download with Fetchly" and "Find videos on this page".
  - `popup.*` is the XDM-style popup.
  - The extension id is `lmhffmjgjabmlbeefkjaahaibeglklgh`, fixed by `key` in manifest.json. The private key is `keys/browser-extension-key.pem`, needed only for store publishing; never ship it.
- **Engine `server/browser.go`:**
  - The port is `127.0.0.1:9614` (daemon flag `-browser-addr`).
  - `POST /browser/v1/hello` and `POST /browser/v1/send` (kind: media, page, links or download).
  - A send becomes a *handoff*: the engine publishes a `browser` event `{id, url, title, kind}` on `/v1/events`, and the window scans it once with `POST /v1/browser/{id}/scan`.
  - Requests the user picked are marked `wanted`, so the sniffed plugin lists them whatever the file type (document, archive, program, file; `detect.KindOfFile`) and names them by the browser's file name.
  - Tests are in `server/browser_test.go`.
- **App:** `DownloadManager.BrowserRequest` leads to `MainViewModel.OnBrowserRequest`, which brings the window forward and opens the DownloadFilesDialog with the handoff's scan.

### Known gaps / next steps

- Not yet tried in a real browser.
- **Chrome's Local Network Access prompts:** fine in practice (the extension has host permissions); revisit only if a user sees one.
- HLS/DASH headers, kind labels and the links picker: done in 1.0.28.
- **Firefox:** skipped for now by the user's choice (2026-12-19). It needs `browser_specific_settings`, and the engine would have to allow the `moz-extension://` origin.

### Popup (the user's reference screenshot, XDM's popup)

```
 Fetchly                                        [ 6 ]
 ───────────────────────────────────────────────────
  [▶]  Free 4K Stock Videos & Full HD Video      ⤓
       Clips to Download
       MP4  25.5 MB
  [▶]  ...                                        ⤓
 ───────────────────────────────────────────────────
     More formats      │      Clear list
 ───────────────────────────────────────────────────
  Grab all links for this page...
  Browser monitoring                          [ on ]
```

- **List:** the media found on the current tab (from the requests the page made, such as video/audio files, HLS and DASH manifests), newest first. Each row has an icon, the title, a format badge, the size, and a download button. The toolbar icon shows the count as a badge.
- **Download (⤓):** sends that item to Fetchly, which opens the New download dialog (or, until that dialog exists, starts it).
- **More formats:** sends the whole page to Fetchly for a full scan (yt-dlp etc.), to choose a quality.
- **Clear list:** forgets what was found on this tab.
- **Grab all links for this page:** lists every downloadable link on the page to pick from (a batch download).
- **Browser monitoring:** when on, normal browser downloads (by file type) go to Fetchly instead.

### Talking to Fetchly

The engine accepts only loopback requests with its secret token, on a random port, and refuses any request with an `Origin` header (that is, from web pages). So the extension can't use the main API.

**Decided by the user (2026-12-17):**

- **A fixed local port, like XDM** (not native messaging).
- **Browsers:** Chrome, Edge and Opera. All three are Chromium, so one Manifest V3 extension covers them; Firefox comes later.
- **Install:** load unpacked for now (Developer mode). Fetchly installs the extension folder; no store publishing yet.

**Design of the browser port:**

- The engine opens a second listener on `127.0.0.1:9614`, a separate small API under `/browser/v1/...`. 9614 rather than XDM's 8597, so both can be installed at once.
- **Websites must not be able to use it.** Every request must:
  - be a POST,
  - carry the custom header `X-Fetchly-Extension: 1` (a web page can't send that cross-origin without a CORS preflight, which the port never approves),
  - come from `Origin: chrome-extension://<our id>`. The id is fixed by the `key` in the extension's manifest, so it is the same in every Chromium browser.
- The Host header must be loopback (DNS-rebinding defence).
- No CORS headers are ever sent.
- When Fetchly isn't running, the port is closed; the popup says "Fetchly is not running".

The engine already takes a page handover from a browser: `POST /v1/scan` with `page: {body, content_type, observed: [{url, mime, size, headers}]}`, cookies included.

---

## Next work 2: the download dialogs, modelled on XDM

Status: started 2026-12-17, after the browser extension (working in 1.0.9). Order: New download, then Progress, then Download complete, with an update after each. For several files, the extension's popup (above) is the picker.

**Decided by the user (2026-12-17):**

- **Flow:** when a scan finds one file (a YouTube video, say), the New download dialog opens directly, with a Quality dropdown. When it finds several, today's list stays, and each row's download button opens New download for that file.
- **Categories:** Video, Music, Documents, Compressed, Programs, Other. Each saves into its own folder inside the download folder (`Downloads\Fetchly\Video`, ...). Each folder can be changed in Settings, and "+" adds a custom category (name, colour, folder).
- **Progress window:** opens by itself when a download starts, like XDM. A Settings switch turns this off, and double-clicking a row opens it.
- **Preview ▶:** opens the link (the video's page or the file) in the browser.

### 1. New download dialog — DONE in 1.0.10

Built 2026-12-17, shipped as `Fetchly-Update-1.0.10.exe`; tried on a real link (the file landed in `Downloads\Fetchly\Video`). Waiting for the user's feedback. What exists:

- **Engine:** `POST /v1/plan` (name, ext, kind, size of a scan + select); `POST /v1/downloads` takes `name` (the user's file name, made safe; `bad_name` if nothing is left) and `paused` ("Download later"). Detect kinds now include document, archive, program, file.
- **App:** `Dialogs/NewDownloadDialog/` (view + `NewDownloadViewModel`), `Settings/Categories.cs` (6 built-ins + the user's own, stored as JSON under the `Categories` setting; `ForFile` picks by extension, then by kind), recent folders in `AppSettings` (at most 8), Settings has a Categories section (change folder / Default / remove own / add).
- **Flow:** `MainViewModel.OpenDownloadDialog` sets `DownloadFilesViewModel.OpenNewDownload`; a scan with one file sets `SingleFile` and closes the list, then New download opens. A row's button opens New download over the list. "Download all" / "Download all later" put each file in its category's folder (no dialog).
- **Not done:** "Don't capture from this web page" (needs a per-site skip list in the extension).

Original spec:

It must look and work like XDM's "New download" dialog (the user's reference screenshot):

```
 New download
 ───────────────────────────────────────────────────────────
   File      [ Stock Videos & Full HD Video Clips.mp4      ]   [ ▶ ]
   Category  [ ● Video                               ⌄ ] [+]  5.2 MB
   Save to   [ C:\Users\...\Downloads\Video          ⌄ ] [📁]
             🖴 Free space 35.0 GB
             Don't capture from this web page            (link)
 ───────────────────────────────────────────────────────────
   Segments  [ 8 ⌄ ]                    [ Cancel ]  [ Download ]
```

- **File:** the file name, editable, with its extension.
- **Category:** a dropdown with a colour dot per category (Video, Music, Documents, Compressed, Programs, Other), plus a "+" button that adds a category. Choosing a category changes "Save to" to that category's folder. This needs the categories feature (see the gap list).
- **Save to:** an editable dropdown with recent folders, plus a browse button (reuse `Dialogs/FolderPicker.cs`).
- **Free space:** for the drive of "Save to", updated when the folder changes.
- **Right side:** the file size (or "Unknown" or an estimate) and a ▶ preview button for media. The preview could open the link or play the first part; decide with the user.
- **"Don't capture from this web page":** only means something once the browser extension exists. Hide it until then, or show it only for downloads that came from the extension.
- **Segments:** connections for this download (1, 2, 4, 8, 12, 16). It defaults to the Settings value, and `ApiService.StartDownloadAsync` already sends `conns`.
- **Buttons:** Cancel and Download. "Download later" (adds to the queue without starting) belongs here too once that exists.
- **How it fits today's flow:** today, pasting a link scans the page and `DownloadFilesDialog` lists every file found, each with a quality picker. Keep that list for pages with several files. For a single file, or after picking one row, show this dialog. Ask the user whether a multi-file pick should go straight to the queue or open this dialog for each file.

### 2 and 3. Progress window and Download complete — DONE in 1.0.11

Built 2026-12-17 (`Fetchly-Update-1.0.11.exe`), tried in the dev build. `Dialogs/ProgressDialog/` (non-modal, one per download, follows the row's `JobRowViewModel`; Hide / Cancel / Pause / Resume / Show in folder / minimise) and `Dialogs/CompleteDialog/` (Open, Open folder, Close, "Don't show this again"). `MainViewModel`: `Started()` watches downloads started from a dialog and opens the progress window for New download starts (not for "Download all"); `OpenProgressCommand` (double-click a row; a finished row opens the file); `OnRowStateChanged` closes the window when the download completes or is cancelled and shows Download complete. Settings has two check boxes (`AppSettings.Load/SaveShowProgress`, `Load/SaveShowComplete`). Not done: XDM's per-connection segment strip (needs the engine to report pieces).

Also in 1.0.11: a YouTube scan (one video + its sound track, same title) counts as one file, so New download opens directly; the sound's options join the Quality list as "Audio only · …".

Original spec:

### 2. Download progress window (one per download, like XDM's)

- **Header:** file name and icon. Below it: "Downloaded 12.4 MB of 60.6 MB (20%)", speed, time left, and a status line (connecting, downloading, the retry or "No data" notice).
- **Progress bar.** XDM also shows a strip with one segment per connection, filled as each part arrives. That needs the engine to report the pieces (start, current position, end, per connection) in the job view or events. That's a new API field from `download/ranges.go`'s pieces; for streams, report segments done out of the total instead.
- **Buttons:** Pause/Resume, Cancel, and "Hide" (closes the window while the download continues).
- **Opening it:** it opens when a download starts (with a Settings option to turn that off), and again on double-clicking a row in the main list.

### 3. Download complete dialog

- It shows "Download complete", the file name, size, and folder.
- **Buttons:** Open (the file), Open folder (in Explorer, with the file selected), Close.
- **"Don't show this again"** checkbox, also available in Settings.
- It is triggered by the job's completed event from `/v1/events`.

---

## Next work 3: XDM features Fetchly lacks

Status (2026-12-20): everything below is done except the second half of 12 (saved usernames and passwords per site). Earlier notes: 1 (clipboard) and 2 (speed limit) done in 1.0.15; 4 (cookies) done in 1.0.16 for browser hand-offs, and for pasted links in 1.0.29 (bridge); proxy 1.0.25, checksum 1.0.26, virus check 1.0.27; 5–6 (scheduler, when done) done in 1.0.17; 8 (batch) and 10 (converter) done in 1.0.18; duplicate names and subtitles done in 1.0.19; 7 (categories) and 9 (download later) done in 1.0.10. The rest not started. These were checked against the code on 2026-12-17. The suggested order (not yet confirmed by the user) is 1–2 first (small, used every day), then 3, then 4–5. Ask the user which to start with.

**Biggest difference**
1. **Clipboard watching.** Copying a link offers to download it. On the should-have list too.
2. **Speed limit.** A global cap (and maybe one per download), set in Settings. The engine needs a shared rate limiter across connections.
3. **Browser extension:** now Next work 1 (above).
4. **Cookies and logins.** Use the browser's cookies so private or members-only content works (yt-dlp has `--cookies-from-browser`).

**Organizing and automation**

5. **Scheduler:** start or stop the queue at set times and on chosen days.
6. **When done:** shut down, sleep, or run a command once the queue finishes.
7. **Categories:** sort files into folders by type automatically. The dialog above needs this. The app has commented-out category code in `Services/DataCenter.cs` and `ApiService.cs`; check it before starting.
8. **Batch download:** a list of links, or a numbered pattern (`file[001-100].jpg`).
9. **Download later:** add to the queue without starting.

**Media extras**

10. **Converter:** turn a download into MP3 or another format with the bundled ffmpeg.
11. **Subtitles:** download them with the video (yt-dlp supports it).

**Settings and safety**

12. **Proxy settings,** and saved usernames and passwords per site.
13. **Duplicate names:** choose rename, overwrite or ask. Fetchly always renames today (`download.UniquePath`).
14. **After download:** a checksum check and/or an antivirus scan.

**The earlier should-have list** (reordering the queue, remembering the window size and position, a log file) is done: 1.0.20 and 1.0.22.
