// The toolbar popup: the media found on this tab, and what to do with it.
// The background worker does the work; this only shows and asks.

const $ = (id) => document.getElementById(id);
let tabId = -1;

function ask(msg) {
  return new Promise((resolve) => chrome.runtime.sendMessage({ ...msg, tabId }, (r) => resolve(r ?? { ok: false, error: "No answer." })));
}

function size(n) {
  if (!n) return "";
  const u = ["B", "KB", "MB", "GB"];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(i ? 1 : 0)} ${u[i]}`;
}

let toastTimer;
function toast(text, error = false) {
  const t = $("toast");
  t.textContent = text;
  t.className = "toast" + (error ? " error" : "");
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, error ? 5000 : 2500);
}

// ---------- names: the same rule as the engine's (mediadetect/detect/names.go) ----------
// A file whose own name tells a person nothing (a generic word, a number, an id such as
// "a8f7d9e2b1.mp4" or "dQw4w9WgXcQ") is named after its page, as Fetchly's dialog will name it.

const GENERIC = new Set(("videoplayback index master playlist manifest video audio media chunklist stream file download play " +
  "embed source output default hls dash init main original untitled mp4 m3u8 mpd webm segment seg frag fragment track clip movie " +
  "high low medium hd sd uhd auto get watch player content data blob temp tmp").split(" "));

function isHexish(run) { return run.length >= 5 && /^[a-f]+$/i.test(run); }

function meaningfulToken(tok) {
  const letters = (tok.match(/\p{L}/gu) || []).length;
  const digits = (tok.match(/\p{N}/gu) || []).length;
  if (letters === 0 || GENERIC.has(tok.toLowerCase())) return false;
  if (digits > 0 && [...tok].length >= 8) return false; // "a8f7d9e2b1"
  for (const run of tok.split(/[^\p{L}]+/u)) {
    const rs = [...run];
    if (rs.length < 3 || GENERIC.has(run.toLowerCase())) continue;
    const lower = /\p{Ll}/u.test(run);
    const upperAfterFirst = rs.slice(1).some((r) => /\p{Lu}/u.test(r));
    if (!(upperAfterFirst && lower) && !isHexish(run)) return true; // "clip", "Clip", "CLIP"; not "fLmQ"
  }
  return false;
}

function meaninglessName(name) {
  name = (name || "").trim();
  const dot = name.lastIndexOf(".");
  if (dot > 0 && name.length - dot <= 5 && !name.slice(dot).includes(" ")) name = name.slice(0, dot);
  return !name.split(/[^\p{L}\p{N}]+/u).some(meaningfulToken);
}

// The site's name in a host: "player.vimeo.com" -> "vimeo", "www.bbc.co.uk" -> "bbc".
function siteLabel(host) {
  const parts = (host || "").toLowerCase().split(".");
  if (parts.length < 2) return "";
  let i = parts.length - 2;
  if (i > 0 && parts[i].length <= 3 && parts.at(-1).length === 2 && ["co", "com", "org", "net", "gov", "ac", "edu", "ne", "or"].includes(parts[i])) i--;
  return parts[i].length < 3 ? "" : parts[i];
}

// "My clip - Vimeo" -> "My clip" on vimeo.com.
function dropSiteName(title, pageUrl) {
  let site = "";
  try { site = siteLabel(new URL(pageUrl).hostname); } catch { /* no page address */ }
  let t = (title || "").replace(/\s+/g, " ").trim();
  if (!site) return t;
  for (;;) {
    const seps = [...t.matchAll(/\s+(?:\||-|–|—|::|·)\s+/g)];
    if (!seps.length) return t;
    const last = seps.at(-1);
    const tail = t.slice(last.index + last[0].length);
    if (last.index === 0 || tail.length > 40 || !tail.toLowerCase().replace(/[^\p{L}\p{N}]/gu, "").includes(site)) return t;
    t = t.slice(0, last.index).trim();
  }
}

// A name worth showing: the file's own, unless it says nothing; then the page's title.
function label(it, pageTitle, pageUrl) {
  if (it.kind === "page") return it.filename; // the video page itself (YouTube): its title
  const f = (it.filename || "").trim();
  if (!meaninglessName(f)) return f;
  return dropSiteName(pageTitle, pageUrl) || f || it.url;
}

const DOWNLOAD_ICON = '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2v8M4.5 6.5 8 10l3.5-3.5M3 13h10"/></svg>';

let showSmall = false; // the small clips are unfolded (until the popup closes)

function render(state, pageTitle, pageUrl) {
  const list = $("list");
  list.textContent = "";
  for (const it of showSmall ? [...state.items, ...state.small] : state.items) {
    const li = document.createElement("li");
    li.className = "item";
    const audio = /^audio\//.test(it.mime) || /^(MP3|M4A|AAC|OGG|OPUS|WAV|FLAC)$/.test(it.format);
    li.innerHTML = `
      <div class="thumb">${audio ? "♪" : "▶"}</div>
      <div class="body">
        <div class="name"></div>
        <div class="meta"><span class="badge"></span><span class="size"></span><span class="main" hidden>The video on this page</span></div>
      </div>
      <button class="get" type="button" title="Download with Fetchly">${DOWNLOAD_ICON}</button>`;
    li.querySelector(".name").textContent = label(it, pageTitle, pageUrl);
    li.querySelector(".name").title = it.url;
    li.querySelector(".badge").textContent = it.format;
    li.querySelector(".size").textContent = size(it.size);
    li.querySelector(".main").hidden = !state.mainKey || it.key !== state.mainKey;
    li.querySelector(".get").addEventListener("click", async () => {
      if (it.kind === "page") toast("Asking Fetchly to read the video…");
      const r = await ask(it.kind === "page" ? { op: "page" } : { op: "send", keys: [it.key] });
      r.ok ? toast(it.kind === "page" ? "Fetchly is getting the qualities: pick one there." : "Sent to Fetchly.") : toast(r.error, true);
    });
    list.appendChild(li);
  }
  const n = state.small.length;
  $("small").hidden = n === 0;
  $("small").textContent = `${n} small clip${n === 1 ? "" : "s"} (1 MB or less) · ${showSmall ? "Hide" : "Show"}`;
  $("empty").hidden = state.items.length > 0;
  $("count").hidden = state.items.length === 0;
  $("count").textContent = state.items.length;
  $("monitor").checked = state.monitor;

  const k = $("kept");
  if (state.monitor && state.lastKept && Date.now() - state.lastKept.at < 30 * 60 * 1000) {
    k.textContent = `The browser kept "${state.lastKept.name}": ${state.lastKept.why}`;
    k.hidden = false;
  } else {
    k.hidden = true;
  }

  const st = $("status");
  $("startApp").hidden = state.fetchly.running;
  if (!state.fetchly.running) {
    $("statusText").textContent = "Fetchly is not running.";
    st.hidden = false;
  } else if (!state.fetchly.window) {
    $("statusText").textContent = "Fetchly is starting…";
    st.hidden = false;
  } else {
    st.hidden = true;
  }
}

$("startApp").addEventListener("click", async () => {
  $("startApp").disabled = true;
  toast("Starting Fetchly…");
  const r = await ask({ op: "start" });
  $("startApp").disabled = false;
  r.ok ? (toast("Fetchly is running."), refresh()) : toast(r.error, true);
});

async function refresh() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  if (!tab) return;
  tabId = tab.id;
  const r = await ask({ op: "state" });
  if (r.ok) render(r, tab.title, tab.url);
}

$("small").addEventListener("click", () => { showSmall = !showSmall; refresh(); });

$("more").addEventListener("click", async () => {
  toast("Asking Fetchly to read the page…");
  const r = await ask({ op: "page" });
  r.ok ? toast("Fetchly is looking for every format.") : toast(r.error, true);
});

$("clear").addEventListener("click", async () => {
  await ask({ op: "clear" });
  refresh();
});

$("links").addEventListener("click", async () => {
  const r = await ask({ op: "links" });
  r.ok ? toast(`Sent ${r.count} link${r.count === 1 ? "" : "s"} to Fetchly.`) : toast(r.error, true);
});

$("monitor").addEventListener("change", async (e) => {
  await ask({ op: "monitor", on: e.target.checked });
  toast(e.target.checked ? "Every browser download goes to Fetchly." : "The browser keeps its own downloads.");
  refresh();
});

// ---------- logins for pasted links (the paired bridge) ----------

const PAIR_TEXT = {
  connected: ["Paired", "ok"],
  connecting: ["Connecting…", ""],
  no_fetchly: ["Paired · Fetchly not running", ""],
  not_paired: ["Pair again in Fetchly", "bad"],
  bad_code: ["Code does not match", "bad"],
};

function renderPair(p) {
  const [text, cls] = p.paired ? (PAIR_TEXT[p.state] ?? ["Paired", ""]) : ["Off", ""];
  $("pairState").textContent = text;
  $("pairState").className = "pill " + cls;
  // A code that no longer matches: show the form again, to paste the new one.
  const showForm = !p.paired || p.state === "bad_code" || p.state === "not_paired";
  $("pairForm").hidden = !showForm;
  $("pairInfo").hidden = !p.paired;
  const ul = $("sites");
  ul.textContent = "";
  for (const site of p.sites) {
    const li = document.createElement("li");
    const name = document.createElement("span");
    name.textContent = site;
    const rm = document.createElement("button");
    rm.className = "linkbtn";
    rm.type = "button";
    rm.textContent = "Remove";
    rm.title = `Ask again before sharing the login on ${site}`;
    rm.addEventListener("click", async () => { const r = await ask({ op: "forgetSite", site }); if (r.ok) renderPair(r); });
    li.append(name, rm);
    ul.appendChild(li);
  }
  $("sitesHint").textContent = p.sites.length ? "Sites you always allow:" : "No site is always allowed: you are asked each time.";
}

async function refreshPair() {
  const r = await ask({ op: "pairState" });
  if (r.ok) renderPair(r);
}

$("pairBtn").addEventListener("click", async () => {
  const r = await ask({ op: "pair", code: $("pairCode").value });
  if (!r.ok) { toast(r.error, true); return; }
  $("pairCode").value = "";
  renderPair(r);
  if (r.state === "connected") toast("Paired with Fetchly.");
  else if (r.state === "bad_code") toast("That code does not match Fetchly's. Copy it again from Fetchly → Settings.", true);
  else if (r.state === "not_paired") toast("Fetchly has no pairing code yet: make one in Fetchly → Settings → Browser logins.", true);
  else toast("Saved. It connects when Fetchly runs.");
});
$("pairCode").addEventListener("keydown", (e) => { if (e.key === "Enter") $("pairBtn").click(); });

$("unpair").addEventListener("click", async () => {
  const r = await ask({ op: "unpair" });
  if (r.ok) { renderPair(r); toast("Unpaired: pasted links no longer get this browser's login."); }
});

refreshPair();

// The list grows while the page plays: keep it current while the popup is open.
chrome.storage.session.onChanged.addListener((changes) => {
  if (("tab" + tabId) in changes) refresh();
});

refresh();
