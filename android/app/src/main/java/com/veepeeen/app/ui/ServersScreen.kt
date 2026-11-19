@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)

package com.veepeeen.app.ui

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.veepeeen.app.Conn
import com.veepeeen.app.Core
import com.veepeeen.app.Progress
import com.veepeeen.app.Server
import com.veepeeen.app.SpeedProg
import com.veepeeen.app.flagEmoji
import com.veepeeen.app.fmtBytes
import com.veepeeen.app.fmtRate
import com.veepeeen.app.launchMain
import org.json.JSONObject

private val cardShape = RoundedCornerShape(14.dp)

@Composable
fun Panel(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    Box(
        modifier
            .fillMaxWidth()
            .clip(cardShape)
            .background(Pal.panel)
            .border(1.dp, Pal.line, cardShape)
            .padding(14.dp)
    ) { content() }
}

fun latencyColor(ms: Int): Color = when {
    ms <= 0 -> Pal.dim
    ms < 300 -> Pal.green
    ms < 800 -> Pal.amber
    else -> Pal.red
}

fun cleanColor(label: String): Color = when (label) {
    "Clean" -> Pal.green
    "Medium" -> Pal.amber
    "Dirty" -> Pal.red
    else -> Pal.dim
}

@Composable
fun ServersScreen(onConnect: (String) -> Unit, onDisconnect: () -> Unit) {
    val results by Core.results.collectAsState()
    val conn by Core.conn.collectAsState()
    val progress by Core.progress.collectAsState()
    val testing by Core.testing.collectAsState()
    val speed by Core.speed.collectAsState()
    val lastRun by Core.lastRun.collectAsState()
    var cleanOnly by rememberSaveable { mutableStateOf(false) }
    var speedAsk by remember { mutableStateOf<List<Server>?>(null) }
    var customN by remember { mutableStateOf(false) }
    var detail by remember { mutableStateOf<String?>(null) }

    val shown = if (cleanOnly) results.filter { it.cleanLabel == "Clean" } else results
    val working = results.filter { it.delay > 0 }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 12.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        item { ConnectionPanel(conn, working.isNotEmpty(), onConnect, onDisconnect) }
        item { TestPanel(testing, progress, lastRun, results.size, working.size) }
        item {
            SpeedPanel(
                speed = speed,
                working = working.size,
                onTop = { n -> speedAsk = working.take(n) },
                onCustom = { customN = true },
            )
        }
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    "${shown.size} servers" + if (working.isNotEmpty()) " · ${working.size} working" else "",
                    color = Pal.muted, fontSize = 13.sp, modifier = Modifier.weight(1f),
                )
                FilterChip(selected = cleanOnly, onClick = { cleanOnly = !cleanOnly }, label = { Text("Clean only") })
            }
        }
        if (shown.isEmpty()) {
            item {
                Text(
                    if (testing) "Results appear here as servers pass the test…"
                    else "No servers yet. Tap “Test all” to fetch your subscriptions and find working servers.",
                    color = Pal.dim, fontSize = 13.sp, modifier = Modifier.padding(12.dp),
                )
            }
        }
        items(shown, key = { it.id }) { s ->
            ServerRow(
                s = s,
                active = conn.serverId == s.id && (conn.connected || conn.busy),
                onClick = { if (s.delay > 0) onConnect(s.id) else Core.toast("This server has not passed the test") },
                onSpeed = { speedAsk = listOf(s) },
                onDetail = { detail = s.id },
            )
        }
        item { Spacer(Modifier.height(24.dp)) }
    }

    speedAsk?.let { list ->
        val est = Core.speedEstimate(list.size)
        AlertDialog(
            onDismissRequest = { speedAsk = null },
            title = { Text(if (list.size == 1) "Test speed?" else "Speed test ${list.size} servers?") },
            text = {
                Text(
                    "Downloads ${fmtBytes(Core.settings.value.speedBytes)} through " +
                        (if (list.size == 1) "this server" else "each server, two at a time") +
                        ".\n\nEstimated data: ~${fmtBytes(est)}",
                )
            },
            confirmButton = {
                Button(onClick = {
                    Core.speedTest(list.map { it.id })
                    speedAsk = null
                }) { Text("Run (~${fmtBytes(est)})") }
            },
            dismissButton = { TextButton(onClick = { speedAsk = null }) { Text("Cancel") } },
        )
    }

    if (customN) {
        var txt by remember { mutableStateOf("50") }
        AlertDialog(
            onDismissRequest = { customN = false },
            title = { Text("Speed test the top N") },
            text = {
                Column {
                    OutlinedTextField(
                        value = txt, onValueChange = { v -> txt = v.filter { it.isDigit() }.take(4) },
                        label = { Text("N") }, singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    )
                    val n = (txt.toIntOrNull() ?: 0).coerceAtMost(working.size)
                    Spacer(Modifier.height(8.dp))
                    Text("${n} servers · ~${fmtBytes(Core.speedEstimate(n))}", color = Pal.muted)
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    val n = (txt.toIntOrNull() ?: 0).coerceAtMost(working.size)
                    customN = false
                    if (n > 0) speedAsk = working.take(n)
                }) { Text("Next") }
            },
            dismissButton = { TextButton(onClick = { customN = false }) { Text("Cancel") } },
        )
    }

    detail?.let { id -> ServerDetail(id) { detail = null } }
}

@Composable
private fun ConnectionPanel(c: Conn, haveServers: Boolean, onConnect: (String) -> Unit, onDisconnect: () -> Unit) {
    Panel {
        Column {
            val (label, color) = when (c.state) {
                "connected" -> "Connected" to Pal.green
                "connecting" -> "Connecting…" to Pal.amber
                "error" -> "Error" to Pal.red
                else -> "Not connected" to Pal.muted
            }
            Text(label, color = color, fontWeight = FontWeight.SemiBold, fontSize = 13.sp)
            Spacer(Modifier.height(4.dp))
            if (c.serverName.isNotEmpty() && c.state != "disconnected") {
                val flag = flagEmoji(c.cc)
                Text(
                    (if (flag.isNotEmpty()) "$flag  " else "") + c.serverName,
                    fontSize = 17.sp, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
                Text(c.proto, color = Pal.dim, fontSize = 12.sp)
            } else {
                Text(
                    if (haveServers) "Tap Connect for the best server, or tap any server below."
                    else "Run a test first to find working servers.",
                    color = Pal.muted, fontSize = 13.sp,
                )
            }
            if (c.state == "error" && c.error.isNotEmpty()) {
                Spacer(Modifier.height(4.dp))
                Text(c.error, color = Pal.red, fontSize = 12.sp, maxLines = 3, overflow = TextOverflow.Ellipsis)
            }
            if (c.connected) {
                Spacer(Modifier.height(8.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                    Stat("Latency", if (c.latency > 0) "${c.latency} ms" else "…", latencyColor(c.latency))
                    Stat("Cold", if (c.coldLatency > 0) "${c.coldLatency} ms" else "…", Pal.muted)
                    Stat("↓", fmtRate(c.down), Pal.accent2)
                    Stat("↑", fmtRate(c.up), Pal.accent)
                }
                Spacer(Modifier.height(4.dp))
                Text(
                    "Used ${fmtBytes(c.totalDown + c.totalUp)} · proxy 127.0.0.1:${c.port} (SOCKS5/HTTP) · " +
                        if (c.tunnelDns) "tunnel DNS" else "system DNS",
                    color = Pal.dim, fontSize = 11.sp,
                )
            }
            Spacer(Modifier.height(12.dp))
            if (c.connected || c.busy) {
                Button(
                    onClick = onDisconnect, modifier = Modifier.fillMaxWidth(),
                    colors = ButtonDefaults.buttonColors(containerColor = Color(0xFF3A1F27), contentColor = Pal.text),
                ) { Text("Disconnect") }
            } else {
                Button(onClick = { onConnect("") }, enabled = haveServers, modifier = Modifier.fillMaxWidth()) {
                    Text("Connect (best server)")
                }
            }
        }
    }
}

@Composable
private fun Stat(label: String, value: String, color: Color) {
    Column {
        Text(label, color = Pal.dim, fontSize = 11.sp)
        Text(value, color = color, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
    }
}

private fun stageLabel(p: Progress): String = when (p.stage) {
    "fetch" -> "Fetching subscriptions"
    "parse" -> "Parsing links"
    "tcp" -> "TCP pre-filter"
    "real" -> "Real delay test"
    "exit" -> "Exit IP check"
    "fraud" -> "Clean (fraud) score"
    "speed" -> "Speed test"
    else -> p.stage
}

/** Overall fraction across stages so the bar moves smoothly from start to end. */
private fun overall(p: Progress): Float {
    val f = if (p.total > 0) (p.done.toFloat() / p.total).coerceIn(0f, 1f) else 0f
    return when (p.stage) {
        "fetch" -> 0.05f * f
        "parse" -> 0.06f
        "tcp" -> 0.06f + 0.19f * f
        "real" -> 0.25f + 0.60f * f
        "exit" -> 0.85f + 0.08f * f
        "fraud" -> 0.93f + 0.07f * f
        else -> 0f
    }
}

@Composable
private fun TestPanel(testing: Boolean, p: Progress, lastRun: String, total: Int, working: Int) {
    val target = if (testing) overall(p) else if (p.stage.isNotEmpty()) 1f else 0f
    val anim by animateFloatAsState(target, animationSpec = tween(400), label = "progress")
    Panel {
        Column {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("Mass test", fontWeight = FontWeight.SemiBold)
                    Text(
                        if (testing) "${stageLabel(p)} · ${p.done}/${p.total}" +
                            (if (p.alive > 0) " · ${p.alive} ok" else "")
                        else if (lastRun.isNotEmpty()) lastRun
                        else "TCP pre-filter → real delay → deep check (exit IP + clean score)",
                        color = Pal.muted, fontSize = 12.sp, maxLines = 3, overflow = TextOverflow.Ellipsis,
                    )
                }
                Spacer(Modifier.width(8.dp))
                if (testing) {
                    OutlinedButton(onClick = { Core.fire("cancelTest") }) { Text("Cancel") }
                } else {
                    Button(onClick = { Core.fire("startTest") }) { Text("Test all") }
                }
            }
            if (testing) {
                Spacer(Modifier.height(10.dp))
                LinearProgressIndicator(
                    progress = { anim },
                    modifier = Modifier.fillMaxWidth().height(6.dp).clip(RoundedCornerShape(3.dp)),
                    color = Pal.accent, trackColor = Pal.line,
                )
                Spacer(Modifier.height(6.dp))
                Text(
                    "${p.elapsed.toInt()}s · ~${fmtBytes(p.bytes)} used" + if (p.message.isNotEmpty()) " · ${p.message}" else "",
                    color = Pal.dim, fontSize = 11.sp, maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
            } else if (total > 0) {
                Spacer(Modifier.height(6.dp))
                TextButton(onClick = { Core.fire("retest") }) { Text("Re-test current list ($total)") }
            }
        }
    }
}

@Composable
private fun SpeedPanel(speed: SpeedProg, working: Int, onTop: (Int) -> Unit, onCustom: () -> Unit) {
    Panel {
        Column {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("Speed test (on demand)", fontWeight = FontWeight.SemiBold)
                    Text(
                        if (speed.running) "Testing ${speed.done}/${speed.total} · ${speed.ok} ok · ~${fmtBytes(speed.bytes)}"
                        else "Never automatic. 512 KB per server, you confirm first.",
                        color = Pal.muted, fontSize = 12.sp,
                    )
                }
                if (speed.running) {
                    OutlinedButton(onClick = { Core.fire("cancelSpeed") }) { Text("Stop") }
                }
            }
            if (!speed.running) {
                Spacer(Modifier.height(8.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    for (n in listOf(10, 20, 30)) {
                        OutlinedButton(
                            onClick = { onTop(n) }, enabled = working > 0,
                            contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 10.dp),
                        ) { Text("Top $n", fontSize = 13.sp) }
                    }
                    OutlinedButton(
                        onClick = onCustom, enabled = working > 0,
                        contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 10.dp),
                    ) { Text("N…", fontSize = 13.sp) }
                }
            } else {
                Spacer(Modifier.height(8.dp))
                val f = if (speed.total > 0) speed.done.toFloat() / speed.total else 0f
                LinearProgressIndicator(
                    progress = { f },
                    modifier = Modifier.fillMaxWidth().height(4.dp),
                    color = Pal.accent2, trackColor = Pal.line,
                )
            }
        }
    }
}

@Composable
private fun ServerRow(s: Server, active: Boolean, onClick: () -> Unit, onSpeed: () -> Unit, onDetail: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    val clip = LocalClipboardManager.current
    val shape = RoundedCornerShape(12.dp)
    Row(
        Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(if (active) Color(0xFF1C1940) else Pal.panel)
            .border(1.dp, if (active) Pal.accent else Pal.line, shape)
            .combinedClickable(onClick = onClick, onLongClick = { menu = true })
            .padding(start = 12.dp, top = 8.dp, bottom = 8.dp, end = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val flag = flagEmoji(s.cc)
        Text(if (flag.isNotEmpty()) flag else "·", fontSize = 20.sp, modifier = Modifier.widthIn(min = 30.dp))
        Spacer(Modifier.width(6.dp))
        Column(Modifier.weight(1f)) {
            Text(s.name, fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis, fontWeight = FontWeight.Medium)
            val sub = buildString {
                append(s.proto)
                if (s.cc.isNotEmpty()) append(" · ").append(s.cc)
                if (s.isp.isNotEmpty()) append(" · ").append(s.isp)
                if (s.speedTested) {
                    append(" · ")
                    if (s.speedErr.isEmpty()) append(String.format("%.0f KB/s", s.speedKBps)) else append("speed failed")
                }
            }
            Text(sub, fontSize = 11.sp, color = Pal.dim, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Column(horizontalAlignment = Alignment.End) {
            Text(
                if (s.delay > 0) "${s.delay} ms" else "—",
                color = latencyColor(s.delay), fontSize = 14.sp, fontWeight = FontWeight.SemiBold,
                fontFamily = FontFamily.Monospace,
            )
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (s.coldMs > 0) Text("cold ${s.coldMs}", color = Pal.dim, fontSize = 10.sp)
                if (s.cleanLabel.isNotEmpty() && s.cleanLabel != "Unknown") {
                    Spacer(Modifier.width(6.dp))
                    Box(Modifier.size(7.dp).clip(RoundedCornerShape(4.dp)).background(cleanColor(s.cleanLabel)))
                    Spacer(Modifier.width(3.dp))
                    Text(if (s.clean >= 0) "${s.clean}" else s.cleanLabel, color = cleanColor(s.cleanLabel), fontSize = 10.sp)
                }
            }
        }
        Box {
            IconButton(onClick = { menu = true }) { Icon(Icons.Filled.MoreVert, contentDescription = "More", tint = Pal.muted) }
            DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                DropdownMenuItem(text = { Text("Connect") }, onClick = { menu = false; onClick() })
                DropdownMenuItem(text = { Text("Test speed (~0.5 MB)") }, onClick = { menu = false; onSpeed() })
                DropdownMenuItem(text = { Text("Details") }, onClick = { menu = false; onDetail() })
                DropdownMenuItem(text = { Text("Copy link") }, onClick = {
                    menu = false
                    Core.fire("link", JSONObject().put("id", s.id)) { r ->
                        if (r != null) {
                            val link = org.json.JSONArray("[$r]").getString(0)
                            Core.scope.launchMain { clip.setText(AnnotatedString(link)); Core.toast("Link copied") }
                        }
                    }
                })
            }
        }
    }
}

@Composable
private fun ServerDetail(id: String, onClose: () -> Unit) {
    var text by remember(id) { mutableStateOf("Loading…") }
    androidx.compose.runtime.LaunchedEffect(id) {
        val r = Core.call("detail", JSONObject().put("id", id))
        text = if (r == null) "Not found" else try {
            val o = JSONObject(r)
            val f = o.optJSONObject("fraud")
            buildString {
                appendLine(o.optString("name"))
                appendLine("${o.optString("proto")} · ${o.optString("server")}:${o.optInt("port")}")
                appendLine("Latency ${o.optInt("delay")} ms warm · ${o.optInt("coldMs")} ms cold · TCP ${o.optInt("tcpMs")} ms")
                val ip = o.optString("exitIp")
                if (ip.isNotEmpty()) appendLine("Exit $ip · ${o.optString("country")} · ${o.optString("isp")}")
                if (o.optString("as").isNotEmpty()) appendLine(o.optString("as"))
                if (f != null) appendLine("Clean score ${f.optInt("score")} (${f.optString("label")}, ${f.optInt("sources")} sources)")
                if (o.optBoolean("speedTested")) {
                    appendLine(
                        if (o.optString("speedErr").isEmpty()) String.format("Speed %.0f KB/s", o.optDouble("speedKBps", 0.0))
                        else "Speed test failed: " + o.optString("speedErr")
                    )
                }
                val src = o.optJSONArray("sources")
                if (src != null && src.length() > 0) {
                    append("From: ")
                    append((0 until src.length()).joinToString(", ") { src.getString(it) })
                }
            }
        } catch (e: Exception) {
            r
        }
    }
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text("Server") },
        text = { Text(text, fontSize = 13.sp) },
        confirmButton = { TextButton(onClick = onClose) { Text("Close") } },
    )
}
