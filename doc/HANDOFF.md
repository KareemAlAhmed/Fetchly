# Fetchly: handoff for the next agent

Read this first, then `doc/CLAUDE.md`. That file holds the full history, with one entry per release and the reasons behind each decision. This file is the short version: where the project stands on 2026-12-30, the rules to keep, and what is open.

## What Fetchly is

Fetchly is a Windows download manager modelled on XDM, the GPL-3.0 download manager. You may take its ideas and UI, but never copy its code.

| Part | Where | Stack |
|---|---|---|
| App (windows, tray, dialogs) | `Fetchly/Fetchly` | Avalonia 12, .NET 10, CommunityToolkit.Mvvm |
| Download engine | `mediadetect/` (built as `core\mediadetectd.exe`) | Go, local HTTP API with a bearer token, SSE events at `/v1/events` |
| Browser extension | `browser-extension/` (Chrome/Edge, loaded unpacked, fixed ID `lmhffmjgjabmlbeefkjaahaibeglklgh`) | MV3 |
| Native messaging host | `core\fetchly-host.exe`, name `com.fetchly.host` | Go; starts Fetchly for the extension |
| Installer / updates | `installer/` | Inno Setup; signed update feed |

- **Repo:** https://github.com/KareemAlAhmed/Fetchly (public, branch `master`). It must stay public, because installed copies download updates without signing in.
- **Current version:** 1.0.36 (2026-12-30; extension 1.0.8), installed and confirmed by the user. The GitHub release is the user's upload: check it (see "Releases").
- **Before it:** 1.0.35, released and confirmed.
  - It was the first automatic update (from 1.0.34), and that worked.
  - Its extension was 1.0.7.

## State right now

- **Committed and pushed:** everything up to 1.0.36, on `master`. Commit only when the user asks.
- **Nothing is in progress.** 1.0.36 is done and confirmed. It answers their second bug list: right-click menus, multi-select, new downloads go to Main, queues that really start and stop, small clips folded in the popup. Details: the 1.0.36 entry in `doc/CLAUDE.md`.
- The bug list before that (1.0.35) is done and confirmed:
  - The popup showed ids instead of names.
  - Names had `%20` instead of spaces.
  - Chrome's download bubble appeared before Fetchly.
- **The Queues feature is done and confirmed.** See "Queues" below.
- **One small loose end.** On 2026-12-25 I renamed 33 old files in the user's `Downloads\Fetchly\Video` folder from `%20` to spaces, at the user's request.
  - Fetchly's saved list (`%LOCALAPPDATA%\Fetchly\engine\jobs.json`) may still point to the old names for those rows.
  - I offered to fix it. Fixing it needs Fetchly fully quit (tray → Quit), because the engine rewrites that file while running.
  - The user has not answered yet.

## What to offer next

The user drives work with "what's next". Offer these four, kept from earlier, in this order:

1. Tray extras: pause all, resume all, and the speed in the tray icon's tooltip.
2. Saved logins per site.
3. Firefox support. The user skipped it once before.
4. A speed limit for one download (today there is only a global one).

Also worth mentioning: the user has IDM with its Edge extension, which competes for browser downloads. Suggest turning IDM's browser integration off.

## Rules (keep all of these)

**Privacy**
- Never repeat the user's download titles or sites in chat, logs you write, or commits.
- Delete any screenshot that shows the download list.

**Releases** ship as an update, never as the full installer:
1. Bump `<Version>` in `Fetchly/Fetchly/Fetchly.csproj`.
2. Run `installer\build-update.ps1 -From 1.0.13 -Notes "..."`. It also signs `installer\out\latest.json`.
3. The user uploads `Fetchly-Update-<v>.exe` and `latest.json` to a GitHub release tagged `v<v>`. There is no `gh` CLI here.
4. Afterwards, check the public release:
   - It must not be a draft. This happened twice.
   - Both assets must be attached.
   - Both downloads must be byte-identical to `installer\out`.

   GitHub's API can serve a stale copy for about a minute.

**Secrets**
- Never ship or commit `keys/update-signing-key.pem` or `keys/browser-extension-key.pem`. `.gitignore` excludes `keys/` and `*.pem`.
- Remind the user to back up the signing key. Without it, no installed copy accepts updates again.

**Processes**
- Never kill processes by name. Stop only processes you started (by PID or a unique path).

**Tools**
- Python and Node are not installed.
- Go and deno (`mediadetect\deno.exe`) are available.
- Use the Edit tool, Go or PowerShell for scripted edits.
- In PowerShell, don't name a helper function `R` or any other built-in alias.

**UI tests**
- **Don't run the dev app while the installed Fetchly (`C:\Program Files\Fetchly`) is running.** It usually is running. Both builds share the mutex `Local\Fetchly.App` and the event `Local\Fetchly.Show`. Check first. The user installs and tests builds themselves.
- When you do test, script it with backups:
  - back up and restore `%APPDATA%\Fetchly\settings.json` and `%LOCALAPPDATA%\Fetchly\engine\jobs.json`;
  - move `%LOCALAPPDATA%\Fetchly\logs\activity.log` aside and back;
  - restore the clipboard;
  - delete test files.
- Since 1.0.33, closing the main window only hides it. In the backed-up settings, set `CloseToTray` to false, or quit through Shutdown.
- The user keeps using the PC during tests, so their real clicks can hit test windows. Prefer UI Automation and posted messages to moving the cursor.

- **To test the window while the installed Fetchly runs,** use Avalonia.Headless with a throwaway engine, as for 1.0.36 (how: its entry in `doc/CLAUDE.md`). Nothing shows on screen.

**Browser tests**
- Start Edge with `--disable-extensions-except=<ext> --load-extension=<ext>`. Otherwise IDM grabs the test downloads.

**Cookies**
- Cookies leave the browser only on hand-offs the user makes, or through the paired bridge.

**Updates**
- Don't install updates on the user's real install without consent.

## How to build and test

- **Engine tests:** `cd mediadetect; go test ./...`. All pass at 1.0.35.
- **App build:** `cd Fetchly/Fetchly; dotnet build -c Debug`. It has about 10 old warnings and none from recent work.
- **Version strings:** `IncludeSourceRevisionInInformationalVersion` is false in the csproj. Leave it. Otherwise git appends `+<commit>` to the version and `build-update.ps1` fails.

## Queues (1.0.35, changed in 1.0.36), in brief

- **Engine:** `mediadetect/server/queues.go`, tests in `queues_test.go`.
  - The built-in `main` queue can be renamed but never stopped or deleted. Its limit is the global `max_active`.
  - Each user queue has a name, its own limit (1–16) and Start/Stop.
  - The scheduler runs per queue, oldest `queuedAt` first.
  - Stopping a queue sends its running downloads back to the front of its line.
  - Since 1.0.36: a download moved to a queue waits in its line (one that was running stops, unless the queue runs and has a slot free), and Start also takes up the queue's paused and failed downloads.
  - Deleting a queue moves its downloads to `main`.
  - Queues are saved to `queues.json` next to `jobs.json`.
  - The API is listed in `doc/CLAUDE.md`, in the 1.0.35 entry.
- **App:**
  - `ViewModels/MainViewModel.Queues.cs`: the sidebar QUEUES list, a bar for the selected queue, and the Queue picker in the details pane.
  - `Dialogs/QueueDialog`.
  - `Models/QueueInfo.cs`: `QueueChoices` feeds the "Add to" picker in New download.
