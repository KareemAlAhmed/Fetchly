// The question window: may Fetchly use this browser's login for a site?
const id = new URLSearchParams(location.search).get("id");
const $ = (x) => document.getElementById(x);
const buttons = ["once", "always", "deny"].map($);

chrome.runtime.sendMessage({ op: "askInfo", id }, (r) => {
  if (!r?.ok) { window.close(); return; }
  $("site").textContent = r.site;
  $("site2").textContent = r.site;
  $("where").textContent = r.where;
  document.title = `Fetchly: use your login on ${r.site}?`;
});

// The window comes up by itself: a click meant for another window must not
// answer it. The buttons wake up a second after it shows or gets the focus.
let wake;
function guard() {
  for (const b of buttons) b.disabled = true;
  clearTimeout(wake);
  wake = setTimeout(() => { for (const b of buttons) b.disabled = false; $("deny").focus(); }, 1000);
}
window.addEventListener("focus", guard);
guard();

for (const b of buttons) {
  b.addEventListener("click", () => chrome.runtime.sendMessage({ op: "answer", id, decision: b.id }, () => window.close()));
}
