// Fetchly browser extension: the background service worker.
//
// It watches each tab's network requests for media (video and audio files,
// HLS and DASH playlists), keeps a list per tab (shown in the popup, counted on
// the toolbar icon), and hands what the user picks to Fetchly on
// 127.0.0.1:9614. With "Send browser downloads to Fetchly" on it also takes
// over every download the browser makes, starting Fetchly when needed.
//
// Fetchly accepts requests only from this extension (its id is fixed by the
// "key" in manifest.json) and only with the X-Fetchly-Extension header.

const FETCHLY = "http://127.0.0.1:9614/browser/v1/";

// ---------- talking to Fetchly ----------

async function call(path, body, timeoutMs = 5000) {
  const ctl = new AbortController();
  const timer = setTimeout(() => ctl.abort(), timeoutMs);
  try {
    const resp = await fetch(FETCHLY + path, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Fetchly-Extension": "1" },
      body: JSON.stringify(body ?? {}),
      signal: ctl.signal,
    });
    let data = {};
    try { data = await resp.json(); } catch { /* empty */ }
    if (!resp.ok) {
      const code = data?.error?.code ?? "";
      if (code === "no_window") throw new Error("Open the Fetchly window, then try again.");
      throw new Error(data?.error?.message ?? `Fetchly answered ${resp.status}.`);
    }
    return data;
  } catch (e) {
    if (e instanceof TypeError || e.name === "AbortError") {
      throw new Error("Fetchly is not running. Start Fetchly, then try again.");
    }
    throw e;
  } finally {
    clearTimeout(timer);
  }
}

// hello reports whether Fetchly is running with its window open.
async function hello() {
  try {
    const r = await call("hello", {}, 1500);
    return { running: true, window: !!r.window, version: r.version ?? "" };
  } catch {
    return { running: false, window: false };
  }
}

// prefetch asks Fetchly to scan a video page in the background (once every few
// minutes per address): opening the popup on a YouTube video starts the lookup
// that ⤓ would otherwise start, so the New download dialog opens filled in.
const prefetched = new Map(); // url -> time asked
async function prefetch(url) {
  const now = Date.now();
  for (const [u, t] of prefetched) if (now - t > 4 * 60_000) prefetched.delete(u);
  if (prefetched.has(url)) return;
  prefetched.set(url, now);
  try { await call("prefetch", { page_url: url }, 2000); } catch { prefetched.delete(url); }
}

// ---------- what counts as media ----------

const MEDIA_EXT = /\.(mp4|m4v|webm|mkv|mov|avi|flv|wmv|3gp|mp3|m4a|aac|ogg|oga|opus|wav|flac|wma|m3u8|mpd)$/i;
const SEGMENT_EXT = /\.(ts|m4s|m4f|aac\.part|cmfv|cmfa)$/i;
const PLAYLIST_TYPES = ["application/vnd.apple.mpegurl", "application/x-mpegurl", "audio/mpegurl", "audio/x-mpegurl", "application/dash+xml"];
// Streams that arrive in pieces from these hosts are found by "More formats"
// (Fetchly reads the page itself, with yt-dlp), not one request at a time.
const CHUNKED_HOSTS = /(^|\.)(googlevideo\.com|youtube\.com|ytimg\.com)$/i;
const MIN_FILE = 100 * 1024; // smaller "media" is a preview, a sound effect or an ad pixel
// Up to this size a file is most likely the preview clip of a thumbnail. Pages with many of
// them would bury the video the user came for, so the popup folds them away (sortOut).
const SMALL_FILE = 1024 * 1024;
const MAX_ITEMS = 100; // per tab

function header(headers, name) {
  const h = headers?.find((x) => x.name.toLowerCase() === name);
  return h ? h.value : "";
}

function pathOf(url) {
  try { return new URL(url).pathname; } catch { return ""; }
}

// mediaKind says what a response is: "file", "hls", "dash" or "" (not media).
function mediaKind(url, mime) {
  mime = (mime || "").split(";")[0].trim().toLowerCase();
  const path = pathOf(url);
  if (SEGMENT_EXT.test(path) || mime === "video/mp2t" || mime === "video/iso.segment") return "";
  if (PLAYLIST_TYPES.includes(mime) || /\.m3u8$/i.test(path)) return "hls";
  if (mime === "application/dash+xml" || /\.mpd$/i.test(path)) return "dash";
  if (mime.startsWith("video/") || mime.startsWith("audio/")) return "file";
  if ((mime === "application/octet-stream" || mime === "binary/octet-stream" || mime === "") && MEDIA_EXT.test(path)) return "file";
  return "";
}

// The whole size from Content-Range ("bytes 0-99/12345") or Content-Length.
function totalSize(headers, status) {
  const range = header(headers, "content-range");
  const m = /\/(\d+)\s*$/.exec(range);
  if (m) return Number(m[1]);
  if (status === 200) return Number(header(headers, "content-length")) || 0;
  return 0;
}

function fileNameFrom(headers, url) {
  const cd = header(headers, "content-disposition");
  let m = /filename\*\s*=\s*[^']*''([^;]+)/i.exec(cd);
  if (m) { try { return decodeURIComponent(m[1].trim()); } catch { /* fall through */ } }
  m = /filename\s*=\s*"?([^";]+)"?/i.exec(cd);
  if (m) {
    // Many servers %-escape the plain name too ("My%20Song.mp3"): shown with its spaces.
    try { return decodeURIComponent(m[1].trim()); } catch { return m[1].trim(); }
  }
  const last = pathOf(url).split("/").pop() || "";
  try { return decodeURIComponent(last); } catch { return last; }
}

// A key that is the same for every range request of one file.
function fileKey(url) {
  try {
    const u = new URL(url);
    for (const p of ["range", "bytestart", "byteend", "rn", "rbuf", "start", "end"]) u.searchParams.delete(p);
    u.hash = "";
    return u.toString();
  } catch { return url; }
}

const FORMAT_LABEL = { hls: "HLS", dash: "DASH" };
function formatOf(kind, url, mime) {
  if (FORMAT_LABEL[kind]) return FORMAT_LABEL[kind];
  const ext = (pathOf(url).match(/\.([a-z0-9]{2,4})$/i) || [])[1];
  if (ext) return ext.toUpperCase();
  const sub = (mime || "").split(";")[0].split("/")[1] || "";
  return sub.replace(/^x-/, "").toUpperCase() || "FILE";
}

// ---------- the list per tab (chrome.storage.session: survives the worker sleeping) ----------

const sentHeaders = new Map(); // requestId -> request headers (Cookie, Referer...), until the response comes
const KEEP_HEADERS = ["cookie", "referer", "user-agent", "origin", "authorization"];

async function tabState(tabId) {
  const k = "tab" + tabId;
  const s = (await chrome.storage.session.get(k))[k];
  return s ?? { items: [] };
}

async function saveTab(tabId, st) {
  await chrome.storage.session.set({ ["tab" + tabId]: st });
  await updateBadge(tabId, st);
}

const isSmall = (it) => it.kind === "file" && it.size > 0 && it.size <= SMALL_FILE;
const isStream = (it) => it.kind === "hls" || it.kind === "dash";

// sortOut puts what the user most likely wants first: the video the page shows (mainKey),
// then streams, then files, the biggest first (those of unknown size after them). Small
// clips are set apart, unless there is nothing else (mainKey "page": the page itself is offered).
function sortOut(items, mainKey = "") {
  const rank = (it) => (it.key === mainKey ? 0 : isStream(it) ? 1 : it.size > 0 ? 2 : 3);
  const sorted = [...items].sort((a, b) => rank(a) - rank(b) || (rank(a) === 2 ? b.size - a.size : 0));
  const small = sorted.filter((it) => isSmall(it) && it.key !== mainKey);
  if (!mainKey && small.length === sorted.length) return { items: sorted, small: [] };
  return { items: sorted.filter((it) => !small.includes(it)), small };
}

// dropOldest keeps the list at MAX_ITEMS (newest first): small clips go before anything else,
// so a page that keeps loading previews cannot push its video off the list.
function dropOldest(items) {
  const out = [...items];
  while (out.length > MAX_ITEMS) {
    const i = out.findLastIndex(isSmall);
    out.splice(i > 0 ? i : out.length - 1, 1); // never the one just found (0)
  }
  return out;
}

// The count on the toolbar icon: the files found (without the small clips), plus the video
// itself on a YouTube video page.
async function updateBadge(tabId, st) {
  let n = sortOut((st ?? (await tabState(tabId))).items).items.length;
  try {
    if (youTubeVideo((await chrome.tabs.get(tabId)).url ?? "")) n++;
  } catch { return; } // the tab is gone
  await chrome.action.setBadgeText({ tabId, text: n ? String(n) : "" });
}

// ---------- YouTube ----------
//
// YouTube streams each video in many small requests with no file name, so its
// requests are not listed (CHUNKED_HOSTS). On a video page the popup lists the
// video itself instead; Fetchly reads it with yt-dlp, which offers every quality.

// youTubeVideo is the plain address of the video the tab shows (no playlist,
// no time), or "" when the tab shows no single video.
function youTubeVideo(url) {
  let u;
  try { u = new URL(url); } catch { return ""; }
  const host = u.hostname.replace(/^(www|m|music)\./, "");
  let id = "";
  if (host === "youtube.com") {
    if (u.pathname === "/watch") id = u.searchParams.get("v") ?? "";
    else {
      const m = /^\/(shorts|embed|live)\/([\w-]{11})/.exec(u.pathname);
      if (m) id = m[2];
    }
  } else if (host === "youtu.be") {
    id = u.pathname.slice(1, 12);
  }
  return /^[\w-]{11}$/.test(id) ? `https://www.youtube.com/watch?v=${id}` : "";
}

function youTubeTitle(title) {
  return (title || "").replace(/^\(\d+\)\s*/, "").replace(/\s*-\s*YouTube$/, "").trim() || "YouTube video";
}

// YouTube changes videos without loading a page: keep the badge right as it does.
chrome.tabs.onUpdated.addListener((tabId, info) => {
  if (info.url || info.title) updateBadge(tabId);
});

async function clearTab(tabId) {
  await chrome.storage.session.remove("tab" + tabId);
  try { await chrome.action.setBadgeText({ tabId, text: "" }); } catch { /* tab gone */ }
}

// One write at a time per tab, so two responses arriving together do not lose one.
const tabLocks = new Map();
function withTab(tabId, fn) {
  const prev = tabLocks.get(tabId) ?? Promise.resolve();
  const next = prev.then(fn, fn);
  tabLocks.set(tabId, next.catch(() => {}));
  return next;
}

async function addItem(tabId, item) {
  await withTab(tabId, async () => {
    const st = await tabState(tabId);
    const old = st.items.find((x) => x.key === item.key);
    if (old) {
      old.size = Math.max(old.size, item.size);
      if (!old.headers?.Cookie && item.headers?.Cookie) old.headers = item.headers;
      await saveTab(tabId, st);
      return;
    }
    // A playlist next to one already listed is its variant (a quality, an
    // audio track): Fetchly reads them all from the first.
    if (item.kind === "hls" || item.kind === "dash") {
      const dir = item.url.split("?")[0].replace(/[^/]*$/, "");
      if (st.items.some((x) => x.kind === item.kind && x.url.split("?")[0].replace(/[^/]*$/, "") === dir)) return;
    }
    st.items.unshift(item);
    st.items = dropOldest(st.items);
    await saveTab(tabId, st);
  });
}

chrome.webRequest.onSendHeaders.addListener(
  (d) => {
    if (d.tabId < 0) return;
    if (d.type === "main_frame") withTab(d.tabId, () => clearTab(d.tabId)); // a new page: a new list
    const h = {};
    for (const x of d.requestHeaders ?? []) {
      if (KEEP_HEADERS.includes(x.name.toLowerCase())) h[x.name] = x.value;
    }
    sentHeaders.set(d.requestId, h);
    if (sentHeaders.size > 2000) sentHeaders.delete(sentHeaders.keys().next().value);
  },
  { urls: ["http://*/*", "https://*/*"], types: ["media", "xmlhttprequest", "other", "object", "main_frame", "sub_frame"] },
  ["requestHeaders", "extraHeaders"],
);

chrome.webRequest.onHeadersReceived.addListener(
  (d) => {
    const sent = sentHeaders.get(d.requestId);
    sentHeaders.delete(d.requestId);
    if (d.tabId < 0 || d.statusCode < 200 || d.statusCode >= 300) return;
    let host = "";
    try { host = new URL(d.url).hostname; } catch { return; }
    if (CHUNKED_HOSTS.test(host)) return;
    const mime = header(d.responseHeaders, "content-type");
    const kind = mediaKind(d.url, mime);
    if (!kind) return;
    const size = totalSize(d.responseHeaders, d.statusCode);
    if (kind === "file" && size > 0 && size < MIN_FILE) return;
    const item = {
      key: fileKey(d.url), url: d.url, kind, mime: mime.split(";")[0].trim(), size,
      filename: fileNameFrom(d.responseHeaders, d.url), format: formatOf(kind, d.url, mime),
      headers: sent ?? {}, at: Date.now(),
    };
    addItem(d.tabId, item);
  },
  { urls: ["http://*/*", "https://*/*"], types: ["media", "xmlhttprequest", "other", "object", "main_frame", "sub_frame"] },
  ["responseHeaders", "extraHeaders"],
);

// A new page loading in the tab starts a new list (see onSendHeaders: the
// page's own request). Not a change of address alone: many sites change it
// while they run (history.replaceState), after their video was found.
chrome.tabs.onRemoved.addListener((tabId) => { lastMain.delete(tabId); clearTab(tabId); });

// ---------- the video the page shows ----------

// Runs in each frame of the page: its main video player, or null. Thumbnails that play a
// preview are small, or silent loops without controls; those count only when nothing else is
// there and one of them is clearly the biggest (some sites play their real videos that way).
function findMainVideo() {
  let videos = [...document.querySelectorAll("video")];
  if (!videos.length) { // a player inside a web component
    for (const el of document.querySelectorAll("*")) if (el.shadowRoot) videos.push(...el.shadowRoot.querySelectorAll("video"));
  }
  const all = [];
  for (const v of videos) {
    const r = v.getBoundingClientRect();
    if (r.width < 300 || r.height < 150 || !v.checkVisibility({ visibilityProperty: true })) continue;
    all.push({
      src: v.currentSrc || "", page: location.href, area: r.width * r.height,
      preview: v.muted && v.loop && !v.controls, playing: !v.paused,
    });
  }
  const weight = (v) => v.area * (v.playing ? 2 : 1);
  const real = all.filter((v) => !v.preview).sort((a, b) => weight(b) - weight(a));
  if (real.length) return real[0];
  all.sort((a, b) => b.area - a.area);
  return all.length && (all.length === 1 || all[0].area > all[1].area * 1.8) ? all[0] : null;
}

const lastMain = new Map(); // tabId -> { at, video }: the popup asks again each time the list grows
async function mainVideo(tabId) {
  const c = lastMain.get(tabId);
  if (c && Date.now() - c.at < 2000) return c.video;
  let video = null;
  try {
    const frames = await chrome.scripting.executeScript({ target: { tabId, allFrames: true }, func: findMainVideo });
    const found = frames.map((f) => f.result).filter(Boolean);
    found.sort((a, b) => a.preview - b.preview || b.area * (b.playing ? 2 : 1) - a.area * (a.playing ? 2 : 1));
    video = found[0] ?? null;
  } catch { /* a page the extension may not read */ }
  lastMain.set(tabId, { at: Date.now(), video });
  return video;
}

// mainItem finds the list's item for the video the page shows. One the list missed is added,
// from the address its player uses. A player fed by a script (a blob: address) with no stream
// on the list gives a "page" item: Fetchly then reads the page itself. null: no main video,
// or it cannot be told which stream it plays.
async function mainItem(tabId, page) {
  const v = await mainVideo(tabId);
  if (!v) return null;
  const { items } = await tabState(tabId);
  if (!/^https?:/i.test(v.src)) {
    const streams = items.filter(isStream);
    if (streams.length) return streams.length === 1 ? streams[0] : null;
    return { key: "page", kind: "page", url: page.url, filename: page.title || page.url, format: "Page", mime: "video/mp4", size: 0 };
  }
  const key = fileKey(v.src);
  const dir = (u) => u.split("?")[0].replace(/[^/]*$/, "");
  const kind = mediaKind(v.src, "") || "file";
  const known = items.find((x) => x.key === key) ?? items.find((x) => kind !== "file" && x.kind === kind && dir(x.url) === dir(v.src));
  if (known) return known;
  if (CHUNKED_HOSTS.test(new URL(v.src).hostname)) return null;
  const cookie = await cookiesFor(v.src);
  const item = {
    key, url: v.src, kind, mime: "", size: 0, filename: fileNameFrom([], v.src), format: formatOf(kind, v.src, "video/mp4"),
    headers: { Referer: v.page, "User-Agent": navigator.userAgent, ...(cookie ? { Cookie: cookie } : {}) }, at: Date.now(),
  };
  await addItem(tabId, item);
  return item;
}

// ---------- handing things to Fetchly ----------

async function pageOf(tabId) {
  try {
    const t = await chrome.tabs.get(tabId);
    return { url: t.url ?? "", title: t.title ?? "" };
  } catch {
    return { url: "", title: "" };
  }
}

function forFetchly(it) {
  return { url: it.url, mime: it.mime ?? "", size: it.size ?? 0, headers: it.headers ?? {}, filename: it.filename ?? "" };
}

// cookiesFor builds the Cookie header the browser would send to url.
async function cookiesFor(url) {
  try {
    const list = await chrome.cookies.getAll({ url });
    return list.map((c) => `${c.name}=${c.value}`).join("; ");
  } catch {
    return "";
  }
}

// siteCookies lists the browser's cookies for url's site (its domain and subdomains),
// sent with a whole page so Fetchly can use the login for videos that need one
// (age-restricted, members-only, private). Only ever sent when the user hands a page
// over; Fetchly never asks for them.
// The site's own domain: "youtube.com" for www.youtube.com, "bbc.co.uk" for www.bbc.co.uk.
function siteDomain(host) {
  if (/^[\d.]+$/.test(host) || host.includes(":")) return host; // an IP address
  const labels = host.split(".");
  const n = labels.length > 2 && labels.at(-1).length === 2 && labels.at(-2).length <= 3 ? 3 : 2;
  return labels.slice(-n).join(".");
}

async function siteCookies(url) {
  try {
    const domain = siteDomain(new URL(url).hostname);
    const seen = new Map();
    for (const c of [...(await chrome.cookies.getAll({ url })), ...(await chrome.cookies.getAll({ domain }))]) {
      seen.set(`${c.domain}|${c.path}|${c.name}`, c);
    }
    return [...seen.values()].map((c) => ({
      domain: c.domain, host_only: c.hostOnly, path: c.path, secure: c.secure, http_only: c.httpOnly,
      expires: c.session || !c.expirationDate ? 0 : Math.floor(c.expirationDate), name: c.name, value: c.value,
    }));
  } catch {
    return [];
  }
}

async function sendMedia(tabId, keys) {
  const st = await tabState(tabId);
  const items = st.items.filter((x) => keys.includes(x.key));
  if (!items.length) throw new Error("That item is no longer on the list.");
  const page = await pageOf(tabId);
  await call("send", { kind: "media", page_url: page.url, page_title: page.title, items: items.map(forFetchly) });
}

// sendPage hands the whole page over: Fetchly finds every format (with yt-dlp
// for video sites), helped by the page's HTML and the media seen so far.
async function sendPage(tabId) {
  const page = await pageOf(tabId);
  if (!/^https?:/i.test(page.url)) throw new Error("This page cannot be downloaded from.");
  const yt = youTubeVideo(page.url);
  if (yt) {
    // The video alone (not the playlist or mix it is playing in); Fetchly reads it with yt-dlp.
    await call("send", { kind: "page", page_url: yt, page_title: youTubeTitle(page.title), items: [], cookies: await siteCookies(yt) }, 15000);
    return;
  }
  let body = "";
  try {
    const [r] = await chrome.scripting.executeScript({
      target: { tabId },
      func: () => document.documentElement.outerHTML.slice(0, 8 * 1024 * 1024),
    });
    body = r?.result ?? "";
  } catch { /* a page the extension may not read (the Web Store, say): the address is enough */ }
  const st = await tabState(tabId);
  await call("send", { kind: "page", page_url: page.url, page_title: page.title, page_body: body, items: sortOut(st.items).items.map(forFetchly), cookies: await siteCookies(page.url) }, 15000);
}

const LINK_EXT = /\.(zip|rar|7z|tar|gz|bz2|xz|exe|msi|dmg|pkg|deb|rpm|apk|iso|img|bin|pdf|epub|docx?|xlsx?|pptx?|mp4|m4v|webm|mkv|mov|avi|flv|wmv|mp3|m4a|aac|ogg|opus|wav|flac|jpe?g|png|gif|webp|torrent)$/i;

// grabLinks lists the downloadable links on the page (by file type) and hands them over.
async function grabLinks(tabId) {
  const page = await pageOf(tabId);
  const [r] = await chrome.scripting.executeScript({
    target: { tabId },
    func: () => {
      const out = new Set();
      for (const a of document.querySelectorAll("a[href]")) out.add(a.href);
      for (const m of document.querySelectorAll("video[src], audio[src], source[src]")) out.add(m.src);
      return [...out];
    },
  });
  const urls = (r?.result ?? []).filter((u) => /^https?:/i.test(u) && LINK_EXT.test(pathOf(u)));
  if (!urls.length) throw new Error("No downloadable links were found on this page.");
  const cookie = await cookiesFor(page.url);
  const items = urls.slice(0, 500).map((url) => ({
    url, mime: "", size: 0, filename: "", headers: { Referer: page.url, ...(cookie ? { Cookie: cookie } : {}) },
  }));
  await call("send", { kind: "links", page_url: page.url, page_title: page.title, items });
  return urls.length;
}

// ---------- every browser download goes to Fetchly ----------
//
// With "Send browser downloads to Fetchly" on (the default), every download the browser
// starts is held, handed to Fetchly, and removed from the browser once Fetchly has it. Fetchly not running: it is started (the native host, core\fetchly-host.exe,
// which the installer registers) and the download waits for it.
//
// The browser keeps a download only when Fetchly cannot get it:
//   - blob:, data: and file: downloads (the bytes exist only inside the browser);
//   - a link Fetchly checked and the server refused, or answered with a web page (a form
//     posted to the server, a one-time link, a login the cookies do not carry);
//   - Fetchly is not installed, or did not start within 30 s.
// The popup shows the last download the browser kept, and why.

const HOST = "com.fetchly.host";

async function monitoring() {
  const { monitor } = await chrome.storage.local.get("monitor");
  return monitor !== false; // on unless turned off
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// fetchlyUp: Fetchly is running with its window, started now if it was not. Downloads
// that come together share one start.
let starting = null;
async function fetchlyUp() {
  const h = await hello();
  if (h.running && h.window) return true;
  starting ??= (async () => {
    try {
      if (!h.running) {
        const r = await chrome.runtime.sendNativeMessage(HOST, { op: "start" });
        if (!r?.ok) throw new Error(r?.error || "Fetchly could not be started.");
      }
    } catch (e) {
      throw new Error(/native messaging host not found|not found/i.test(e.message)
        ? "Fetchly could not be started: reinstall Fetchly, or start it yourself."
        : e.message);
    }
    for (let i = 0; i < 60; i++) { // Fetchly and its engine start in a few seconds
      await sleep(500);
      const now = await hello();
      if (now.running && now.window) return true;
    }
    throw new Error("Fetchly did not open within 30 seconds.");
  })().finally(() => { starting = null; });
  return starting;
}

// ---- the browser's own download bubble ----
// The browser opens its download bubble the moment a download starts, before the extension
// has taken it: the user saw the browser's download first and Fetchly's dialog only after.
// So while downloads go to Fetchly, the browser's download UI is off. It comes back while
// the browser runs a download it kept (made by the page, refused by the server, Fetchly not
// there), so that one can be seen, and goes again a little after the last such one ends.
const keptRunning = new Set(); // ids of downloads the browser kept that are still running

async function applyBrowserUi() {
  const on = !(await monitoring()) || keptRunning.size > 0;
  try { await chrome.downloads.setUiOptions({ enabled: on }); } catch { /* not supported: the bubble shows */ }
}
applyBrowserUi();

chrome.downloads.onCreated.addListener((item) => {
  // As early as possible, before the bubble has drawn.
  if (keptRunning.size === 0 && item.byExtensionId !== chrome.runtime.id) applyBrowserUi();
});

chrome.downloads.onChanged.addListener((d) => {
  if (!keptRunning.has(d.id) || !d.state || d.state.current === "in_progress") return;
  keptRunning.delete(d.id);
  setTimeout(applyBrowserUi, 8000); // the user sees it finish first
});

// kept notes the last download the browser kept (for the popup), and shows the browser's
// download UI for it.
async function kept(item, why) {
  const name = (item.filename || "").split(/[\\/]/).pop() || pathOf(item.finalUrl || item.url).split("/").pop() || "a download";
  console.warn(`Fetchly: the browser keeps ${name}: ${why}`);
  keptRunning.add(item.id);
  await applyBrowserUi();
  await chrome.storage.session.set({ lastKept: { name, why, at: Date.now() } });
}

// The hold: while this listener has not answered (suggest), the browser cannot finish the
// download, however fast its bytes come (a pause alone loses that race for small files: they
// are complete before it lands). Every download is answered: at once when the browser keeps
// it, after Fetchly took it (then cancelled, so the name no longer matters) or gave it back.
chrome.downloads.onDeterminingFilename.addListener((item, suggest) => {
  takeOver(item).catch(() => false).then((taken) => { if (!taken) suggest(); });
  return true; // suggest is called later
});

async function takeOver(item) {
  if (item.byExtensionId === chrome.runtime.id || item.state !== "in_progress") return;
  if (!(await monitoring())) return;
  const url = item.finalUrl || item.url;
  if (!/^https?:/i.test(url)) {
    if (!/^(blob|data|filesystem):/i.test(url)) return;
    await kept(item, "Only the browser has this file (it was made by the page), so the browser downloads it.");
    return;
  }

  // No need for the browser to go on fetching meanwhile.
  try { await chrome.downloads.pause(item.id); } catch { /* complete already, or not pausable */ }
  const giveBack = async (why) => {
    try { await chrome.downloads.resume(item.id); } catch { /* not paused, or cancelled by the user */ }
    await kept(item, why);
  };
  try {
    await fetchlyUp();
  } catch (e) {
    await giveBack(e.message);
    return;
  }
  // The user may have cancelled it in the browser while Fetchly started.
  const [now] = await chrome.downloads.search({ id: item.id });
  if (!now || now.state === "interrupted") return true; // nothing left to answer for

  const cookie = await cookiesFor(url);
  const headers = { "User-Agent": navigator.userAgent };
  if (cookie) headers.Cookie = cookie;
  if (item.referrer) headers.Referer = item.referrer;
  try {
    // Fetchly checks the link first (up to 15 s) and refuses one it cannot get.
    await call("send", {
      kind: "download", page_url: item.referrer || "", page_title: "",
      items: [{ url, mime: now.mime || item.mime || "", size: now.totalBytes > 0 ? now.totalBytes : 0, filename: (item.filename || now.filename || "").split(/[\\/]/).pop(), headers }],
    }, 25000);
  } catch (e) {
    await giveBack(e.message.replace(/^the server/, "The server"));
    return;
  }
  try {
    await chrome.downloads.cancel(item.id);
    await chrome.downloads.erase({ id: item.id });
  } catch { /* gone already */ }
  return true; // taken: the browser's copy is gone, so it is not answered
}

// ---------- right-click menu ----------

chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.removeAll(() => {
    chrome.contextMenus.create({ id: "fetchly-link", title: "Download with Fetchly", contexts: ["link", "video", "audio", "image"] });
    chrome.contextMenus.create({ id: "fetchly-page", title: "Find videos on this page with Fetchly", contexts: ["page"] });
  });
});

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  try {
    if (info.menuItemId === "fetchly-page") {
      await sendPage(tab.id);
      return;
    }
    const url = info.srcUrl || info.linkUrl;
    if (!url || !/^https?:/i.test(url)) return;
    const page = await pageOf(tab.id);
    const cookie = await cookiesFor(url);
    const headers = { Referer: page.url, "User-Agent": navigator.userAgent, ...(cookie ? { Cookie: cookie } : {}) };
    await call("send", { kind: "media", page_url: page.url, page_title: page.title, items: [{ url, mime: "", size: 0, filename: "", headers }] });
  } catch (e) {
    // No popup to show it in: the toolbar icon says so for a moment.
    chrome.action.setBadgeBackgroundColor({ tabId: tab.id, color: "#ef4444" });
    chrome.action.setBadgeText({ tabId: tab.id, text: "!" });
    chrome.action.setTitle({ tabId: tab.id, title: "Fetchly: " + e.message });
  }
});

// ---------- logins for links pasted into Fetchly (the paired bridge) ----------
//
// A link pasted (or copied) into Fetchly comes without the browser's login. Once
// the user pairs the extension with Fetchly (a code copied from Fetchly's
// settings), Fetchly may ask for the login of a pasted link's site over a
// WebSocket, which also keeps this worker running while Fetchly runs.
//
// Both sides prove they know the code before anything else is said, so a
// program squatting on Fetchly's port gets nothing. And a site's cookies go out
// only after the user said so in a window of ours ("Allow once", "Always allow
// for this site"), or for a site the user always allowed: even a program that
// stole the code can get no more than those sites.

const BRIDGE = "ws://127.0.0.1:9614/browser/v1/bridge";
let bridgeWs = null;
let bridgeState = "off"; // off | connecting | connected | no_fetchly | not_paired | bad_code
let bridgePing = null;

function normCode(code) { return String(code ?? "").toUpperCase().replace(/[\s-]/g, ""); }
function validCode(c) { return /^[A-Z2-7]{26}$/.test(c); }

async function pairKey() {
  const { pairCode } = await chrome.storage.local.get("pairCode");
  const c = normCode(pairCode);
  if (!validCode(c)) return null;
  const raw = await crypto.subtle.digest("SHA-256", new TextEncoder().encode("fetchly-pair-v1:" + c));
  return crypto.subtle.importKey("raw", raw, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
}

async function bridgeMac(key, ...parts) {
  const sig = await crypto.subtle.sign("HMAC", key, new TextEncoder().encode(parts.join("|")));
  return [...new Uint8Array(sig)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

function randomHex(bytes) {
  return [...crypto.getRandomValues(new Uint8Array(bytes))].map((b) => b.toString(16).padStart(2, "0")).join("");
}

function sameText(a, b) {
  if (a.length !== b.length) return false;
  let d = 0;
  for (let i = 0; i < a.length; i++) d |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return d === 0;
}

async function connectBridge() {
  if (bridgeWs) return;
  const key = await pairKey();
  if (!key) { bridgeState = "off"; return; }
  if (bridgeWs) return; // another call got here first
  bridgeState = "connecting";
  let ws;
  try { ws = new WebSocket(BRIDGE); } catch { bridgeState = "no_fetchly"; return; }
  bridgeWs = ws;
  let ne = "", nx = "", trusted = false;
  ws.onmessage = async (ev) => {
    let m;
    try { m = JSON.parse(ev.data); } catch { return; }
    if (trusted) {
      if (m.op === "cookies") answerCookies(ws, m);
      return;
    }
    if (m.op === "challenge" && !ne) {
      ne = String(m.nonce ?? "");
      nx = randomHex(16);
      ws.send(JSON.stringify({ op: "hello", nonce: nx, mac: await bridgeMac(key, "x", ne, nx) }));
    } else if (m.op === "welcome" && ne) {
      if (sameText(String(m.mac ?? ""), await bridgeMac(key, "e", nx, ne))) {
        trusted = true;
        bridgeState = "connected";
        clearInterval(bridgePing);
        bridgePing = setInterval(() => { try { ws.send('{"op":"ping"}'); } catch { /* closing */ } }, 20_000);
      } else {
        bridgeState = "bad_code"; // what answered does not know the code: not Fetchly
        ws.close();
      }
    } else if (m.op === "error") {
      bridgeState = m.code === "not_paired" ? "not_paired" : m.code === "bad_code" ? "bad_code" : "no_fetchly";
      ws.close();
    }
  };
  ws.onclose = () => {
    if (bridgeWs !== ws) return;
    bridgeWs = null;
    clearInterval(bridgePing);
    if (bridgeState === "connected" || bridgeState === "connecting") bridgeState = "no_fetchly";
  };
  ws.onerror = () => { /* onclose follows */ };
}

function dropBridge() {
  const ws = bridgeWs;
  bridgeWs = null;
  clearInterval(bridgePing);
  try { ws?.close(); } catch { /* fine */ }
}

// Fetchly asks for the login of a site.
async function answerCookies(ws, m) {
  const reply = (x) => { try { ws.send(JSON.stringify({ op: "cookies", id: m.id, ...x })); } catch { /* gone */ } };
  let url;
  try { url = new URL(m.url); } catch { return reply({ error: "none" }); }
  if (!/^https?:$/.test(url.protocol)) return reply({ error: "none" });
  const site = siteDomain(url.hostname);
  const cookies = await siteCookies(url.href);
  if (!cookies.length) return reply({ error: "none" });
  const { loginSites = {} } = await chrome.storage.local.get("loginSites");
  if (!loginSites[site]) {
    if (!m.ask) return reply({ error: "not_allowed" });
    const d = await askUser(site, url);
    if (d !== "once" && d !== "always") return reply({ error: d === "timeout" ? "timeout" : "denied" });
    if (d === "always") {
      const { loginSites: now = {} } = await chrome.storage.local.get("loginSites");
      now[site] = Date.now();
      await chrome.storage.local.set({ loginSites: now });
    }
  }
  reply({ cookies });
}

// askUser opens our question window; one per site at a time. It answers
// "once", "always", "deny" (also when the window is closed) or "timeout".
const asks = new Map(); // id -> { site, where, done, promise, windowId }
function askUser(site, url) {
  for (const a of asks.values()) if (a.site === site) return a.promise;
  const id = randomHex(8);
  let resolve;
  const a = { site, where: url.host + url.pathname, windowId: null, promise: new Promise((r) => { resolve = r; }) };
  a.done = (d) => {
    if (!asks.has(id)) return;
    asks.delete(id);
    clearTimeout(a.timer);
    if (a.windowId != null) chrome.windows.remove(a.windowId).catch(() => {});
    resolve(d);
  };
  a.timer = setTimeout(() => a.done("timeout"), 70_000);
  asks.set(id, a);
  chrome.windows.create({ url: `approve.html?id=${id}`, type: "popup", width: 460, height: 330, focused: true })
    .then((w) => { a.windowId = w.id; })
    .catch(() => a.done("deny"));
  return a.promise;
}

chrome.windows.onRemoved.addListener((windowId) => {
  for (const a of asks.values()) if (a.windowId === windowId) a.done("deny");
});

async function pairState() {
  const { pairCode, loginSites = {} } = await chrome.storage.local.get(["pairCode", "loginSites"]);
  return { paired: validCode(normCode(pairCode)), state: bridgeState, sites: Object.keys(loginSites).sort() };
}

async function pair(code) {
  const c = normCode(code);
  if (!validCode(c)) throw new Error("That is not a pairing code. Copy it from Fetchly → Settings → Browser logins.");
  await chrome.storage.local.set({ pairCode: c });
  dropBridge();
  await connectBridge();
  for (let i = 0; i < 30 && bridgeState === "connecting"; i++) await new Promise((r) => setTimeout(r, 100));
  return pairState();
}

async function unpair() {
  dropBridge();
  bridgeState = "off";
  await chrome.storage.local.remove(["pairCode", "loginSites"]);
  return pairState();
}

// Kept connected while paired: now, when the browser starts, and every half
// minute (Fetchly may have started since).
chrome.alarms.create("bridge", { periodInMinutes: 0.5 });
chrome.alarms.onAlarm.addListener((a) => { if (a.name === "bridge") connectBridge(); });
chrome.runtime.onStartup.addListener(() => connectBridge());
connectBridge();

// ---------- the popup asks, the worker answers ----------

chrome.runtime.onMessage.addListener((msg, _sender, reply) => {
  (async () => {
    switch (msg.op) {
      case "state": {
        const [h, mon, page, { lastKept }] = await Promise.all([hello(), monitoring(), pageOf(msg.tabId), chrome.storage.session.get("lastKept")]);
        const yt = youTubeVideo(page.url);
        const main = yt ? null : await mainItem(msg.tabId, page);
        const { items, small } = sortOut((await tabState(msg.tabId)).items, main?.key);
        if (main?.kind === "page") items.unshift(main);
        if (yt) {
          // The video itself, first: its ⤓ hands the page to Fetchly, which lists the qualities.
          items.unshift({ key: "page", kind: "page", url: yt, filename: youTubeTitle(page.title), format: "YouTube", mime: "video/mp4", size: 0 });
          // Let Fetchly start looking the video up now, while the user reads the list:
          // by the time ⤓ is clicked the qualities are (nearly) ready.
          if (h.running) prefetch(yt);
        }
        return { items, small, mainKey: main?.key ?? "", fetchly: h, monitor: mon, lastKept: lastKept ?? null };
      }
      case "send": await sendMedia(msg.tabId, msg.keys); return {};
      case "page": await sendPage(msg.tabId); return {};
      case "links": return { count: await grabLinks(msg.tabId) };
      case "clear": await clearTab(msg.tabId); return {};
      case "monitor": await chrome.storage.local.set({ monitor: !!msg.on }); await applyBrowserUi(); return {};
      case "start": await fetchlyUp(); return {};
      case "pairState": return await pairState();
      case "pair": return await pair(msg.code);
      case "unpair": return await unpair();
      case "forgetSite": {
        const { loginSites = {} } = await chrome.storage.local.get("loginSites");
        delete loginSites[msg.site];
        await chrome.storage.local.set({ loginSites });
        return await pairState();
      }
      // The question window: what it asks, and the user's answer.
      case "askInfo": {
        const a = asks.get(msg.id);
        if (!a) throw new Error("This question was already answered.");
        return { site: a.site, where: a.where };
      }
      case "answer": asks.get(msg.id)?.done(["once", "always"].includes(msg.decision) ? msg.decision : "deny"); return {};
      default: throw new Error("unknown request");
    }
  })().then((r) => reply({ ok: true, ...r }), (e) => reply({ ok: false, error: e.message }));
  return true; // the reply comes later
});

chrome.action.setBadgeBackgroundColor({ color: "#3b82f6" });
