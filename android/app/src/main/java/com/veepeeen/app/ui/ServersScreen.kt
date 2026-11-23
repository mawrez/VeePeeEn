@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)

package com.veepeeen.app.ui

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.style.TextAlign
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

private val cardShape = RoundedCornerShape(20.dp)

@Composable
fun Panel(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    Box(
        modifier
            .fillMaxWidth()
            .clip(cardShape)
            .background(Pal.cardBrush)
            .border(1.dp, Pal.line, cardShape)
            .padding(16.dp)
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

/** Rounded tinted pill: "212 ms", "86 · Clean", "↓ 1.2 MB/s". */
@Composable
fun Pill(text: String, color: Color, mono: Boolean = false) {
    Text(
        text,
        color = color,
        fontSize = 12.sp,
        fontWeight = FontWeight.SemiBold,
        fontFamily = if (mono) FontFamily.Monospace else FontFamily.Default,
        maxLines = 1,
        modifier = Modifier
            .clip(RoundedCornerShape(50))
            .background(color.copy(alpha = 0.14f))
            .padding(horizontal = 10.dp, vertical = 4.dp),
    )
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
        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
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
            Row(Modifier.padding(start = 4.dp, top = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("BEST SERVERS", style = captionStyle)
                    Text(
                        "${shown.size} shown" + if (working.isNotEmpty()) " · ${working.size} working" else "",
                        color = Pal.muted, fontSize = 12.sp,
                    )
                }
                FilterChip(
                    selected = cleanOnly, onClick = { cleanOnly = !cleanOnly }, label = { Text("Clean only") },
                    shape = RoundedCornerShape(50),
                    colors = FilterChipDefaults.filterChipColors(
                        selectedContainerColor = Pal.green.copy(alpha = 0.18f), selectedLabelColor = Pal.green,
                        labelColor = Pal.muted,
                    ),
                )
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
    val (label, color) = when (c.state) {
        "connected" -> "Connected" to Pal.green
        "connecting" -> "Connecting…" to Pal.amber
        "error" -> "Connection failed" to Pal.red
        else -> "Not connected" to Pal.muted
    }
    val ring by animateColorAsState(
        when (c.state) {
            "connected" -> Pal.green
            "connecting" -> Pal.amber
            "error" -> Pal.red
            else -> Pal.accent
        }, animationSpec = tween(500), label = "ring",
    )
    val pulse = rememberInfiniteTransition(label = "pulse")
    val glow by pulse.animateFloat(
        initialValue = 0.25f, targetValue = if (c.busy) 0.7f else 0.45f,
        animationSpec = infiniteRepeatable(tween(if (c.busy) 700 else 1800, easing = FastOutSlowInEasing), RepeatMode.Reverse),
        label = "glow",
    )
    Panel {
        Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
            Spacer(Modifier.height(6.dp))
            Box(
                Modifier
                    .size(168.dp)
                    .drawBehind {
                        drawCircle(
                            Brush.radialGradient(
                                listOf(ring.copy(alpha = glow), Color.Transparent),
                                radius = size.minDimension / 2f,
                            ),
                        )
                    },
                contentAlignment = Alignment.Center,
            ) {
                Box(
                    Modifier
                        .size(132.dp)
                        .clip(CircleShape)
                        .background(Brush.verticalGradient(listOf(Color(0xFF1B2134), Color(0xFF0E121D))))
                        .border(5.dp, ring, CircleShape)
                        .clickable {
                            if (c.connected || c.busy) onDisconnect()
                            else if (haveServers) onConnect("")
                            else Core.toast("Run a test first to find working servers")
                        },
                    contentAlignment = Alignment.Center,
                ) { PowerGlyph(ring, Modifier.size(52.dp)) }
            }
            Spacer(Modifier.height(10.dp))
            Text(label, color = color, fontWeight = FontWeight.Bold, fontSize = 20.sp)
            Spacer(Modifier.height(4.dp))
            if (c.serverName.isNotEmpty() && c.state != "disconnected") {
                val flag = flagEmoji(c.cc)
                Text(
                    (if (flag.isNotEmpty()) "$flag  " else "") + c.serverName,
                    fontSize = 14.sp, color = Pal.text, maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
                if (c.proto.isNotEmpty()) Text(c.proto, color = Pal.dim, fontSize = 12.sp)
            } else {
                Text(
                    if (haveServers) "Tap to connect to the best server, or pick one below."
                    else "Run a test first to find working servers.",
                    color = Pal.muted, fontSize = 13.sp, textAlign = TextAlign.Center,
                )
            }
            if (c.state == "error" && c.error.isNotEmpty()) {
                Spacer(Modifier.height(6.dp))
                Text(c.error, color = Pal.red, fontSize = 12.sp, maxLines = 3, overflow = TextOverflow.Ellipsis, textAlign = TextAlign.Center)
            }
            if (c.connected) {
                Spacer(Modifier.height(12.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    Pill(if (c.latency > 0) "${c.latency} ms" else "… ms", latencyColor(c.latency), mono = true)
                    Pill("↓ ${fmtRate(c.down)}", Pal.accent2)
                    Pill("↑ ${fmtRate(c.up)}", Pal.accent)
                }
                Spacer(Modifier.height(8.dp))
                Text(
                    "Used ${fmtBytes(c.totalDown + c.totalUp)} · proxy 127.0.0.1:${c.port} · " +
                        if (c.tunnelDns) "tunnel DNS" else "system DNS",
                    color = Pal.dim, fontSize = 11.sp,
                )
            }
            if (c.connected || c.busy) FeatureChips(c)
            Spacer(Modifier.height(4.dp))
        }
    }
}

/** The classic power symbol, drawn so it needs no extra icon library. */
@Composable
private fun PowerGlyph(color: Color, modifier: Modifier) {
    Canvas(modifier) {
        val stroke = size.minDimension * 0.1f
        val inset = stroke / 2f + size.minDimension * 0.06f
        drawArc(
            color = color, startAngle = -55f, sweepAngle = 290f, useCenter = false,
            topLeft = Offset(inset, inset + size.minDimension * 0.04f),
            size = Size(size.width - inset * 2, size.height - inset * 2),
            style = Stroke(width = stroke, cap = StrokeCap.Round),
        )
        drawLine(
            color = color, start = Offset(size.width / 2f, stroke / 2f), end = Offset(size.width / 2f, size.height * 0.46f),
            strokeWidth = stroke, cap = StrokeCap.Round,
        )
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

private val steps = listOf("Fetch", "TCP", "Delay", "Exit IP", "Clean")
private fun stepIndex(stage: String): Int = when (stage) {
    "fetch", "parse" -> 0
    "tcp" -> 1
    "real" -> 2
    "exit" -> 3
    "fraud" -> 4
    else -> -1
}

@Composable
private fun GradientBar(fraction: Float, modifier: Modifier = Modifier, brush: Brush = Pal.accentBrush) {
    Box(modifier.fillMaxWidth().height(6.dp).clip(RoundedCornerShape(3.dp)).background(Pal.line)) {
        Box(Modifier.fillMaxWidth(fraction.coerceIn(0f, 1f)).height(6.dp).clip(RoundedCornerShape(3.dp)).background(brush))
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
                    Text("Find servers", fontWeight = FontWeight.SemiBold, fontSize = 16.sp)
                    Spacer(Modifier.height(2.dp))
                    Text(
                        if (testing) "${stageLabel(p)} · ${p.done}/${p.total}" + (if (p.alive > 0) " · ${p.alive} ok" else "")
                        else if (lastRun.isNotEmpty()) lastRun
                        else "Fetch subscriptions, then test every server for real.",
                        color = Pal.muted, fontSize = 12.sp, maxLines = 3, overflow = TextOverflow.Ellipsis,
                    )
                }
                Spacer(Modifier.width(10.dp))
                if (testing) {
                    OutlinedButton(onClick = { Core.fire("cancelTest") }, shape = RoundedCornerShape(14.dp)) { Text("Cancel") }
                } else {
                    GradientButton("Test all") { Core.fire("startTest") }
                }
            }
            if (testing) {
                Spacer(Modifier.height(14.dp))
                val cur = stepIndex(p.stage)
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    steps.forEachIndexed { i, name ->
                        val col = when {
                            i < cur -> Pal.green
                            i == cur -> Pal.accent2
                            else -> Pal.dim
                        }
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Box(Modifier.size(7.dp).clip(CircleShape).background(col))
                            Spacer(Modifier.width(4.dp))
                            Text(name, color = col, fontSize = 11.sp, fontWeight = if (i == cur) FontWeight.SemiBold else FontWeight.Normal)
                        }
                    }
                }
                Spacer(Modifier.height(10.dp))
                GradientBar(anim)
                Spacer(Modifier.height(8.dp))
                Text(
                    "${p.elapsed.toInt()}s · ~${fmtBytes(p.bytes)} used" + if (p.message.isNotEmpty()) " · ${p.message}" else "",
                    color = Pal.dim, fontSize = 11.sp, maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
            } else if (total > 0) {
                Spacer(Modifier.height(8.dp))
                TextButton(onClick = { Core.fire("retest") }, contentPadding = PaddingValues(horizontal = 0.dp)) {
                    Text("Re-test current list ($total)", color = Pal.accent2)
                }
            }
        }
    }
}

@Composable
fun GradientButton(text: String, enabled: Boolean = true, modifier: Modifier = Modifier, onClick: () -> Unit) {
    val shape = RoundedCornerShape(14.dp)
    Box(
        modifier
            .clip(shape)
            .background(if (enabled) Pal.accentBrush else Brush.linearGradient(listOf(Pal.panel2, Pal.panel2)))
            .clickable(enabled = enabled, onClick = onClick)
            .padding(horizontal = 18.dp, vertical = 11.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(text, color = if (enabled) Color.White else Pal.dim, fontWeight = FontWeight.SemiBold, fontSize = 14.sp)
    }
}

@Composable
private fun SpeedPanel(speed: SpeedProg, working: Int, onTop: (Int) -> Unit, onCustom: () -> Unit) {
    Panel {
        Column {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("Speed test", fontWeight = FontWeight.SemiBold, fontSize = 16.sp)
                    Spacer(Modifier.height(2.dp))
                    Text(
                        if (speed.running) "Testing ${speed.done}/${speed.total} · ${speed.ok} ok · ~${fmtBytes(speed.bytes)}"
                        else "Never automatic. 512 KB per server, you confirm first.",
                        color = Pal.muted, fontSize = 12.sp,
                    )
                }
                if (speed.running) {
                    OutlinedButton(onClick = { Core.fire("cancelSpeed") }, shape = RoundedCornerShape(14.dp)) { Text("Stop") }
                }
            }
            Spacer(Modifier.height(12.dp))
            if (!speed.running) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (n in listOf(10, 20, 30)) ChoiceChip("Top $n", working > 0, Modifier.weight(1f)) { onTop(n) }
                    ChoiceChip("N…", working > 0, Modifier.weight(1f), onCustom)
                }
            } else {
                GradientBar(
                    if (speed.total > 0) speed.done.toFloat() / speed.total else 0f,
                    brush = Brush.linearGradient(listOf(Pal.accent2, Pal.green)),
                )
            }
        }
    }
}

@Composable
private fun ChoiceChip(text: String, enabled: Boolean, modifier: Modifier = Modifier, onClick: () -> Unit) {
    val shape = RoundedCornerShape(12.dp)
    Box(
        modifier
            .clip(shape)
            .background(Pal.glass)
            .border(1.dp, Pal.line, shape)
            .clickable(enabled = enabled, onClick = onClick)
            .padding(vertical = 9.dp),
        contentAlignment = Alignment.Center,
    ) { Text(text, fontSize = 13.sp, fontWeight = FontWeight.Medium, color = if (enabled) Pal.text else Pal.dim) }
}

@Composable
private fun ServerRow(s: Server, active: Boolean, onClick: () -> Unit, onSpeed: () -> Unit, onDetail: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    val clip = LocalClipboardManager.current
    val shape = RoundedCornerShape(16.dp)
    Row(
        Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(if (active) Brush.horizontalGradient(listOf(Color(0xFF231C52), Color(0xFF12202E))) else Pal.cardBrush)
            .border(1.dp, if (active) Pal.accent else Pal.line, shape)
            .combinedClickable(onClick = onClick, onLongClick = { menu = true })
            .padding(start = 12.dp, top = 10.dp, bottom = 10.dp, end = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val flag = flagEmoji(s.cc)
        Box(
            Modifier.size(38.dp).clip(CircleShape).background(Pal.glass),
            contentAlignment = Alignment.Center,
        ) { Text(if (flag.isNotEmpty()) flag else "🌐", fontSize = 18.sp) }
        Spacer(Modifier.width(10.dp))
        Column(Modifier.weight(1f)) {
            Text(s.name, fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis, fontWeight = FontWeight.Medium, color = Pal.text)
            Spacer(Modifier.height(2.dp))
            val sub = buildString {
                append(s.proto)
                if (s.isp.isNotEmpty()) append(" · ").append(s.isp)
                if (s.speedTested) {
                    append(" · ")
                    if (s.speedErr.isEmpty()) append(String.format("%.0f KB/s", s.speedKBps)) else append("speed failed")
                }
            }
            Text(sub, fontSize = 11.sp, color = Pal.dim, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.width(6.dp))
        Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Pill(if (s.delay > 0) "${s.delay} ms" else "—", latencyColor(s.delay), mono = true)
            if (s.cleanLabel.isNotEmpty() && s.cleanLabel != "Unknown") {
                Pill(if (s.clean >= 0) "${s.clean}" else s.cleanLabel, cleanColor(s.cleanLabel))
            }
        }
        Box {
            IconButton(onClick = { menu = true }) { Icon(Icons.Filled.MoreVert, contentDescription = "More", tint = Pal.dim) }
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
