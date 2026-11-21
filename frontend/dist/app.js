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
  renderCompactConn();
}
function renderCompactConn() {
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
  else srv.textContent = S.results.size ? "Tap to connect the best server, or pick one below" : "Run a test to find working servers";
  const r = c.serverId ? S.results.get(c.serverId) : null;
  const lat = st === "connected" && c.latency ? c.latency : r?.delay;
  $("#cLat").textContent = lat ? `${lat} ms` : "— ms";
  $("#cLat").title = st === "connected" && c.coldLatency ? `live: warm ${c.latency} ms · cold ${c.coldLatency} ms` : "tested latency (warm)";
  $("#cClean").innerHTML = r && r.clean >= 0 ? `<span class="score ${r.cleanLabel}">${r.clean} · ${r.cleanLabel}</span>` : "";
  $("#cRate").textContent = st === "connected" ? `↓ ${fmtBytes(c.down)}/s` : "";
  $$("#cList .cv-item").forEach((el) => el.classList.toggle("live", st === "connected" && el.dataset.id === c.serverId));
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
$("#cList").addEventListener("click", (e) => {
  const it = e.target.closest(".cv-item");
  if (it) { S.selected = it.dataset.id; call("Connect", it.dataset.id); }
});
$("#cPower").addEventListener("click", () => {
  const st = S.conn.state;
  if (st !== "connected" && st !== "connecting" && !(S.selected && S.results.has(S.selected))) {
    const top = bestList(1)[0];
    if (top) { S.selected = top.id; return call("Connect", top.id); }
  }
  $("#powerBtn").click();
});
$("#cTest").addEventListener("click", () => (S.testing ? call("CancelTest") : $("#testBtn").click()));
function applyLayout(layout) {
  document.body.classList.toggle("compact", layout !== "full");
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
setInterval(() => { if (S.conn.state === "connected") renderConn(); }, 1000);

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
  const pct = p.total ? Math.min(100, (p.done / p.total) * 100) : 100;
  $("#cBar").style.width = pct.toFixed(1) + "%";
  $("#cProgText").textContent = `${stageLabel[p.stage]} · ${p.done}/${p.total}${p.stage === "real" ? ` · ${p.alive} working` : ""}${p.bytes ? ` · ~${fmtBytes(p.bytes)}` : ""}`;
}
function setTesting(on) {
  S.testing = on;
  $("#cProgress").classList.toggle("hidden", !on);
  $("#cTest").textContent = on ? "Cancel test" : "Test all";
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
    renderMode(); renderConn();
  }, 400);
});
$("#resetBtn").addEventListener("click", async () => { S.settings = await call("ResetSettings"); fillSettings(); renderMode(); toast("Settings reset"); });
$("#openDirBtn").addEventListener("click", () => call("OpenDataDir"));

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
  RT.EventsOn("subs", (subs) => { S.subs = subs; renderSubs(); });
  RT.EventsOn("log", addLog);
  RT.EventsOn("speed", onSpeed);
  RT.EventsOn("speed:error", (m) => toast("Speed test failed: " + m, true));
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
  fillSettings(); renderMode(); renderSubs(); renderConn(); renderTable();
  applyLayout(S.settings.layout || "compact");
  S.upd = st.update || {}; renderUpdate();
  if (!st.admin && S.settings.mode === "tun") toast("Not running as administrator — TUN mode is unavailable, use Proxy mode or restart as admin", true);
}
init();
