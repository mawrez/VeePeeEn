"use strict";
/* VeePeeEn frontend — vanilla JS on top of Wails bindings (window.go.main.App) and events (window.runtime). */

const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

// ---------- backend bridge (with a preview mock when opened in a normal browser) ----------
let API = null, RT = null;
const bindBackend = () => {
  API = window.go?.main?.App ?? (window.__mock && window.__mock.api);
  RT = window.runtime ?? (window.__mock && window.__mock.runtime);
  return !!(API && RT && API.GetState);
};
const call = async (fn, ...args) => {
  try { return await API[fn](...args); }
  catch (e) { toast(String(e?.message ?? e), true); throw e; }
};

// ---------- state ----------
const S = {
  settings: {}, subs: [], conn: { state: "disconnected" }, testing: false,
  results: new Map(), // id -> result
  sortKey: "delay", sortDir: 1, filter: "", label: "all",
  selected: null, newIds: new Set(),
  speedBusy: new Set(), // ids with an on-demand speed test running
  runBytes: 0, speedRun: null, speedBytes: 0, lastProgress: null,
};

// ---------- formatting ----------
const fmtBytes = (n) => {
  n = Number(n) || 0;
  const u = ["B", "KB", "MB", "GB", "TB"]; let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i === 0 ? n.toFixed(0) : n.toFixed(n < 10 ? 2 : 1)) + " " + u[i];
};
const fmtSpeed = (kbps) => {
  if (!kbps) return "";
  const mbit = (kbps * 8) / 1024;
  return mbit >= 10 ? mbit.toFixed(0) + " Mb/s" : mbit.toFixed(1) + " Mb/s";
};
const flag = (cc) => {
  if (!cc || cc.length !== 2) return "";
  const A = 0x1f1e6;
  return String.fromCodePoint(A + cc.toUpperCase().charCodeAt(0) - 65, A + cc.toUpperCase().charCodeAt(1) - 65);
};
const latClass = (d) => (d <= 0 ? "" : d < 400 ? "g" : d < 900 ? "a" : "r");
const transportOf = (r) => {
  const ob = r.outbound || {};
  if (ob.tls?.reality?.enabled) return "reality";
  if (ob.transport?.type) return ob.transport.type;
  if (ob.flow) return "vision";
  return "";
};
const ago = (unix) => {
  if (!unix) return "never";
  const s = Math.floor(Date.now() / 1000 - unix);
  if (s < 60) return "just now";
  if (s < 3600) return Math.floor(s / 60) + " min ago";
  if (s < 86400) return Math.floor(s / 3600) + " h ago";
  return Math.floor(s / 86400) + " d ago";
};

let toastTimer;
function toast(msg, err = false) {
  const t = $("#toast");
  t.textContent = msg;
  t.className = "toast show" + (err ? " err" : "");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.className = "toast"), 3200);
}

// ---------- navigation ----------
$$(".nav").forEach((b) => b.addEventListener("click", () => {
  $$(".nav").forEach((x) => x.classList.toggle("active", x === b));
  $$(".page").forEach((p) => p.classList.toggle("active", p.id === "page-" + b.dataset.page));
  if (b.dataset.page === "logs" && $("#autoscroll").checked) $("#logs").scrollTop = 1e9;
}));

// ---------- connection UI ----------
function renderConn() {
  const c = S.conn || {};
  const st = c.state || "disconnected";
  const power = $("#powerBtn");
  power.className = "power " + st;
  const label = { disconnected: "Disconnected", connecting: "Connecting…", connected: "Connected", error: "Connection failed" }[st] || st;
  const cs = $("#connState");
  cs.textContent = label;
  cs.className = "conn-state " + st;
  const srv = $("#connServer");
  srv.classList.toggle("err", st === "error");
  if (st === "error") srv.textContent = c.error || "Unknown error";
  else if (c.serverName) srv.innerHTML = `${c.cc ? `<span class="flag">${flag(c.cc)}</span>` : ""}${esc(c.serverName)} <span class="cc">· ${esc(c.proto || "")}</span>`;
  else srv.textContent = "Pick a server or let Auto choose the best";
  $("#upRate").textContent = fmtBytes(c.up) + "/s";
  $("#downRate").textContent = fmtBytes(c.down) + "/s";
  $("#upTotal").textContent = fmtBytes(c.totalUp);
  $("#downTotal").textContent = fmtBytes(c.totalDown);
  $("#connLatency").textContent = c.latency ? c.latency + " ms" : "—";
  $("#connLatency").title = c.coldLatency ? `warm ${c.latency} ms · cold ${c.coldLatency} ms` : "";
  $("#connSince").textContent = st === "connected" && c.since ? "up " + uptime(c.since) : "latency";

  const side = $("#sideStatus");
  side.className = "side-status " + st;
  $("#ssTitle").textContent = label;
  const port = c.port || S.settings.port || 10809;
  const mode = (c.mode || S.settings.mode) === "proxy" ? "Proxy" : "TUN";
  $("#ssSub").textContent = st === "connected" ? `${mode} · 127.0.0.1:${port}` : `127.0.0.1:${port}`;
  $$("#tbody tr").forEach((tr) => tr.classList.toggle("live", st === "connected" && tr.dataset.id === c.serverId));
  renderFeatChips();
  renderSideStatus();
  renderCompactConn();
}
// chips for the 1.4.0 features on both connection cards
function renderFeatChips() {
  const c = S.conn || {};
  const live = c.state === "connected" || c.state === "connecting";
  const chips = [];
  if (live) {
    if (c.warp) chips.push(`<span class="feat-chip warp" title="Traffic leaves through Cloudflare WARP">WARP</span>`);
    if (c.exitIp) chips.push(`<span class="feat-chip" title="What websites see">exit ${c.exitCc ? flag(c.exitCc) + " " : ""}${esc(c.exitIp)}</span>`);
    if (c.cleanIp) chips.push(`<span class="feat-chip" title="Cloudflare edge IP used for this CDN config">clean IP ${esc(c.cleanIp)}</span>`);
    if (c.backups) chips.push(`<span class="feat-chip" title="Backup servers ready for auto-failover">${c.backups} backups${c.switches ? ` · ${c.switches} switch${c.switches > 1 ? "es" : ""}` : ""}</span>`);
    if (c.iranDirect) chips.push(`<span class="feat-chip" title="Iranian sites bypass the VPN">🇮🇷 direct</span>`);
    if (c.note) chips.push(`<span class="feat-chip note">${esc(c.note)}</span>`);
    if (c.warpAvail) chips.push(`<button class="feat-chip retry" data-retry-warp type="button" title="Switch back to WARP without reconnecting">Retry WARP</button>`);
  }
  ["#connFeat", "#cFeat"].forEach((id) => { const el = $(id); if (el) el.innerHTML = chips.join(""); });
}
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-retry-warp]");
  if (!b) return;
  b.disabled = true; b.textContent = "Checking WARP…";
  try { await call("RetryWarp"); toast("WARP is back on"); } catch {}
});
function renderCompactConn() {
  if (S.section === "openvpn") return renderCompactOvpnConn();
  const c = S.conn || {};
  const st = c.state || "disconnected";
  $("#cPower").className = "power " + st;
  const label = { disconnected: "Disconnected", connecting: "Connecting…", connected: "Connected", error: "Connection failed" }[st] || st;
  const cs = $("#cState");
  cs.textContent = label; cs.className = "conn-state " + st;
  const srv = $("#cServer");
  srv.classList.toggle("err", st === "error");
  if (st === "error") srv.textContent = c.error || "Unknown error";
  else if (c.serverName) srv.innerHTML = `${c.cc ? `<span class="flag">${flag(c.cc)}</span>` : ""}${esc(c.serverName)}`;
  else if (oActive()) srv.textContent = "OpenVPN is connected — connecting here switches to V2Ray/Xray";
  else srv.textContent = S.results.size ? "Tap to connect the best server, or pick one below" : "Run a test to find working servers";
  const r = c.serverId ? S.results.get(c.serverId) : null;
  const lat = st === "connected" && c.latency ? c.latency : r?.delay;
  $("#cLat").textContent = lat ? `${lat} ms` : "— ms";
  $("#cLat").title = st === "connected" && c.coldLatency ? `live: warm ${c.latency} ms · cold ${c.coldLatency} ms` : "tested latency (warm)";
  $("#cClean").innerHTML = r && r.clean >= 0 ? `<span class="score ${r.cleanLabel}">${r.clean} · ${r.cleanLabel}</span>` : "";
  $("#cRate").textContent = st === "connected" ? `↓ ${fmtBytes(c.down)}/s` : "";
  $$("#cList .cv-item").forEach((el) => el.classList.toggle("live", st === "connected" && el.dataset.id === c.serverId));
}
function renderCompactOvpnConn() {
  const c = O.conn || {};
  const st = c.state || "disconnected";
  $("#cPower").className = "power " + st;
  const label = { disconnected: "Disconnected", connecting: "Connecting…", connected: "Connected", error: "Connection failed" }[st] || st;
  const cs = $("#cState");
  cs.textContent = label + (st === "connecting" && c.stage ? ` · ${c.stage.toLowerCase()}` : ""); cs.className = "conn-state " + st;
  const srv = $("#cServer");
  srv.classList.toggle("err", st === "error");
  if (st === "error") srv.textContent = c.error || "Unknown error";
  else if (c.name) srv.innerHTML = `${c.cc ? `<span class="flag">${flag(c.cc)}</span>` : ""}${esc(c.name)}`;
  else if (!O.available) srv.textContent = O.message || "OpenVPN is not installed";
  else if (S.conn.state === "connected" || S.conn.state === "connecting") srv.textContent = "V2Ray/Xray is connected — connecting here switches to OpenVPN";
  else srv.textContent = O.profiles.size ? "Tap to connect the fastest server, or pick one below" : "Run a test to find working OpenVPN servers";
  const p = c.profileId ? O.profiles.get(c.profileId) : null;
  $("#cLat").textContent = p && p.rtt ? `${p.rtt} ms` : "— ms";
  $("#cLat").title = "OpenVPN handshake time from your PC";
  $("#cClean").innerHTML = st === "connected" && c.cleanLabel && c.clean >= 0 ? `<span class="score ${esc(c.cleanLabel)}">${c.clean} · ${esc(c.cleanLabel)}</span>`
    : st === "connected" && c.exitIp ? `<span class="chip-lat" title="exit IP">${c.exitCc ? `<span class="flag">${flag(c.exitCc)}</span>` : ""}${esc(c.exitIp)}</span>` : "";
  $("#cRate").textContent = st === "connected" ? `↓ ${fmtBytes(c.down)}/s` : "";
  $$("#cList .cv-item").forEach((el) => el.classList.toggle("live", st === "connected" && el.dataset.oid === c.profileId));
}
const labelRank = (r) => ({ Clean: 0, Medium: 1, Dirty: 3 }[r.cleanLabel] ?? 2);
// The compact list mirrors the full view exactly: same sort column, direction and filters,
// so "the first server" means the same thing in both layouts.
const sortName = { delay: "latency", coldMs: "cold latency", speedKBps: "speed", clean: "clean score", name: "name", cc: "country", isp: "ISP", exitIp: "exit IP", proto: "protocol" };
function bestList(n = 15) {
  return visibleRows().filter((r) => r.delay > 0).slice(0, n);
}
function renderCompactHead() {
  const el = $("#cListTitle");
  if (!el) return;
  const filtered = S.filter.trim() || S.label !== "all";
  el.textContent = `Best servers · by ${sortName[S.sortKey] || S.sortKey}${S.sortDir === -1 ? " (reversed)" : ""}${filtered ? " · filtered" : ""}`;
}
let cListQueued = false;
function renderCompactList() {
  if (cListQueued) return;
  cListQueued = true;
  requestAnimationFrame(() => {
    cListQueued = false;
    if (S.section === "openvpn") return renderCompactOvpnList();
    const live = S.conn.state === "connected" ? S.conn.serverId : null;
    const rows = bestList();
    renderCompactHead();
    $("#cList").innerHTML = rows.length ? rows.map((r) => `
      <button class="cv-item ${r.id === live ? "live" : ""}" data-id="${r.id}" title="${esc(r.name)} — click to connect">
        <span class="flag">${flag(r.cc) || "·"}</span>
        <span class="nm">${esc(r.name)}<small>${esc(r.proto === "hysteria2" ? "hy2" : r.proto)}${transportOf(r) ? " · " + esc(transportOf(r)) : ""}${r.isp ? " · " + esc(r.isp) : ""}</small></span>
        <span class="lat ${latClass(r.delay)}">${r.delay} ms</span>
        ${r.clean >= 0 ? `<span class="score ${r.cleanLabel}">${r.clean}</span>` : `<span class="score Unknown">—</span>`}
      </button>`).join("")
      : `<div class="cv-empty">${S.testing ? "Testing… working servers appear here" : "No tested servers yet. Press “Test all”."}</div>`;
  });
}
function renderCompactOvpnList() {
  const live = O.conn.state === "connected" ? O.conn.profileId : null;
  const rows = oBestList();
  const filtered = O.filter.trim() || O.chip !== "all";
  $("#cListTitle").textContent = `Fastest OpenVPN · by ${oSortName[O.sortKey] || O.sortKey}${O.sortDir === -1 ? " (reversed)" : ""}${filtered ? " · filtered" : ""}`;
  $("#cList").innerHTML = rows.length ? rows.map((p) => `
      <button class="cv-item ${p.id === live ? "live" : ""}" data-oid="${p.id}" title="${esc(p.name)} — click to connect">
        <span class="flag">${flag(p.cc) || "·"}</span>
        <span class="nm">${esc(p.name)}<small>${esc(srcName(p.source))} · ${esc(p.proto.toUpperCase())} ${p.port}${p.operator && p.source === "vpngate" ? " · " + esc(p.operator) : ""}</small></span>
        <span class="lat ${latClass(p.rtt)}">${p.rtt} ms</span>
        <span class="score Unknown">${esc(p.cc || "—")}</span>
      </button>`).join("")
    : `<div class="cv-empty">${O.testing ? "Probing… servers that answer appear here" : O.profiles.size ? "No server answered yet. Press “Test all”." : "No OpenVPN servers yet. Press “Test all”."}</div>`;
}
$("#cList").addEventListener("click", (e) => {
  const it = e.target.closest(".cv-item");
  if (!it) return;
  if (it.dataset.oid) { O.selected = it.dataset.oid; ovConnect(it.dataset.oid); return; }
  S.selected = it.dataset.id; call("Connect", it.dataset.id);
});
$("#cPower").addEventListener("click", () => {
  if (S.section === "openvpn") {
    if (oActive()) return call("DisconnectOvpn");
    if (O.selected && O.profiles.has(O.selected)) return ovConnect(O.selected);
    const top = oBestList(1)[0];
    if (top) { O.selected = top.id; return ovConnect(top.id); }
    return toast(O.profiles.size ? "No OpenVPN server answered yet — press Test all" : "No OpenVPN servers yet — press Test all", true);
  }
  const st = S.conn.state;
  if (st !== "connected" && st !== "connecting" && !(S.selected && S.results.has(S.selected))) {
    const top = bestList(1)[0];
    if (top) { S.selected = top.id; return call("Connect", top.id); }
  }
  $("#powerBtn").click();
});
$("#cTest").addEventListener("click", () => {
  if (S.section === "openvpn") return O.testing ? call("CancelOvpnTest") : ovStartTest(false);
  return S.testing ? call("CancelTest") : $("#testBtn").click();
});
function applyLayout(layout) {
  document.body.classList.toggle("compact", layout !== "full");
  if (layout === "full") showPage(S.section === "openvpn" ? "ovpn" : "servers");
  if (layout !== "full") { renderCompactList(); renderCompactConn(); }
}
async function setLayout(layout) {
  applyLayout(layout);
  try { S.settings = await API.SetLayout(layout); } catch (e) { S.settings.layout = layout; }
}
$("#toFull").addEventListener("click", () => setLayout("full"));
$("#toCompact").addEventListener("click", () => setLayout("compact"));
function uptime(since) {
  const s = Math.max(0, Math.floor(Date.now() / 1000 - since));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60;
  return h ? `${h}h ${m}m` : m ? `${m}m ${sec}s` : `${sec}s`;
}
setInterval(() => { if (S.conn.state === "connected") renderConn(); if (O.conn.state === "connected") renderOvpnConn(); }, 1000);

$("#powerBtn").addEventListener("click", async () => {
  const st = S.conn.state;
  if (st === "connected" || st === "connecting") return call("Disconnect");
  if (S.selected && S.results.has(S.selected)) return call("Connect", S.selected);
  try { await call("ConnectBest"); } catch {}
});
$("#autoBtn").addEventListener("click", async () => {
  try {
    const id = await call("ConnectBest");
    S.selected = id; renderTable();
    const r = S.results.get(id);
    if (r) toast(`Connecting to ${r.cleanLabel === "Clean" ? "best Clean" : "fastest"} server: ${r.name}`);
  } catch {}
});

function renderMode() {
  const mode = S.settings.mode || "tun";
  $$("#modeSeg button, #cModeSeg button").forEach((b) => b.classList.toggle("on", b.dataset.mode === mode));
  $("#sysProxy").checked = !!S.settings.systemProxy;
}
$$("#modeSeg button, #cModeSeg button").forEach((b) => b.addEventListener("click", async () => {
  S.settings.mode = b.dataset.mode;
  S.settings = await call("SaveSettings", S.settings);
  renderMode(); fillSettings();
  if (S.conn.state === "connected") toast("Mode saved — reconnect to apply");
  if (S.settings.mode === "tun" && !S.admin) toast("TUN mode needs VeePeeEn running as administrator", true);
}));
$("#sysProxy").addEventListener("change", async (e) => {
  S.settings.systemProxy = e.target.checked;
  S.settings = await call("SaveSettings", S.settings);
  fillSettings();
  if (S.conn.state === "connected") toast("Saved — reconnect to apply");
});

// ---------- tester UI ----------
const stageOrder = ["fetch", "tcp", "real", "exit", "fraud"];
function renderDataUsed(bytes, final = false) {
  if (bytes != null) { S.runBytes = bytes; S.runFinal = final; }
  const el = $("#dataUsed");
  const parts = [];
  if (S.runBytes) parts.push(`${S.runFinal ? "This run used" : "Data used so far"} <b>~${fmtBytes(S.runBytes)}</b>`);
  if (S.speedBytes) parts.push(`speed tests <b>~${fmtBytes(S.speedBytes)}</b>`);
  el.innerHTML = parts.join(" · ");
}
function resetStages() {
  $$(".stage").forEach((el) => {
    el.className = "stage";
    $("i", el).style.width = "0%";
    $(".st-count", el).textContent = "—";
  });
  S.runBytes = 0; S.runFinal = false; renderDataUsed();
}
function onProgress(p) {
  if (p.bytes) renderDataUsed(p.bytes);
  renderCompactProgress(p);
  if (p.stage === "parse") {
    $("#testSummary").textContent = p.message || `${p.done} unique servers`;
    return;
  }
  const el = $(`.stage[data-stage="${p.stage}"]`);
  if (!el) return;
  const idx = stageOrder.indexOf(p.stage);
  $$(".stage").forEach((s, i) => { if (i < idx && !s.classList.contains("done")) { s.classList.remove("active"); s.classList.add("done"); $("i", s).style.width = "100%"; } });
  const pct = p.total ? Math.min(100, (p.done / p.total) * 100) : 100;
  $("i", el).style.width = pct.toFixed(1) + "%";
  const finished = p.total === 0 || p.done >= p.total;
  el.classList.toggle("active", !finished && S.testing);
  el.classList.toggle("done", finished);
  let txt;
  switch (p.stage) {
    case "fetch": txt = `${p.done}/${p.total} subscriptions`; break;
    case "tcp": txt = `${p.done}/${p.total} · ${p.alive} alive`; break;
    case "real": txt = `${p.done}/${p.total} · ${p.alive} working`; break;
    case "exit": txt = p.total ? `${p.done}/${p.total} · ${p.alive ?? 0} exit IPs` : "—"; break;
    case "fraud": txt = p.total ? `${p.done}/${p.total} · ${p.alive} clean` : "off"; break;
  }
  if (p.elapsed && !finished) txt += ` · ${p.elapsed.toFixed(0)}s`;
  $(".st-count", el).textContent = txt;
}
const stageLabel = { fetch: "Fetching subscriptions", tcp: "Stage 1 · TCP", real: "Stage 2 · real test", exit: "Stage 3 · exit IP", fraud: "Stage 4 · clean check" };
function renderCompactProgress(p) {
  if (!p || !stageLabel[p.stage]) return;
  S.lastProgress = p;
  if (S.section === "openvpn") return;
  const pct = p.total ? Math.min(100, (p.done / p.total) * 100) : 100;
  $("#cBar").style.width = pct.toFixed(1) + "%";
  $("#cProgText").textContent = `${stageLabel[p.stage]} · ${p.done}/${p.total}${p.stage === "real" ? ` · ${p.alive} working` : ""}${p.bytes ? ` · ~${fmtBytes(p.bytes)}` : ""}`;
}
function setTesting(on) {
  S.testing = on;
  renderCompactProgressAll();
  $("#testBtn").classList.toggle("hidden", on);
  $("#cancelBtn").classList.toggle("hidden", !on);
  $("#retestBtn").disabled = on;
  renderCompactList();
  if (!on) $$(".stage.active").forEach((s) => s.classList.remove("active"));
}
$("#testBtn").addEventListener("click", async () => {
  resetStages();
  S.results.clear(); S.selected = null; renderTable(); closeDrawer();
  $("#testSummary").textContent = "Fetching subscriptions…";
  setTesting(true);
  try { await call("StartTest"); } catch { setTesting(false); }
});
$("#retestBtn").addEventListener("click", async () => {
  if (!S.results.size) return toast("Nothing to re-test yet — run Test all first", true);
  resetStages();
  S.results.clear(); renderTable();
  setTesting(true);
  try { await call("RetestResults"); } catch { setTesting(false); }
});
$("#cancelBtn").addEventListener("click", () => call("CancelTest"));

// ---------- results table ----------
const sortVal = (r, k) => {
  switch (k) {
    case "delay": return r.delay || 1e9;
    case "coldMs": return r.coldMs || 1e9;
    case "speedKBps": return r.speedTested ? -(r.speedKBps || 0) : 1e9;
    case "clean": return r.clean >= 0 ? -r.clean : 1e9;
    case "name": return (r.name || "").toLowerCase();
    case "cc": return r.cc || "~";
    case "isp": return (r.isp || "~").toLowerCase();
    case "exitIp": return r.exitIp || "~";
    default: return r[k] ?? "";
  }
};
function visibleRows() {
  const f = S.filter.trim().toLowerCase();
  let rows = [...S.results.values()];
  if (S.label !== "all") rows = rows.filter((r) => r.cleanLabel === S.label);
  if (f) rows = rows.filter((r) => [r.name, r.proto, r.cc, r.country, r.isp, r.org, r.exitIp, r.server, transportOf(r), ...(r.sources || [])].join(" ").toLowerCase().includes(f));
  const k = S.sortKey, d = S.sortDir;
  rows.sort((a, b) => { const x = sortVal(a, k), y = sortVal(b, k); return (x < y ? -1 : x > y ? 1 : 0) * d || (a.delay - b.delay); });
  return rows;
}
let renderQueued = false;
function renderTable() {
  if (renderQueued) return;
  renderQueued = true;
  requestAnimationFrame(() => { renderQueued = false; doRenderTable(); });
}
function doRenderTable() {
  const rows = visibleRows();
  const live = S.conn.state === "connected" ? S.conn.serverId : null;
  const html = rows.map((r) => {
    const tr = transportOf(r);
    const pending = S.testing && (r.stage || 0) < 4 && r.clean < 0;
    const score = r.clean >= 0
      ? `<span class="score ${r.cleanLabel}">${r.clean} · ${r.cleanLabel}</span>`
      : pending ? `<span class="score pending"><span class="spin"></span></span>` : `<span class="score Unknown">—</span>`;
    const cls = [r.id === S.selected ? "sel" : "", r.id === live ? "live" : "", S.newIds.has(r.id) ? "new" : ""].join(" ");
    return `<tr data-id="${r.id}" class="${cls}">
      <td class="name" title="${esc(r.name)}${r.sources?.length ? "\nfrom: " + esc(r.sources.join(", ")) : ""}">${esc(r.name)}${r.sources?.length ? `<small class="srcname">${esc(r.sources[0])}${r.sources.length > 1 ? ` +${r.sources.length - 1}` : ""}</small>` : ""}</td>
      <td><span class="proto ${esc(r.proto)}">${esc(r.proto === "hysteria2" ? "hy2" : r.proto)}${tr ? `<small>${esc(tr)}</small>` : ""}</span></td>
      <td>${r.cc ? `<span class="flag">${flag(r.cc)}</span><span class="cc">${esc(r.cc)}</span>` : pending && !r.exitIp ? `<span class="spin"></span>` : `<span class="cc">—</span>`}</td>
      <td class="num"><span class="lat ${latClass(r.delay)}">${r.delay ? r.delay + " ms" : "—"}</span></td>
      <td class="num"><span class="cold">${r.coldMs ? r.coldMs + " ms" : "—"}</span></td>
      <td class="num">${speedCell(r)}</td>
      <td class="mono">${esc(r.exitIp || "")}</td>
      <td class="isp" title="${esc(r.isp)}">${esc(r.isp || "")}</td>
      <td class="num">${score}</td>
      <td class="num"><button class="row-connect" data-act="connect">Connect</button></td>
    </tr>`;
  }).join("");
  $("#tbody").innerHTML = html;
  S.newIds.clear();
  $("#empty").classList.toggle("hidden", S.results.size > 0);
  $("#empty .empty-title").textContent = S.testing ? "Testing… working servers will appear here" : "No tested servers yet";
  $("#navCount").textContent = S.results.size ? S.results.size : "";
  renderCompactList();
  $$("thead th[data-k]").forEach((th) => {
    th.classList.toggle("sorted", th.dataset.k === S.sortKey);
    th.classList.toggle("asc", th.dataset.k === S.sortKey && S.sortDir === 1);
    th.classList.toggle("desc", th.dataset.k === S.sortKey && S.sortDir === -1);
  });
}
function speedCell(r) {
  if (S.speedBusy.has(r.id)) return `<span class="spin"></span>`;
  if (r.speedTested && r.speedKBps) return fmtSpeed(r.speedKBps);
  const label = r.speedTested ? `<span class="cc" title="${esc(r.speedErr || "failed")}">failed</span>` : "—";
  return `${label}<button class="row-speed" data-act="speed" title="Download a ${fmtBytes(S.settings.speedBytes || 524288)} sample through this server">Test</button>`;
}
const speedEst = (n) => n * ((S.settings.speedBytes || 524288) + 20480);
async function runSpeed(ids) {
  if (!ids.length) return toast("No servers in the list to test", true);
  if (S.speedRun?.running) return toast("A speed test is already running", true);
  ids.forEach((id) => S.speedBusy.add(id));
  S.speedRun = { running: true, done: 0, total: ids.length, ok: 0, bytes: 0 };
  renderSpeedBtn(); renderTable(); if (S.selected) refreshDrawer(S.selected);
  try { await API.StartSpeedTests(ids); }
  catch (e) { S.speedBusy.clear(); S.speedRun = null; renderSpeedBtn(); renderTable(); toast(String(e?.message ?? e), true); }
}
function testSpeed(id) { if (id) runSpeed([id]); }
function onSpeed(p) {
  S.speedRun = p;
  if (p.bytes) { S.speedBytes = (S.speedBase || 0) + p.bytes; renderDataUsed(); }
  if (!p.running) {
    S.speedBase = S.speedBytes;
    S.speedBusy.clear();
    toast(p.done < p.total ? `Speed test stopped: ${p.ok}/${p.total} measured · ~${fmtBytes(p.bytes)}` : `Speed test done: ${p.ok}/${p.total} measured · ~${fmtBytes(p.bytes)}`);
    renderTable(); if (S.selected) refreshDrawer(S.selected);
  }
  renderSpeedBtn();
}
function renderSpeedBtn() {
  const run = S.speedRun?.running;
  $("#speedBtn").classList.toggle("running", !!run);
  $("#speedBtnLabel").textContent = run ? `Cancel speed · ${S.speedRun.done}/${S.speedRun.total} · ${fmtBytes(S.speedRun.bytes || 0)}` : "Test speed";
}
function renderSpeedMenu() {
  const kb = Math.round((S.settings.speedBytes || 524288) / 1024);
  $("#speedNote").textContent = `Top of the current sorted/filtered list · ${kb} KB each · 2 at a time`;
  const avail = visibleRows().length;
  $$("#speedMenu [data-est]").forEach((em) => { const n = Math.min(+em.dataset.est, avail); em.textContent = `~${fmtBytes(speedEst(n))}${n < +em.dataset.est ? ` (${n})` : ""}`; });
  const cn = Math.max(1, Math.min(avail || 1, Number($("#speedCustomN").value) || 1));
  $("#speedCustomEst").textContent = `~${fmtBytes(speedEst(cn))}`;
}
const speedTop = (n) => visibleRows().slice(0, n).map((r) => r.id);
$("#speedBtn").addEventListener("click", (e) => {
  e.stopPropagation();
  if (S.speedRun?.running) { call("CancelSpeedTests"); return; }
  $("#exportMenu").classList.remove("open");
  renderSpeedMenu();
  $("#speedMenu").classList.toggle("open");
});
$("#speedMenu").addEventListener("click", (e) => {
  e.stopPropagation();
  const b = e.target.closest("button[data-n]");
  if (b) { $("#speedMenu").classList.remove("open"); runSpeed(speedTop(+b.dataset.n)); }
});
$("#speedCustomN").addEventListener("input", renderSpeedMenu);
$("#speedCustomGo").addEventListener("click", () => { $("#speedMenu").classList.remove("open"); runSpeed(speedTop(Math.max(1, Number($("#speedCustomN").value) || 1))); });
function refreshDrawer(id) { if (S.selected === id && $("#drawer").classList.contains("open")) openDrawer(id); }
$$("thead th[data-k]").forEach((th) => th.addEventListener("click", () => {
  if (S.sortKey === th.dataset.k) S.sortDir *= -1; else { S.sortKey = th.dataset.k; S.sortDir = 1; }
  renderTable();
}));
$("#filter").addEventListener("input", (e) => { S.filter = e.target.value; renderTable(); });
$$("#chips .chip").forEach((c) => c.addEventListener("click", () => {
  S.label = c.dataset.f;
  $$("#chips .chip").forEach((x) => x.classList.toggle("on", x === c));
  renderTable();
}));
$("#tbody").addEventListener("click", (e) => {
  const tr = e.target.closest("tr");
  if (!tr) return;
  S.selected = tr.dataset.id;
  if (e.target.dataset.act === "connect") { call("Connect", S.selected); renderTable(); return; }
  if (e.target.dataset.act === "speed") { testSpeed(S.selected); return; }
  renderTable();
  openDrawer(S.selected);
});
$("#tbody").addEventListener("dblclick", (e) => {
  const tr = e.target.closest("tr");
  if (tr) call("Connect", tr.dataset.id);
});

// ---------- details drawer ----------
function openDrawer(id) {
  const r = S.results.get(id);
  if (!r) return;
  closeOvpnDrawer();
  $("#drawer").classList.add("open");
  const sb = $("#drSpeed");
  sb.disabled = S.speedBusy.has(id) || !!S.speedRun?.running;
  sb.textContent = S.speedBusy.has(id) ? "Testing speed…" : r.speedTested ? "Re-test speed" : "Test speed";
  $("#drTitle").textContent = r.name;
  $("#drSub").innerHTML = `${esc(r.proto)} ${esc(transportOf(r))} · ${esc(r.server)}:${r.port}`;
  const f = r.fraud;
  const label = r.cleanLabel || "Unknown";
  const flagHtml = (k, v) => {
    const bad = ["vpn", "proxy", "tor", "datacenter", "abuser", "hosting"].includes(k) && v === "yes";
    const good = ["vpn", "proxy", "tor", "datacenter", "abuser", "hosting"].includes(k) && v === "no";
    return `<span class="fl ${bad ? "bad" : good ? "good" : ""}">${esc(k)}: ${esc(v)}</span>`;
  };
  const srcs = (f?.detail || []).map((s) => `
    <div class="src">
      <div class="src-head"><span>${esc(s.name)}</span>${s.ok ? `<span class="score ${scoreLabel(s.score)}">${s.score}</span>` : `<span class="score Unknown">n/a</span>`}</div>
      ${Object.keys(s.flags || {}).length ? `<div class="flags">${Object.entries(s.flags).filter(([, v]) => v !== "").map(([k, v]) => flagHtml(k, v)).join("")}</div>` : ""}
      ${s.error ? `<div class="src-err">${esc(s.error)}</div>` : ""}
    </div>`).join("");
  $("#drBody").innerHTML = `
    <div class="big-score ${label}">
      <div class="num">${r.clean >= 0 ? r.clean : "—"}</div>
      <div><div style="font-weight:700">${label === "Unknown" ? "Clean score unavailable" : label}</div>
      <div class="cc">${f ? `${f.sources} of 3 sources answered` : "Stage 4 not run for this server"}</div></div>
    </div>
    <div class="section-label">Connection</div>
    <div class="kv">
      <div>Latency (warm)</div><div>${r.delay ? r.delay + " ms" : "—"} ${r.delays?.length ? `<span class="cc">(warm requests: ${r.delays.join(" / ")} ms${r.reused < r.delays.length ? ` · ${r.reused}/${r.delays.length} reused the tunnel` : ""})</span>` : ""}</div>
      <div>Cold</div><div>${r.coldMs ? r.coldMs + " ms" : "—"} <span class="cc">first request incl. handshake</span></div>
      <div>Confirmed</div><div>${r.confirmed ? "yes (2nd URL)" : "—"}</div>
      <div>Source</div><div>${r.sources?.length ? esc(r.sources.join(", ")) : "—"}</div>
      <div>TCP connect</div><div>${r.tcpMs ? r.tcpMs + " ms" : r.udp ? "UDP (skipped)" : "—"}</div>
      <div>Speed</div><div>${S.speedBusy.has(r.id) ? `<span class="spin"></span> testing…` : r.speedTested ? (fmtSpeed(r.speedKBps) || "failed") : "not tested"}${r.speedErr ? ` <span class="cc">(${esc(r.speedErr)})</span>` : ""}</div>
      <div>Exit IP</div><div>${esc(r.exitIp || "—")}</div>
      <div>Country</div><div>${r.cc ? flag(r.cc) + " " : ""}${esc(r.country || r.cc || "—")}</div>
      <div>ISP / Org</div><div>${esc([r.isp, r.org].filter(Boolean).join(" / ") || "—")}</div>
      <div>AS</div><div>${esc(r.as || "—")}</div>
    </div>
    <div class="section-label">Fraud / cleanliness sources</div>
    ${srcs || `<div class="cc">No data.</div>`}`;
}
const scoreLabel = (s) => (s >= 70 ? "Clean" : s >= 40 ? "Medium" : "Dirty");
function closeDrawer() { $("#drawer").classList.remove("open"); }
$("#drClose").addEventListener("click", closeDrawer);
$("#drConnect").addEventListener("click", () => S.selected && call("Connect", S.selected));
$("#drSpeed").addEventListener("click", () => testSpeed(S.selected));
$("#drCopy").addEventListener("click", async () => {
  const r = S.results.get(S.selected);
  if (r) { await call("CopyText", r.link); toast("Link copied"); }
});
document.addEventListener("keydown", (e) => { if (e.key === "Escape") { closeDrawer(); if (!S.upd?.downloading) closeUpdate(); } });

// ---------- export ----------
$("#exportBtn").addEventListener("click", (e) => { e.stopPropagation(); $("#exportMenu").classList.toggle("open"); });
document.addEventListener("click", () => { $("#exportMenu").classList.remove("open"); $("#speedMenu").classList.remove("open"); });
$("#exportMenu").addEventListener("click", async (e) => {
  const x = e.target.dataset.x;
  try {
    if (x === "copy" || x === "copyClean") {
      const n = await call("CopyExport", x === "copyClean");
      toast(`Copied a base64 subscription with ${n} servers — paste it into v2rayN / Hiddify / NekoBox`);
    } else if (x === "save") {
      const p = await call("SaveExport", false);
      if (p) toast("Saved to " + p);
    }
  } catch {}
});

// ---------- subscriptions ----------
function renderSubs() {
  $("#subList").innerHTML = S.subs.map((s) => `
    <div class="sub-item ${s.enabled ? "" : "off"}" data-url="${esc(s.url)}">
      <label class="switch"><input type="checkbox" ${s.enabled ? "checked" : ""} data-act="toggle" /><span></span></label>
      <div style="min-width:0"><div class="sub-name">${esc(s.name || s.url)}</div><div class="sub-url" title="${esc(s.url)}">${esc(s.url)}</div></div>
      <div class="sub-stat">${s.lastFetched ? `<b>${s.lastCount}</b> links${s.lastVia ? `<span class="via">${esc(s.lastVia)}</span>` : ""}<br>${ago(s.lastFetched)}` : "not fetched yet"}
        ${s.lastError ? `<span class="err" title="${esc(s.lastError)}">${esc(s.lastError)}</span>` : ""}</div>
      <button class="icon-btn" data-act="remove" title="Remove">✕</button>
      ${subStatsHtml(s.stats)}
    </div>`).join("");
  renderBestSources();
}
function subStatsHtml(x) {
  if (!x) return "";
  const cell = (cls, v, l, t = "") => `<div class="${cls}" title="${t}"><b>${v}</b>${l}</div>`;
  return `<div class="sub-stats" title="Last full test, ${ago(x.runAt)}">
    ${cell("", x.links, "links")}${cell("", x.parsed, "parsed", "unique servers parsed from this subscription")}
    ${cell("", x.alive, "TCP alive")}${cell("", x.working, "working", "passed the real proxied test")}
    ${cell("rate", x.rate.toFixed(1) + "%", "success", "working ÷ parsed")}
    ${cell("c", x.clean, "clean")}${cell("m", x.medium, "medium")}${cell("d", x.dirty, "dirty")}
  </div>`;
}
function renderBestSources() {
  const l = S.subs.filter((s) => s.enabled && s.stats && s.stats.parsed >= 5)
    .sort((a, b) => b.stats.rate - a.stats.rate || b.stats.working - a.stats.working).slice(0, 3);
  $("#bestSources").innerHTML = l.length
    ? `<span>Best sources:</span>` + l.map((s) => `<span class="bs" title="${esc(s.url)}"><b>${esc(s.name)}</b> <i>${s.stats.rate.toFixed(1)}%</i> · ${s.stats.working}/${s.stats.parsed}${s.stats.clean ? ` · ${s.stats.clean} clean` : ""}</span>`).join("")
    : "";
}
$("#subList").addEventListener("click", async (e) => {
  const item = e.target.closest(".sub-item");
  if (!item) return;
  if (e.target.dataset.act === "remove") { S.subs = await call("RemoveSubscription", item.dataset.url); renderSubs(); }
});
$("#subList").addEventListener("change", async (e) => {
  const item = e.target.closest(".sub-item");
  if (item && e.target.dataset.act === "toggle") { S.subs = await call("SetSubscriptionEnabled", item.dataset.url, e.target.checked); renderSubs(); }
});
$("#addSubBtn").addEventListener("click", async () => {
  const url = $("#subUrl").value.trim();
  if (!url) return;
  try { S.subs = await call("AddSubscription", url, $("#subName").value.trim()); $("#subUrl").value = ""; $("#subName").value = ""; renderSubs(); toast("Subscription added"); } catch {}
});
$("#subUrl").addEventListener("keydown", (e) => { if (e.key === "Enter") $("#addSubBtn").click(); });
$("#fetchSubsBtn").addEventListener("click", async () => {
  const b = $("#fetchSubsBtn");
  b.disabled = true; b.textContent = "Fetching…";
  try { S.subs = await call("FetchSubscriptions"); renderSubs(); } catch {}
  b.disabled = false; b.textContent = "Fetch now";
});
$("#restoreSubsBtn").addEventListener("click", async () => { S.subs = await call("RestoreDefaultSubscriptions"); renderSubs(); toast("Default subscriptions restored"); });

// ---------- settings ----------
function fillSettings() {
  $$("[data-s]").forEach((el) => {
    const v = S.settings[el.dataset.s];
    if (el.type === "checkbox") el.checked = !!v; else el.value = v ?? "";
  });
  renderDnsHint();
}
function renderDnsHint() {
  const on = $('[data-s="tunnelDns"]').checked;
  $("#remoteDnsWrap").classList.toggle("disabled", !on);
  $('[data-s="remoteDns"]').disabled = !on;
  $("#dnsHint").textContent = on
    ? "On: lookups use DoH through the proxy (no DNS leak). Server domains still resolve with system DNS."
    : "Off: no in-app DNS. Lookups go to your system/ISP resolver directly (faster to set up, but visible to your ISP and may be filtered). Tests also run without any in-app DNS. Reconnect to apply.";
}
let saveTimer;
$("#settingsForm").addEventListener("input", () => {
  clearTimeout(saveTimer);
  renderDnsHint();
  saveTimer = setTimeout(async () => {
    const s = { ...S.settings };
    $$("[data-s]").forEach((el) => {
      const k = el.dataset.s;
      if (el.type === "checkbox") s[k] = el.checked;
      else if (el.type === "number") s[k] = Number(el.value) || 0;
      else s[k] = el.value.trim();
    });
    S.settings = await call("SaveSettings", s);
    renderMode(); renderConn(); renderClean();
  }, 400);
});
$("#setTabs").addEventListener("click", (e) => {
  const b = e.target.closest("button[data-tab]");
  if (!b) return;
  $$("#setTabs button").forEach((x) => x.classList.toggle("active", x === b));
  $$(".set-pane").forEach((p) => p.classList.toggle("active", p.dataset.pane === b.dataset.tab));
});
$("#resetBtn").addEventListener("click", async () => { S.settings = await call("ResetSettings"); fillSettings(); renderMode(); toast("Settings reset"); });
$("#openDirBtn").addEventListener("click", () => call("OpenDataDir"));


// ---------- connectivity features (1.4.0) ----------
S.warp = {}; S.cleanIps = { ips: [] }; S.scan = {};
function renderWarp() {
  const w = S.warp || {};
  const el = $("#warpInfo");
  el.classList.toggle("ok", !!w.configured);
  el.innerHTML = w.configured
    ? `<b>WARP account ready</b> · ${w.source === "imported" ? "imported config" : "free account"} · ${esc(w.address || "")}${w.createdAt ? " · since " + new Date(w.createdAt * 1000).toLocaleDateString() : ""}`
    : "No WARP account yet. Set up a free one (tries directly, then through the VPN if Cloudflare is blocked) or import your own WireGuard/WARP+ config.";
  $("#warpSetupBtn").textContent = w.configured ? "Get a new free account" : "Set up free WARP (~5 KB)";
  $("#warpResetBtn").classList.toggle("hidden", !w.configured);
  const chk = $('[data-s="warpChain"]');
  chk.closest("label").classList.toggle("disabled", !w.configured);
  chk.disabled = !w.configured;
}
async function renderCleanEstimate() {
  if (S.scan && S.scan.running) return;
  try {
    const est = await API.CleanScanEstimate();
    const st = S.cleanIps || {};
    const when = st.scannedAt ? ` · last scan ${new Date(st.scannedAt * 1000).toLocaleString()}: ${st.ips?.length || 0} working of ${st.tested}` : "";
    const err = S.scan && S.scan.error ? ` · ${S.scan.error}` : "";
    $("#cleanScanInfo").textContent = `Uses at most ~${fmtBytes(est)}${when}${err}`;
  } catch {}
}
function renderClean() {
  const sc = S.scan || {};
  $("#cleanScanBtn").textContent = sc.running ? "Cancel scan" : "Scan";
  if (sc.running) {
    $("#cleanScanInfo").textContent = `Scanning ${sc.done}/${sc.total} · ${sc.ok} answered · ~${fmtBytes(sc.bytes)}${sc.host ? " · via " + sc.host : ""}`;
  } else renderCleanEstimate();
  const ips = (S.cleanIps && S.cleanIps.ips) || [];
  const use = S.settings.cleanIpUse || 5;
  $("#cleanList").innerHTML = ips.slice(0, 12).map((c, i) =>
    `<span class="cip" title="Click to copy · cold ${c.coldMs} ms${i < use ? " · in use" : ""}" data-ip="${esc(c.ip)}" style="${i < use ? "" : "opacity:.6"}">${esc(c.ip)}<i>${c.ms} ms${c.colo ? " · " + esc(c.colo) : ""}</i></span>`).join("");
}
$("#cleanList").addEventListener("click", (e) => { const t = e.target.closest(".cip"); if (t) { call("CopyText", t.dataset.ip); toast("Copied " + t.dataset.ip); } });
$("#cleanScanBtn").addEventListener("click", async () => {
  if (S.scan && S.scan.running) return call("CancelCleanScan");
  try {
    const est = await API.CleanScanEstimate();
    if (!confirm(`Scan ${S.settings.cleanIpSample} Cloudflare IPs from your network?\nThis uses at most ~${fmtBytes(est)} of data and takes under a minute. It runs directly, not through the VPN.`)) return;
    S.scan = { running: true, done: 0, total: 0, ok: 0, bytes: 0 }; renderClean();
    await call("StartCleanScan");
  } catch { S.scan = {}; renderClean(); }
});
$("#warpSetupBtn").addEventListener("click", async () => {
  const b = $("#warpSetupBtn"); b.disabled = true; b.textContent = "Setting up…";
  try { S.warp = await call("SetupWarp"); toast("WARP account ready. Turn on “Chain every connection through WARP” to use it."); } catch {}
  b.disabled = false; renderWarp();
});
$("#warpImportBtn").addEventListener("click", () => $("#warpImportBox").classList.toggle("hidden"));
$("#warpConfSave").addEventListener("click", async () => {
  try { S.warp = await call("ImportWarp", $("#warpConf").value); $("#warpConf").value = ""; $("#warpImportBox").classList.add("hidden"); toast("WireGuard config saved"); renderWarp(); } catch {}
});
$("#warpResetBtn").addEventListener("click", async () => {
  if (!confirm("Remove the saved WARP account? WARP chaining turns off.")) return;
  S.warp = await call("ResetWarp");
  if (S.settings.warpChain) { S.settings = await call("SaveSettings", { ...S.settings, warpChain: false }); fillSettings(); }
  renderWarp();
});

// ---------- logs ----------
const logLines = [];
let logQueued = false;
function addLog(line) {
  logLines.push(line);
  if (logLines.length > 3000) logLines.splice(0, logLines.length - 3000);
  if (logQueued) return;
  logQueued = true;
  setTimeout(() => {
    logQueued = false;
    const el = $("#logs");
    el.textContent = logLines.join("\n");
    if ($("#autoscroll").checked) el.scrollTop = el.scrollHeight;
  }, 200);
}
$("#clearLogsBtn").addEventListener("click", () => { logLines.length = 0; $("#logs").textContent = ""; call("ClearLogs"); });

// ---------- updates ----------
// The backend checks a few KB on startup (+ every 6h if enabled). Nothing downloads until the user
// confirms in the dialog; then it downloads, verifies SHA-256, disconnects, installs silently and restarts.
S.upd = {};
const mb = (n) => (n ? (n / 1048576).toFixed(1) + " MB" : "");
function renderUpdate() {
  const u = S.upd || {};
  const busy = u.downloading || u.installing;
  const show = !!(u.enabled && u.available);
  const pct = u.total ? Math.min(100, (u.done / u.total) * 100) : 0;
  const pillText = u.installing ? "Installing…" : u.downloading ? `Updating ${pct.toFixed(0)}%` : `Update ${u.version ? "v" + u.version : ""}`;
  ["#updPill", "#cUpdPill"].forEach((id) => {
    const el = $(id); if (!el) return;
    el.classList.toggle("hidden", !show);
    el.classList.toggle("busy", !!busy);
    $("span", el).textContent = pillText;
    el.title = show ? `VeePeeEn ${u.version} is available (you have ${u.current}). Click for details.` : "";
  });
  // settings status line
  const stEl = $("#updStatus");
  if (stEl) {
    stEl.textContent = !u.enabled ? "Updates are not available in this build."
      : u.checking ? "Checking…"
      : u.error ? "Last check failed: " + u.error
      : u.available ? `Version ${u.version} is available.`
      : u.checkedAt ? `You have the latest version (${u.current}) · checked ${ago(u.checkedAt)}`
      : "Not checked yet.";
    $("#updCheckBtn").disabled = !u.enabled || u.checking || busy;
  }
  // dialog
  $("#updTitle").textContent = u.version ? `Update to VeePeeEn ${u.version}` : "Update available";
  $("#updMeta").textContent = [u.current ? `you have ${u.current}` : "", mb(u.size), u.published ? String(u.published).slice(0, 10) : ""].filter(Boolean).join(" · ");
  $("#updNotes").textContent = (u.notes || "").trim();
  $("#updProg").classList.toggle("hidden", !(busy || (u.done > 0 && u.dlError)));
  $("#updBar").style.width = (u.installing ? 100 : pct).toFixed(1) + "%";
  $("#updProgText").textContent = u.installing ? "Verified · disconnecting and starting the installer…"
    : `${mb(u.done) || "0 MB"} / ${mb(u.total || u.size) || "?"}${u.total ? ` · ${pct.toFixed(0)}%` : ""}${u.source ? " · " + u.source : ""}`;
  const err = u.dlError && u.dlError !== "cancelled" ? u.dlError : "";
  $("#updErr").classList.toggle("hidden", !err);
  $("#updErr").textContent = err ? "Update failed: " + err : "";
  $("#updGo").classList.toggle("hidden", !!busy);
  $("#updGo").textContent = u.dlError ? (u.done > 0 ? "Resume download" : "Retry") : "Download & install";
  $("#updGo").disabled = !u.available;
  $("#updCancel").classList.toggle("hidden", !u.downloading);
  $("#updLater").classList.toggle("hidden", !!busy);
  $("#updClose").classList.toggle("hidden", !!u.installing);
}
function openUpdate() { renderUpdate(); $("#updModal").classList.remove("hidden"); }
function closeUpdate() { if (!S.upd.installing) $("#updModal").classList.add("hidden"); }
$("#updPill").addEventListener("click", openUpdate);
$("#cUpdPill").addEventListener("click", openUpdate);
$("#updClose").addEventListener("click", closeUpdate);
$("#updLater").addEventListener("click", closeUpdate);
$("#updModal").addEventListener("click", (e) => { if (e.target.id === "updModal" && !S.upd.downloading) closeUpdate(); });
$("#updGo").addEventListener("click", async () => {
  S.upd = { ...S.upd, dlError: "" }; renderUpdate();
  try { await API.StartUpdate(); }
  catch (e) { S.upd = { ...S.upd, dlError: String(e?.message ?? e) }; renderUpdate(); }
});
$("#updCancel").addEventListener("click", () => call("CancelUpdate"));
$("#updCheckBtn").addEventListener("click", async () => {
  S.upd = { ...S.upd, checking: true }; renderUpdate();
  try { S.upd = await API.CheckForUpdates(); } catch (e) { S.upd = { ...S.upd, checking: false, error: String(e?.message ?? e) }; }
  renderUpdate();
  if (S.upd.available) toast(`VeePeeEn ${S.upd.version} is available`);
});

// ---------- OpenVPN section (separate list, sources, tester and connection) ----------
// Only one connection type is active at a time; the backend stops the other one on connect.
const O = {
  profiles: new Map(), sources: [], conn: { state: "disconnected" }, testing: false,
  sortKey: "rtt", sortDir: 1, filter: "", chip: "all", selected: null, newIds: new Set(),
  available: true, message: "", version: "", admin: true, runBytes: 0, runFinal: false, lastProgress: null,
};
S.section = "xray";
const oActive = () => ["connected", "connecting"].includes(O.conn.state);
const fmtMbit = (bps) => (bps ? (bps >= 1e7 ? (bps / 1e6).toFixed(0) : (bps / 1e6).toFixed(1)) + " Mb/s" : "");
const srcName = (id) => ({ vpngate: "VPN Gate", vpnbook: "VPNBook", imported: "Imported" }[id] || id);
const oSortVal = (p, k) => {
  switch (k) {
    case "rtt": return p.ok ? p.rtt : p.tested ? 1e9 : 2e9;
    case "upPing": return p.upPing || 1e9;
    case "upSpeed": return p.upSpeed ? -p.upSpeed : 1e18;
    case "upSessions": return p.upSessions ? -p.upSessions : 1e9;
    case "upScore": return p.upScore ? -p.upScore : 1e18;
    case "name": return (p.name || "").toLowerCase();
    case "cc": return p.cc || "~";
    case "proto": return p.proto + ":" + String(p.port).padStart(5, "0");
    case "operator": return (p.operator || "~").toLowerCase();
    default: return p[k] ?? "";
  }
};
// Shared by the full table and the compact list (same sort column, direction and filters).
function oVisibleRows() {
  const f = O.filter.trim().toLowerCase();
  let rows = [...O.profiles.values()];
  if (O.chip === "ok") rows = rows.filter((p) => p.ok);
  else if (O.chip === "udp" || O.chip === "tcp") rows = rows.filter((p) => p.proto === O.chip);
  if (f) rows = rows.filter((p) => [p.name, p.cc, p.country, p.operator, p.host, p.ip, p.proto, String(p.port), srcName(p.source), p.cipher].join(" ").toLowerCase().includes(f));
  const k = O.sortKey, d = O.sortDir;
  rows.sort((a, b) => { const x = oSortVal(a, k), y = oSortVal(b, k); return (x < y ? -1 : x > y ? 1 : 0) * d || (oSortVal(a, "rtt") - oSortVal(b, "rtt")); });
  return rows;
}
const oBestList = (n = 15) => oVisibleRows().filter((p) => p.ok).slice(0, n);
const oSortName = { rtt: "handshake", upPing: "VG ping", upSpeed: "VG speed", upSessions: "sessions", upScore: "score", name: "name", cc: "country", proto: "protocol", operator: "operator" };

function setSection(sec, persist = true) {
  S.section = sec === "openvpn" ? "openvpn" : "xray";
  $$("#cKindSeg button").forEach((b) => b.classList.toggle("on", b.dataset.sec === S.section));
  $("#cModeSeg").classList.toggle("hidden", S.section === "openvpn");
  renderCompactList(); renderCompactConn(); renderCompactProgressAll();
  if (persist) API.SetSection(S.section).then((s) => { if (s) S.settings = s; }).catch(() => {});
}
function showPage(page) {
  $$(".nav").forEach((x) => x.classList.toggle("active", x.dataset.page === page));
  $$(".page").forEach((p) => p.classList.toggle("active", p.id === "page-" + page));
}
$$("#cKindSeg button").forEach((b) => b.addEventListener("click", () => {
  setSection(b.dataset.sec);
  showPage(S.section === "openvpn" ? "ovpn" : "servers");
}));
$$('.nav[data-page="servers"], .nav[data-page="ovpn"]').forEach((b) => b.addEventListener("click", () => setSection(b.dataset.page === "ovpn" ? "openvpn" : "xray")));

function renderCompactProgressAll() {
  const ov = S.section === "openvpn";
  const on = ov ? O.testing : S.testing;
  $("#cProgress").classList.toggle("hidden", !on);
  $("#cTest").textContent = on ? "Cancel test" : "Test all";
  const p = ov ? O.lastProgress : S.lastProgress;
  if (!on || !p) return;
  if (ov) {
    const pct = p.total ? Math.min(100, (p.done / p.total) * 100) : 100;
    $("#cBar").style.width = pct.toFixed(1) + "%";
    $("#cProgText").textContent = p.stage === "fetch" ? `Fetching lists · ${p.done}/${p.total}` : `Handshake probe · ${p.done}/${p.total} · ${p.ok || 0} answer${p.bytes ? ` · ~${fmtBytes(p.bytes)}` : ""}`;
  } else renderCompactProgress(p);
}

// ----- connection card -----
function renderOvpnConn() {
  const c = O.conn || {};
  const st = c.state || "disconnected";
  $("#oPower").className = "power " + st;
  const label = { disconnected: "Disconnected", connecting: "Connecting…", connected: "Connected", error: "Connection failed" }[st] || st;
  $("#oState").textContent = label + (st === "connecting" && c.stage ? ` · ${c.stage.toLowerCase()}` : "");
  $("#oState").className = "conn-state " + st;
  const srv = $("#oServer");
  srv.classList.toggle("err", st === "error");
  if (st === "error") srv.textContent = c.error || "Unknown error";
  else if (c.name) srv.innerHTML = `${c.cc ? `<span class="flag">${flag(c.cc)}</span>` : ""}${esc(c.name)} <span class="cc">· ${esc((c.proto || "").toUpperCase())} ${c.port || ""}</span>`;
  else srv.textContent = O.profiles.size ? "Pick an OpenVPN server or let Auto choose the fastest" : "Press Test all to load and probe free OpenVPN servers";
  const meta = [];
  if (!O.available) meta.push(`<span class="ov-chip bad">${esc(O.message || "OpenVPN is not installed")}</span>`);
  else if (!O.admin) meta.push(`<span class="ov-chip bad">Needs administrator rights</span><button class="btn small" id="oAdminBtn">Restart as administrator</button>`);
  if (st === "connected" || st === "connecting") {
    if (c.driver) meta.push(`<span class="ov-chip" title="${esc(c.adapter || "")}">${esc(c.driver)}</span>`);
    if (c.localIp) meta.push(`<span class="ov-chip mono" title="tunnel address">${esc(c.localIp)}</span>`);
    meta.push(`<span class="ov-chip">${c.tunnelDns ? "tunnel DNS" : "system DNS"}</span>`);
  }
  if (st === "connected") {
    if (c.clean >= 0 && c.cleanLabel) meta.push(`<span class="score ${esc(c.cleanLabel)}" title="${esc(c.exitIp || "")}">${c.clean} · ${esc(c.cleanLabel)}</span>`);
    meta.push(`<button class="btn small" id="oCleanBtn" ${c.checking ? "disabled" : ""} title="Ask ip-api.com, ipapi.is and proxycheck.io about the exit IP (~10 KB)">${c.checking ? "Checking…" : c.fraud ? "Re-check clean" : "Check clean"}</button>`);
  }
  $("#oMeta").innerHTML = meta.join("");
  $("#oUpRate").textContent = fmtBytes(c.up) + "/s";
  $("#oDownRate").textContent = fmtBytes(c.down) + "/s";
  $("#oUpTotal").textContent = fmtBytes(c.totalUp);
  $("#oDownTotal").textContent = fmtBytes(c.totalDown);
  $("#oExit").innerHTML = c.exitIp ? `${c.exitCc ? `<span class="flag">${flag(c.exitCc)}</span>` : ""}${esc(c.exitIp)}` : "—";
  $("#oSince").textContent = st === "connected" && c.since ? "up " + uptime(c.since) : "exit IP";
  $$("#oBody tr").forEach((tr) => tr.classList.toggle("live", st === "connected" && tr.dataset.id === c.profileId));
  renderSideStatus();
  renderCompactConn();
}
$("#oMeta").addEventListener("click", async (e) => {
  if (e.target.id === "oCleanBtn") { try { await call("CheckOvpnExit"); } catch {} }
  if (e.target.id === "oAdminBtn") { try { await call("RestartAsAdmin"); } catch {} }
});
function renderSideStatus() {
  const xray = ["connected", "connecting"].includes(S.conn.state);
  if (!oActive() && !(O.conn.state === "error" && !xray)) return; // the xray renderer owns it
  const c = O.conn;
  const st = c.state;
  $("#sideStatus").className = "side-status " + st;
  $("#ssTitle").textContent = { connected: "OpenVPN connected", connecting: "OpenVPN connecting…", error: "OpenVPN failed" }[st] || st;
  $("#ssSub").textContent = st === "connected" ? (c.exitIp || c.localIp || c.name || "") : c.name || "";
}
$("#oPower").addEventListener("click", async () => {
  if (oActive()) return call("DisconnectOvpn");
  if (O.selected && O.profiles.has(O.selected)) return ovConnect(O.selected);
  try { const id = await call("ConnectBestOvpn"); O.selected = id; renderOvpnTable(); } catch {}
});
$("#oAutoBtn").addEventListener("click", async () => {
  try {
    const id = await call("ConnectBestOvpn");
    O.selected = id; renderOvpnTable();
    const p = O.profiles.get(id);
    if (p) toast(`Connecting to the fastest OpenVPN server: ${p.name}`);
  } catch {}
});
async function ovConnect(id) {
  const p = O.profiles.get(id);
  if (p && p.needsAuth && !p.hasCreds) { O.selected = id; openOvpnDrawer(id); return toast("This server needs a username and password", true); }
  if (S.conn.state === "connected" || S.conn.state === "connecting") toast("Switching to OpenVPN: the v2ray/xray connection is stopped");
  try { await call("ConnectOvpn", id); } catch {}
}

// ----- tester -----
function ovResetStages() {
  $$("[data-ostage]").forEach((el) => { el.className = "stage"; $("i", el).style.width = "0%"; $(".st-count", el).textContent = "—"; });
  O.runBytes = 0; O.runFinal = false; renderOvpnData();
}
function renderOvpnData() {
  $("#oDataUsed").innerHTML = O.runBytes ? `${O.runFinal ? "This run used" : "Data used so far"} <b>~${fmtBytes(O.runBytes)}</b>` : "";
}
function onOvpnProgress(p) {
  O.lastProgress = p;
  if (p.bytes) { O.runBytes = p.bytes; renderOvpnData(); }
  const el = $(`[data-ostage="${p.stage}"]`);
  if (el) {
    if (p.stage === "probe") { const f = $('[data-ostage="fetch"]'); if (!f.classList.contains("done")) { f.classList.add("done"); $("i", f).style.width = "100%"; } }
    const pct = p.total ? Math.min(100, (p.done / p.total) * 100) : 100;
    $("i", el).style.width = pct.toFixed(1) + "%";
    const fin = !p.total || p.done >= p.total;
    el.classList.toggle("active", !fin && O.testing);
    el.classList.toggle("done", fin);
    $(".st-count", el).textContent = p.stage === "fetch" ? `${p.done}/${p.total} lists` : `${p.done}/${p.total} · ${p.ok || 0} answered${p.elapsed && !fin ? ` · ${p.elapsed.toFixed(0)}s` : ""}`;
  }
  if (S.section === "openvpn") renderCompactProgressAll();
}
function setOvpnTesting(on) {
  O.testing = on;
  $("#oTestBtn").classList.toggle("hidden", on);
  $("#oCancelBtn").classList.toggle("hidden", !on);
  $("#oRetestBtn").disabled = on;
  if (!on) $$("[data-ostage].active").forEach((s) => s.classList.remove("active"));
  renderCompactProgressAll(); renderCompactList();
}
async function ovStartTest(retest = false) {
  if (retest && !O.profiles.size) return toast("Nothing to re-test yet — run Test all first", true);
  ovResetStages();
  if (retest) $('[data-ostage="fetch"] .st-count').textContent = "skipped";
  $("#oSummary").textContent = retest ? "Probing the current list…" : "Fetching the server lists…";
  setOvpnTesting(true);
  try { await call(retest ? "RetestOvpn" : "StartOvpnTest", ...(retest ? [] : [false])); } catch { setOvpnTesting(false); }
}
$("#oTestBtn").addEventListener("click", () => ovStartTest(false));
$("#oRetestBtn").addEventListener("click", () => ovStartTest(true));
$("#oCancelBtn").addEventListener("click", () => call("CancelOvpnTest"));
$("#oImportBtn").addEventListener("click", async () => {
  try {
    const n = await call("ImportOvpnFiles");
    if (n) { await reloadOvpn(); toast(`Imported ${n} OpenVPN profile${n > 1 ? "s" : ""} — press Re-test list to probe them`); }
  } catch {}
});

// ----- table -----
let oQueued = false;
function renderOvpnTable() {
  if (oQueued) return;
  oQueued = true;
  requestAnimationFrame(() => { oQueued = false; doRenderOvpnTable(); });
}
function oRttCell(p) {
  if (O.testing && !p.tested) return `<span class="spin"></span>`;
  if (p.ok) return `<span class="lat ${latClass(p.rtt)}">${p.rtt} ms</span>`;
  if (p.tested) return `<span class="cc" title="${esc(p.err || "")}">${esc(shortOErr(p.err))}</span>`;
  return `<span class="cc">—</span>`;
}
const shortOErr = (e) => !e ? "failed" : e.includes("timeout") ? "timeout" : e.includes("refused") ? "refused" : e.startsWith("tcp:") ? "no TCP" : e.includes("no OpenVPN answer") ? "no answer" : "failed";
function doRenderOvpnTable() {
  const rows = oVisibleRows();
  const live = O.conn.state === "connected" ? O.conn.profileId : null;
  $("#oBody").innerHTML = rows.map((p) => {
    const cls = [p.id === O.selected ? "sel" : "", p.id === live ? "live" : "", O.newIds.has(p.id) ? "new" : "", p.tested && !p.ok ? "dead" : ""].join(" ");
    return `<tr data-id="${p.id}" class="${cls}">
      <td class="name" title="${esc(p.name)}">${esc(p.name)}<small class="srcname">${esc(srcName(p.source))}${p.needsAuth && !p.hasCreds ? " · needs login" : ""}</small></td>
      <td>${p.cc ? `<span class="flag">${flag(p.cc)}</span><span class="cc">${esc(p.cc)}</span>` : `<span class="cc">—</span>`}</td>
      <td><span class="proto ${p.proto === "udp" ? "tuic" : "vmess"}">${esc(p.proto)}<small>${p.port}</small></span></td>
      <td class="num">${oRttCell(p)}</td>
      <td class="num"><span class="cold">${p.upPing ? p.upPing + " ms" : "—"}</span></td>
      <td class="num"><span class="cold">${fmtMbit(p.upSpeed) || "—"}</span></td>
      <td class="num"><span class="cold">${p.upSessions || (p.source === "vpngate" ? 0 : "—")}</span></td>
      <td class="num"><span class="cold">${p.upScore ? (p.upScore / 1000).toFixed(0) + "k" : "—"}</span></td>
      <td class="isp" title="${esc(p.operator || "")}">${esc(p.operator || "")}</td>
      <td class="num"><button class="row-connect" data-act="connect">Connect</button></td>
    </tr>`;
  }).join("");
  O.newIds.clear();
  $("#oEmpty").classList.toggle("hidden", O.profiles.size > 0);
  const okN = [...O.profiles.values()].filter((p) => p.ok).length;
  $("#navOCount").textContent = O.profiles.size ? (okN ? okN : O.profiles.size) : "";
  $$("#oTbl thead th[data-ok]").forEach((th) => {
    th.classList.toggle("sorted", th.dataset.ok === O.sortKey);
    th.classList.toggle("asc", th.dataset.ok === O.sortKey && O.sortDir === 1);
    th.classList.toggle("desc", th.dataset.ok === O.sortKey && O.sortDir === -1);
  });
  renderCompactList();
}
$$("#oTbl thead th[data-ok]").forEach((th) => th.addEventListener("click", () => {
  if (O.sortKey === th.dataset.ok) O.sortDir *= -1; else { O.sortKey = th.dataset.ok; O.sortDir = 1; }
  renderOvpnTable();
}));
$("#oFilter").addEventListener("input", (e) => { O.filter = e.target.value; renderOvpnTable(); });
$$("#oChips .chip").forEach((c) => c.addEventListener("click", () => {
  O.chip = c.dataset.f;
  $$("#oChips .chip").forEach((x) => x.classList.toggle("on", x === c));
  renderOvpnTable();
}));
$("#oBody").addEventListener("click", (e) => {
  const tr = e.target.closest("tr");
  if (!tr) return;
  O.selected = tr.dataset.id;
  if (e.target.dataset.act === "connect") { ovConnect(O.selected); renderOvpnTable(); return; }
  renderOvpnTable();
  openOvpnDrawer(O.selected);
});
$("#oBody").addEventListener("dblclick", (e) => { const tr = e.target.closest("tr"); if (tr) ovConnect(tr.dataset.id); });

// ----- drawer -----
function openOvpnDrawer(id) {
  const p = O.profiles.get(id);
  if (!p) return;
  closeDrawer();
  $("#oDrawer").classList.add("open");
  $("#oDrTitle").textContent = p.name;
  $("#oDrSub").textContent = `${srcName(p.source)} · ${p.proto.toUpperCase()} ${p.host}:${p.port}`;
  $("#oDrRemove").classList.toggle("hidden", p.source !== "imported");
  const live = O.conn.state === "connected" && O.conn.profileId === id;
  const c = O.conn;
  const auth = p.needsAuth ? `
    <div class="section-label">Login</div>
    <div class="ov-auth">
      <div class="cc">${p.hasCreds ? (p.source === "vpnbook" ? "VPNBook's shared login (updated with every list refresh)." : p.source === "vpngate" ? "VPN Gate accepts any login (vpn / vpn)." : "Saved.") : "This server asks for a username and password."}</div>
      ${p.source === "imported" ? `<input id="oUser" placeholder="Username" value="${esc(p.user || "")}" /><input id="oPass" type="password" placeholder="Password" /><button class="btn small" id="oSaveCreds">Save login</button>` : ""}
    </div>` : "";
  const fr = live && c.fraud ? (c.fraud.detail || []).map((s) => `<div class="src"><div class="src-head"><span>${esc(s.name)}</span>${s.ok ? `<span class="score ${scoreLabel(s.score)}">${s.score}</span>` : `<span class="score Unknown">n/a</span>`}</div>${Object.keys(s.flags || {}).length ? `<div class="flags">${Object.entries(s.flags).filter(([, v]) => v !== "").map(([k, v]) => `<span class="fl">${esc(k)}: ${esc(v)}</span>`).join("")}</div>` : ""}${s.error ? `<div class="src-err">${esc(s.error)}</div>` : ""}</div>`).join("") : "";
  $("#oDrBody").innerHTML = `
    ${live ? `<div class="big-score ${esc(c.cleanLabel || "Unknown")}"><div class="num">${c.clean >= 0 && c.cleanLabel ? c.clean : "—"}</div><div><div style="font-weight:700">Connected${c.exitIp ? " · exit " + esc(c.exitIp) : ""}</div><div class="cc">${c.fraud ? `${c.fraud.sources} of 3 cleanliness sources answered` : "Use “Check clean” on the connection card for a cleanliness score"}</div></div></div>` : ""}
    <div class="section-label">Probe (from your PC)</div>
    <div class="kv">
      <div>Handshake</div><div>${p.ok ? p.rtt + " ms" : p.tested ? "no answer" : "not tested"}${p.err ? ` <span class="cc">(${esc(p.err)})</span>` : ""}</div>
      <div>TCP connect</div><div>${p.tcpMs ? p.tcpMs + " ms" : p.proto === "udp" ? "UDP (no TCP step)" : "—"}</div>
      <div>Tested</div><div>${p.testedAt ? ago(p.testedAt) : "never"}</div>
    </div>
    <div class="section-label">Server</div>
    <div class="kv">
      <div>Country</div><div>${p.cc ? `<span class="flag">${flag(p.cc)}</span>` : ""}${esc(p.country || p.cc || "—")}</div>
      <div>Address</div><div>${esc(p.host)}:${p.port} ${esc(p.proto.toUpperCase())}</div>
      <div>Operator</div><div>${esc(p.operator || "—")}</div>
      <div>Cipher</div><div>${esc(p.cipher || "—")}${p.tlsWrap ? ` · ${esc(p.tlsWrap)}` : ""}</div>
      ${p.source === "vpngate" ? `<div>VPN Gate ping</div><div>${p.upPing ? p.upPing + " ms" : "—"} <span class="cc">(their measurement)</span></div>
      <div>VPN Gate speed</div><div>${fmtMbit(p.upSpeed) || "—"}</div>
      <div>Sessions</div><div>${p.upSessions ?? 0}</div>
      <div>Score</div><div>${p.upScore || "—"}</div>
      <div>Uptime</div><div>${p.upUptime ? Math.round(p.upUptime / 86400000) + " days" : "—"}</div>` : ""}
      ${p.message ? `<div>Message</div><div>${esc(p.message)}</div>` : ""}
    </div>
    ${auth}
    ${fr ? `<div class="section-label">Cleanliness sources</div>${fr}` : ""}`;
  $("#oDrConnect").textContent = live ? "Disconnect" : "Connect";
}
function closeOvpnDrawer() { $("#oDrawer").classList.remove("open"); }
function refreshOvpnDrawer(id) { if (O.selected === id && $("#oDrawer").classList.contains("open")) openOvpnDrawer(id); }
$("#oDrClose").addEventListener("click", closeOvpnDrawer);
$("#oDrConnect").addEventListener("click", () => {
  if (!O.selected) return;
  if (O.conn.state === "connected" && O.conn.profileId === O.selected) return call("DisconnectOvpn");
  ovConnect(O.selected);
});
$("#oDrProbe").addEventListener("click", async () => { if (O.selected) { try { await call("ProbeOvpn", O.selected); toast("Probing…"); } catch {} } });
$("#oDrRemove").addEventListener("click", async () => {
  if (!O.selected) return;
  const st = await call("RemoveOvpnProfile", O.selected);
  closeOvpnDrawer(); applyOvpnState(st);
});
$("#oDrBody").addEventListener("click", async (e) => {
  if (e.target.id !== "oSaveCreds") return;
  try {
    await call("SetOvpnCredentials", O.selected, $("#oUser").value, $("#oPass").value);
    const p = O.profiles.get(O.selected); if (p) { p.hasCreds = true; p.user = $("#oUser").value.trim(); }
    toast("Login saved"); renderOvpnTable(); refreshOvpnDrawer(O.selected);
  } catch {}
});
document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeOvpnDrawer(); });

// ----- sources (test card + settings) -----
function renderOvpnSources() {
  const l = O.sources.filter((s) => s.enabled && s.stats && s.stats.servers > 0);
  $("#oSources").innerHTML = l.length ? `<span>Sources:</span>` + l.map((s) => `<span class="bs" title="${esc(s.desc || "")}"><b>${esc(s.name)}</b> <i>${s.stats.rate.toFixed(0)}%</i> · ${s.stats.ok}/${s.stats.servers}${s.stats.bestRtt ? ` · best ${s.stats.bestRtt} ms` : ""}</span>`).join("") : "";
  const errs = O.sources.filter((s) => s.enabled && s.lastError && s.id !== "imported");
  const w = $("#oWarn");
  const msgs = [];
  if (!O.available) msgs.push(O.message);
  errs.forEach((s) => msgs.push(`${s.name}: ${s.lastCount ? "using the last list — " : ""}${s.lastError}`));
  w.classList.toggle("hidden", !msgs.length);
  w.textContent = msgs.join(" · ");
  $("#ovSrcList").innerHTML = O.sources.map((s) => `
    <div class="ov-src ${s.enabled ? "" : "off"}" data-id="${esc(s.id)}">
      <label class="switch"><input type="checkbox" ${s.enabled ? "checked" : ""} data-ovsrc="${esc(s.id)}" /><span></span></label>
      <div class="ov-src-main"><div class="sub-name">${esc(s.name)}</div><div class="hint">${esc(s.desc || "")}</div>
        ${s.note ? `<div class="hint">${esc(s.note)}</div>` : ""}
        ${s.lastError ? `<div class="err" title="${esc(s.lastError)}">${esc(s.lastError)}</div>` : ""}</div>
      <div class="sub-stat">${s.lastFetched ? `<b>${s.lastCount}</b> servers${s.lastVia ? `<span class="via">${esc(s.lastVia)}</span>` : ""}<br>${ago(s.lastFetched)}` : s.id === "imported" ? "" : "not fetched yet"}
        ${s.stats ? `<br><span title="answered the OpenVPN handshake in the last test">${s.stats.ok}/${s.stats.servers} working · ${s.stats.rate.toFixed(1)}%</span>` : ""}</div>
    </div>`).join("");
  $("#ovInfo").textContent = O.available ? `${O.version || "OpenVPN"} bundled` : O.message || "";
}
$("#ovSrcList").addEventListener("change", async (e) => {
  const id = e.target.dataset.ovsrc;
  if (!id) return;
  e.stopPropagation();
  applyOvpnState(await call("SetOvpnSourceEnabled", id, e.target.checked));
});
$("#ovSrcList").addEventListener("input", (e) => { if (e.target.dataset.ovsrc) e.stopPropagation(); });
$("#ovRefreshBtn").addEventListener("click", async () => {
  const b = $("#ovRefreshBtn");
  b.disabled = true; b.textContent = "Refreshing…";
  try { applyOvpnState(await call("RefreshOvpnSources")); toast("OpenVPN lists refreshed"); } catch {}
  b.disabled = false; b.textContent = "Refresh lists now";
});

function applyOvpnState(st) {
  if (!st) return;
  O.available = st.available; O.message = st.message || ""; O.version = st.version || ""; O.admin = st.admin;
  O.sources = st.sources || [];
  O.profiles = new Map((st.profiles || []).map((p) => [p.id, p]));
  if (st.conn) O.conn = st.conn;
  renderOvpnSources(); renderOvpnTable(); renderOvpnConn();
}
async function reloadOvpn() { try { applyOvpnState(await API.GetOvpnState()); } catch {} }

function wireOvpn() {
  RT.EventsOn("ovpn:conn", (c) => {
    const prev = O.conn.state;
    O.conn = c;
    renderOvpnConn(); renderOvpnTable();
    if (O.selected && c.profileId === O.selected) refreshOvpnDrawer(O.selected);
    if (c.state === "connected" && prev !== "connected") toast(`OpenVPN connected: ${c.name}`);
    if (c.state === "error" && prev !== "error") toast("OpenVPN: " + (c.error || "failed"), true);
    if (c.state === "disconnected") renderConn();
  });
  RT.EventsOn("ovpn:results", (batch) => {
    for (const p of batch) { if (!O.profiles.has(p.id)) O.newIds.add(p.id); O.profiles.set(p.id, p); }
    renderOvpnTable();
    if (O.selected && batch.some((p) => p.id === O.selected)) refreshOvpnDrawer(O.selected);
  });
  RT.EventsOn("ovpn:progress", onOvpnProgress);
  RT.EventsOn("ovpn:start", (n) => { $("#oSummary").textContent = `Probing ${n} servers…`; reloadOvpn(); });
  RT.EventsOn("ovpn:sources", (s) => { O.sources = s; renderOvpnSources(); });
  RT.EventsOn("ovpn:done", (d) => {
    setOvpnTesting(false);
    if (!d.cancelled) $$("[data-ostage]").forEach((el) => { if ($(".st-count", el).textContent !== "skipped") { el.classList.add("done"); $("i", el).style.width = "100%"; } });
    if (d.profiles) O.profiles = new Map(d.profiles.map((p) => [p.id, p]));
    renderOvpnTable();
    O.runBytes = d.bytes || O.runBytes; O.runFinal = true; renderOvpnData();
    $("#oSummary").textContent = d.cancelled ? `Cancelled · ${d.ok} answered so far` : `${d.total} servers → ${d.ok} answered the handshake · ${Math.round(d.seconds)}s`;
    toast(d.cancelled ? "OpenVPN test cancelled" : `OpenVPN: ${d.ok} of ${d.total} servers answered`);
  });
}

// ---------- events ----------
function wire() {
  RT.EventsOn("progress", onProgress);
  RT.EventsOn("results", (batch) => {
    for (const r of batch) { if (!S.results.has(r.id)) S.newIds.add(r.id); S.results.set(r.id, r); }
    renderTable();
    if (S.selected && batch.some((r) => r.id === S.selected) && $("#drawer").classList.contains("open")) openDrawer(S.selected);
  });
  RT.EventsOn("test:start", (n) => { $("#testSummary").textContent = `Testing ${n} servers…`; });
  RT.EventsOn("test:done", (d) => {
    setTesting(false);
    if (d.results) { S.results = new Map(d.results.map((r) => [r.id, r])); }
    renderTable();
    const c = d.counts || {};
    const clean = [...S.results.values()].filter((r) => r.cleanLabel === "Clean").length;
    $("#testSummary").textContent = d.cancelled
      ? `Cancelled · ${S.results.size} working so far`
      : `${c.input} servers → ${c.stage1Alive} reachable → ${c.stage2Working} working · ${clean} clean · ${Math.round(d.seconds)}s`;
    if (c.bytes) renderDataUsed(c.bytes, true);
    toast(d.cancelled ? "Test cancelled" : `Done: ${S.results.size} working servers`);
  });
  RT.EventsOn("conn", (c) => { S.conn = c; renderConn(); });
  RT.EventsOn("warp", (w) => { S.warp = w; renderWarp(); });
  RT.EventsOn("cleanscan", (p) => { S.scan = p; renderClean(); });
  RT.EventsOn("cleanips", (st) => { S.cleanIps = st; renderClean(); });
  RT.EventsOn("subs", (subs) => { S.subs = subs; renderSubs(); });
  RT.EventsOn("log", addLog);
  RT.EventsOn("speed", onSpeed);
  RT.EventsOn("speed:error", (m) => toast("Speed test failed: " + m, true));
  wireOvpn();
  RT.EventsOn("update", (u) => {
    const fresh = u.available && !(S.upd && S.upd.available && S.upd.version === u.version);
    S.upd = u; renderUpdate();
    if (fresh && !u.downloading) toast(`VeePeeEn ${u.version} is available — click Update to install`);
  });
}

async function init() {
  for (let i = 0; i < 100 && !bindBackend(); i++) await new Promise((r) => setTimeout(r, 50));
  if (!API || !RT) { document.body.innerHTML = "<p style='padding:30px;color:#fff'>Backend not available.</p>"; return; }
  wire();
  const st = await API.GetState();
  S.settings = st.settings; S.subs = st.subs || []; S.conn = st.conn || { state: "disconnected" }; S.admin = st.admin;
  (st.results || []).forEach((r) => S.results.set(r.id, r));
  (st.logs || []).forEach(addLog);
  $("#brandSub").textContent = (st.singbox || "").replace("sing-box version ", "sing-box ");
  $("#dataDir").textContent = st.dataDir;
  $("#testUrls").innerHTML = (st.testUrls || []).map((u) => `<option value="${esc(u)}"></option>`).join("");
  $("#about").innerHTML = `VeePeeEn ${esc(st.version)} · ${esc(st.singbox)} · running as ${st.admin ? "administrator" : "<b style='color:#fbbf24'>standard user (TUN unavailable)</b>"}`;
  if (st.results?.length) $("#testSummary").textContent = `${st.results.length} working servers from the last test`;
  setTesting(!!st.testing);
  try { applyOvpnState(await API.GetOvpnState()); } catch (e) { console.error(e); }
  setSection(S.settings.section || "xray", false);
  S.warp = st.warp || {}; S.cleanIps = st.cleanIps || { ips: [] }; S.scan = st.cleanScan || {};
  fillSettings(); renderMode(); renderSubs(); renderConn(); renderTable(); renderWarp(); renderClean();
  applyLayout(S.settings.layout || "compact");
  S.upd = st.update || {}; renderUpdate();
  if (!st.admin && S.settings.mode === "tun") toast("Not running as administrator — TUN mode is unavailable, use Proxy mode or restart as admin", true);
}
init();

// Re-check for updates when the window comes back to the front (at most every 2 min, a few KB).
(() => {
  let last = Date.now();
  const recheck = async () => {
    if (document.hidden || !API || !S.upd || !S.upd.enabled || S.upd.checking || S.upd.downloading) return;
    if (S.settings && S.settings.autoUpdateCheck === false) return;
    if (Date.now() - last < 2 * 60 * 1000) return;
    last = Date.now();
    try { const u = await API.CheckForUpdates(); if (u) { S.upd = u; renderUpdate(); } } catch (_) {}
  };
  window.addEventListener("focus", recheck);
  document.addEventListener("visibilitychange", recheck);
})();
