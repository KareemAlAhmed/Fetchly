# mediadetectd HTTP API (v1)

Start it: `mediadetectd -out C:\Downloads -state %LOCALAPPDATA%\Fetchly\engine -max-active 3 -exit-on-stdin-close`
It prints one line on stdout and nothing else:

```json
{"event":"ready","addr":"127.0.0.1:53211","port":53211,"token":"..."}
```

Every request needs `Authorization: Bearer <token>`. The `Host` header must be a loopback name, and requests carrying an `Origin` header (browsers) are refused. Errors always look like `{"error":{"code":"bad_url","message":"..."}}`.

Signed URLs and cookies never appear in any response; scan results are referred to by `scan_id` + row number.

## Quick path: pass a link, get a download

`POST /v1/downloads` `{"url":"https://...", "select":"best"}` (select optional, default `best`; also `out_dir`, `conns`, `engine`)
-> `202` with a job (below). Poll `GET /v1/downloads/{id}` or listen to `GET /v1/events`.
-> the job starts `queued` and runs as soon as fewer than `max_active` downloads are running (oldest in the queue first).

## Two-step path: show the quality list first

`POST /v1/scan` `{"url":"...", "probe":true, "show_images":false, "page":{...optional}}`
-> `{"scan_id","url","count","hidden_images","warnings","items":[{"kind","title","source","variants":[{"n","label","protocol","format","width","height","fps","codec","bitrate","size","has_audio","video_only","alts"}]}]}`

`expires_in_seconds` says how long the `scan_id` stays valid (set with `-scan-ttl`, default 1h). `warnings` lists plugin problems (e.g. `[yt-dlp] not found - plugin skipped`, or yt-dlp's own error text). If a video site returns only images, read this first.

Then `POST /v1/downloads` `{"scan_id":"...","select":"3"}` (or `"1+8"` for video+audio rows).

`page` (for browsers that already loaded the page): `{"body":"<html>","content_type":"text/html","observed":[{"url","mime","size","headers":{"Cookie":"..."}}]}`.

## Job object (what a download row is drawn from)

| field | meaning |
| --- | --- |
| `id` | job id |
| `state` | `queued`, `running`, `paused`, `completed`, `failed`, `cancelled` |
| `can_resume` | true when `POST .../resume` would continue it (paused, or failed) |
| `file_name` | the file's name (reserved when the job is created, so it never changes) |
| `kind` | `video`, `audio`, `image` (for the row icon) |
| `percent` | 0-100, one decimal; 100 when completed |
| `indeterminate` | true when the size is unknown (draw a busy bar) |
| `total_estimated` | true while `overall_total` is an estimate: HLS/DASH streams are sized from their length (playlist or manifest) and the bytes written so far; show it as "about" |
| `overall_done` / `overall_total` | bytes for the whole job, e.g. "355.2 MB of 740 MB"; total 0 = unknown |
| `speed` | bytes per second, smoothed; 0 when idle |
| `eta_seconds` | seconds left, -1 when unknown (draw "—"); based on a slower average than `speed` (the average since the first bytes, then about the last 15 s), so it stays steady when data arrives in bursts |
| `role`, `part`, `parts` | which file is downloading (video then audio) |
| `done`, `total` | bytes of the current part |
| `last_try` | when the latest attempt started (the "Last try" label) |
| `created`, `started`, `ended` | timestamps |
| `output`, `size`, `out_dir` | saved file path and size, folder (for "open folder") |
| `message` | latest status text, URLs removed |
| `notice` | while a running download waits to retry: why and for how long, e.g. "The server is busy. Trying again in 30 s." |
| `notes` | things the server decided, e.g. "row 3 has no audio; adding row 8" |
| `error` | `{code,message}` when failed; `code` is `link_expired` when the link died and no fresh one was found (resume tries again), else `download_failed` |

## Other endpoints

- `GET /v1/downloads` list; `GET /v1/downloads/{id}` one
- `POST /v1/downloads/{id}/pause` stops a running download and keeps what it has, or takes a queued one out of the queue (`409 job_not_running` otherwise)
- `POST /v1/downloads/{id}/resume` puts a paused or failed one back in the queue; it continues from where it stopped (`409 job_not_resumable` otherwise)
- `POST /v1/downloads/{id}/cancel` stops a running download, or discards a queued, paused or failed one; temp files are deleted
- `POST /v1/downloads/{id}/queue` `{"queue":"<id>"}` moves a download to the back of another queue's line. One that is downloading stops and waits there, unless that queue runs and has a slot free. A paused or failed one waits in line too, except in `main`, where it stays paused.
- `GET`/`POST /v1/queues`, `PATCH`/`DELETE /v1/queues/{qid}`; `POST /v1/queues/{qid}/start` runs a queue (its paused and failed downloads join the line too), `/stop` sends what it is downloading back to the line
- `DELETE /v1/downloads/{id}` removes a row that is not running (a paused or failed one's temp files go with it; `409 job_active` while running)
- `GET /v1/health` version and whether ffmpeg / yt-dlp were found
- `GET /v1/settings` -> `{"max_active":3}`; `PUT /v1/settings` `{"max_active":n}` (1-16) changes how many downloads run at once
- `POST /v1/shutdown` graceful stop: running downloads go back to `queued` and keep their temp files

## Live progress: `GET /v1/events` (Server-Sent Events)

First event is `snapshot` (`{"downloads":[...]}`), then `job` (state changes), `progress` (at most 4 per second per running job; same shape as the job object) and `removed` (`{"id"}`). A client that falls behind gets a fresh `snapshot`. `: ping` comments arrive every 15 seconds.

## Resuming and restarts

A download writes `<file>.part0.<ext>` (and `.part1` for separate audio) next to the final file, with a small `<temp>.resume` record of which 4 MB chunks are safely on disk, and how far each unfinished chunk got (it is saved every 2 seconds, after the file is flushed). Pausing, failing, or the engine stopping keeps them; `resume` fetches only the missing bytes. A connection that breaks mid-chunk is retried from the byte it reached. If the server's copy changed (different size, `ETag` or `Last-Modified`), the part starts over rather than mixing two versions. HLS and DASH streams are downloaded segment by segment without ffmpeg (AES-128 encrypted HLS included), and resume after the last segment saved. HLS streams made of MPEG-TS segments are turned into MP4 by ffmpeg at the end (no re-encoding); without ffmpeg they are saved as `.ts`. Streams the engine can't read itself (live, DASH with several periods) go through ffmpeg and restart the part that was interrupted; finished parts are kept.

With `-state <folder>` the download list is saved to `<folder>/jobs.json` after every state change and loaded at start. Downloads that were queued or running when the engine stopped (even if it was killed) come back `queued` in their old order and continue by themselves; paused ones stay paused. The file holds the media URLs and request headers (cookies included) needed to resume, so it is written owner-only. A damaged `jobs.json` is renamed to `jobs.json.bad` and the engine starts with an empty list. Without `-state` the list lives in memory only.

## Expired links

Signed media links stop working after a while (often within hours), so a paused, queued or long download can find its link dead: the server answers 401, 403, 404 or 410, or sends a web page instead of the file. The engine then scans the download's page again, picks the same file out of the result (same format id, quality, size and container; a file whose size changed is never taken, so two versions are not mixed), and continues from the temp files with the new link. This happens up to twice per run, and the job gets the note "the link expired; continued with a fresh one from the page".

If the page can't be read or no longer offers the file, the job fails with `link_expired` and keeps its temp files; `resume` tries again. A dead link is not retried as such (that would only repeat the 403). Downloads that started from a page the client handed over (`page` in the scan) are refreshed by fetching the page's address, which may not work for pages behind a login.

## Retries

Each ranged request is retried on its own, continuing from the byte it reached:

- **Busy server** (429, 503): waits as long as `Retry-After` asks (seconds or a date), and the download drops one parallel connection each time (down to one) so it fits what the server allows. A `Retry-After` over 5 minutes fails the download with a message saying how long the server wants; `resume` later.
- **Server errors** (500, 502, 504, 408) and **network trouble** (reset, refused, timeout, a body cut short): pauses of 1, 2, 4, 8, 16 s (at most 30 s, each ±25% so connections don't all return at once). After 6 failures in a row the download fails and keeps its temp files.
- An attempt that received bytes before failing resets the count, so a connection that keeps making progress is never given up on.
- **Not retried**: dead links (401, 403, 404, 410: the link is refreshed instead, see above), other 4xx answers, and errors writing the file (e.g. a full disk).

The first request (which learns the size) follows the same rules. While a download waits, its job shows `notice`.
