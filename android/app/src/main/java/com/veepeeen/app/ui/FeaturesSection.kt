@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)

package com.veepeeen.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.veepeeen.app.Conn
import com.veepeeen.app.Core
import com.veepeeen.app.Settings
import com.veepeeen.app.flagEmoji
import com.veepeeen.app.fmtBytes
import org.json.JSONObject
import java.text.DateFormat
import java.util.Date

private fun save(s: Settings, block: JSONObject.() -> Unit) = Core.saveSettings(s.with(block), quiet = true)

@Composable
private fun FeatureHeader(title: String, sub: String, checked: Boolean, enabled: Boolean = true, onChange: (Boolean) -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(title, fontWeight = FontWeight.SemiBold, color = if (enabled) Pal.text else Pal.dim)
            Text(sub, color = Pal.muted, fontSize = 12.sp)
        }
        Switch(checked = checked, enabled = enabled, onCheckedChange = onChange)
    }
}

@Composable
private fun SmallSwitch(text: String, checked: Boolean, onChange: (Boolean) -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(text, fontSize = 13.sp, modifier = Modifier.weight(1f))
        Switch(checked = checked, onCheckedChange = onChange)
    }
}

@Composable
private fun StatusBox(text: String, ok: Boolean) {
    Text(
        text, fontSize = 12.sp, color = if (ok) Pal.text else Pal.muted,
        modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp))
            .background(if (ok) Pal.greenSoft else Pal.glass).padding(10.dp),
    )
}

/** Small numeric field that saves when it loses its value change debounce (on every valid edit). */
@Composable
private fun SmallNum(label: String, value: Int, range: IntRange, modifier: Modifier = Modifier, onSave: (Int) -> Unit) {
    var t by remember(value) { mutableStateOf(value.toString()) }
    OutlinedTextField(
        value = t,
        onValueChange = { v ->
            t = v.filter { it.isDigit() }.take(4)
            t.toIntOrNull()?.let { if (it in range && it != value) onSave(it) }
        },
        label = { Text(label, fontSize = 11.sp) }, singleLine = true, modifier = modifier,
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
    )
}

@Composable
private fun SavedText(label: String, value: String, placeholder: String, onSave: (String) -> Unit) {
    var t by remember(value) { mutableStateOf(value) }
    val trailing: (@Composable () -> Unit)? = if (t != value) {
        { TextButton(onClick = { onSave(t.trim()) }) { Text("Save") } }
    } else null
    OutlinedTextField(
        value = t, onValueChange = { t = it }, label = { Text(label, fontSize = 11.sp) },
        placeholder = { Text(placeholder, fontSize = 12.sp, color = Pal.dim) },
        modifier = Modifier.fillMaxWidth(), minLines = 1, maxLines = 4,
        trailingIcon = trailing,
    )
}

/** Settings: WARP chain, clean Cloudflare IPs, auto-failover, Iran direct. Everything opt-in. */
@Composable
fun ConnectivitySection() {
    val s by Core.settings.collectAsState()
    val warp by Core.warp.collectAsState()
    val clean by Core.cleanIps.collectAsState()
    val scan by Core.cleanScan.collectAsState()
    val clip = LocalClipboardManager.current
    var importOpen by remember { mutableStateOf(false) }
    var confirmScan by remember { mutableStateOf<Long?>(null) }
    var busyWarp by remember { mutableStateOf(false) }

    Text("CONNECTIVITY", style = captionStyle, modifier = Modifier.padding(start = 4.dp, top = 6.dp))

    // ---- WARP ----
    Panel {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            FeatureHeader(
                "Clean exit via WARP",
                "Server → Cloudflare WARP → internet. Sites see a clean Cloudflare IP. Needs a server that relays UDP; adds ~30–80 ms.",
                s.warpChain && warp.configured, enabled = warp.configured,
            ) { on -> save(s) { put("warpChain", on) } }
            StatusBox(
                if (warp.configured) "WARP ready · ${if (warp.source == "imported") "imported config" else "free account"} · ${warp.address}"
                else "No WARP account yet. Set up a free one, or import a WireGuard / WARP+ config.",
                warp.configured,
            )
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                OutlinedButton(enabled = !busyWarp, onClick = {
                    busyWarp = true
                    Core.fire("setupWarp") { r ->
                        busyWarp = false
                        if (r != null) Core.toast("WARP account ready. Turn on the switch to use it.")
                    }
                }) { Text(if (busyWarp) "Setting up…" else if (warp.configured) "New free account" else "Set up free (~5 KB)") }
                OutlinedButton(onClick = { importOpen = true }) { Text("Import config") }
                if (warp.configured) TextButton(onClick = {
                    Core.fire("resetWarp")
                    if (s.warpChain) save(s) { put("warpChain", false) }
                }) { Text("Remove", color = Pal.red) }
            }
            SmallSwitch("If WARP fails on a server, stay connected without it", s.warpFallback) { on -> save(s) { put("warpFallback", on) } }
            SavedText("WARP endpoint (optional)", s.warpEndpoint, "162.159.192.1:2408") { v -> save(s) { put("warpEndpoint", v) } }
        }
    }

    // ---- Clean IPs ----
    Panel {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            FeatureHeader(
                "Clean Cloudflare IPs",
                "Configs that ride Cloudflare's CDN use the Cloudflare IPs fastest from your network. Applies from the next test.",
                s.cleanIp,
            ) { on -> save(s) { put("cleanIp", on) } }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                SmallNum("IPs to probe", s.cleanIpSample, 20..2000, Modifier.weight(1f)) { v -> save(s) { put("cleanIpSample", v) } }
                SmallNum("Use the best", s.cleanIpUse, 1..30, Modifier.weight(1f)) { v -> save(s) { put("cleanIpUse", v) } }
            }
            SavedText("Your own IPs (optional)", s.cleanIpList, "104.17.10.20, 172.67.1.2") { v -> save(s) { put("cleanIpList", v) } }
            if (scan.running) {
                Text("Scanning ${scan.done}/${scan.total} · ${scan.ok} answered · ~${fmtBytes(scan.bytes)}", fontSize = 12.sp, color = Pal.accent2)
                OutlinedButton(onClick = { Core.fire("cancelCleanScan") }) { Text("Cancel scan") }
            } else {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    GradientButton("Scan now") {
                        Core.fire("cleanEstimate") { r -> r?.toLongOrNull()?.let { confirmScan = it } }
                    }
                    if (clean.scannedAt > 0) Text(
                        "${clean.ips.size} of ${clean.tested} worked · " +
                            DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT).format(Date(clean.scannedAt * 1000)),
                        fontSize = 11.sp, color = Pal.dim,
                    )
                }
            }
            if (clean.ips.isNotEmpty()) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    clean.ips.take(10).forEachIndexed { i, c ->
                        Text(
                            "${c.ip}  ${c.ms} ms${if (c.colo.isNotEmpty()) " · ${c.colo}" else ""}",
                            fontSize = 11.sp, fontFamily = FontFamily.Monospace,
                            color = if (i < s.cleanIpUse) Pal.text else Pal.dim,
                            modifier = Modifier.clip(RoundedCornerShape(50))
                                .background(if (i < s.cleanIpUse) Pal.greenSoft else Pal.glass)
                                .clickable { clip.setText(AnnotatedString(c.ip)); Core.toast("Copied ${c.ip}") }
                                .padding(horizontal = 9.dp, vertical = 4.dp),
                        )
                    }
                }
            }
        }
    }

    // ---- Failover ----
    Panel {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            FeatureHeader(
                "Auto-failover",
                "Keeps the best tested servers ready and switches live if yours dies. Only checks when no data is flowing.",
                s.failover,
            ) { on -> save(s) { put("failover", on) } }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                SmallNum("Backups", s.failoverPool, 1..20, Modifier.weight(1f)) { v -> save(s) { put("failoverPool", v) } }
                SmallNum("Check every (s)", s.failoverCheckSec, 10..600, Modifier.weight(1f)) { v -> save(s) { put("failoverCheckSec", v) } }
            }
        }
    }

    // ---- Iran direct ----
    Panel {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            FeatureHeader(
                "Iranian sites direct",
                ".ir and a bundled list of Iranian sites and IP ranges skip the VPN. Saves data and keeps local apps working.",
                s.iranDirect,
            ) { on -> save(s) { put("iranDirect", on) } }
            SavedText("Also bypass these domains", s.directDomains, "digikala.com, snapp.ir") { v -> save(s) { put("directDomains", v) } }
            Text("Changes apply the next time you connect.", color = Pal.dim, fontSize = 11.sp)
        }
    }

    // ---- TLS fragment ----
    Panel {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            FeatureHeader(
                "TLS fragment",
                "Splits the first TLS packet so filters can't read the server name. Helps TLS configs that get cut off. Adds a few ms per new connection; REALITY and UDP protocols are left alone.",
                s.tlsFragment,
            ) { on -> save(s) { put("tlsFragment", on) } }
            Text("Applies to tests and connections. Re-test after turning it on.", color = Pal.dim, fontSize = 11.sp)
        }
    }

    if (importOpen) {
        var text by remember { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { importOpen = false },
            title = { Text("Import WireGuard / WARP+ config") },
            text = {
                OutlinedTextField(
                    value = text, onValueChange = { text = it }, minLines = 6, maxLines = 12,
                    placeholder = { Text("[Interface]\nPrivateKey = …\nAddress = 172.16.0.2/32\n[Peer]\nPublicKey = …", fontSize = 12.sp) },
                    textStyle = androidx.compose.ui.text.TextStyle(fontFamily = FontFamily.Monospace, fontSize = 12.sp),
                    modifier = Modifier.fillMaxWidth(),
                )
            },
            confirmButton = {
                TextButton(onClick = {
                    Core.fire("importWarp", JSONObject().put("text", text)) { r -> if (r != null) Core.toast("WireGuard config saved") }
                    importOpen = false
                }) { Text("Save") }
            },
            dismissButton = { TextButton(onClick = { importOpen = false }) { Text("Cancel") } },
        )
    }

    confirmScan?.let { est ->
        AlertDialog(
            onDismissRequest = { confirmScan = null },
            title = { Text("Scan Cloudflare IPs?") },
            text = { Text("Probes ${s.cleanIpSample} Cloudflare IPs directly from your network (not through the VPN). Uses at most ~${fmtBytes(est)} and takes under a minute.") },
            confirmButton = { TextButton(onClick = { confirmScan = null; Core.fire("startCleanScan") }) { Text("Scan") } },
            dismissButton = { TextButton(onClick = { confirmScan = null }) { Text("Cancel") } },
        )
    }
}

/** Chips on the connection card for the active features. */
@Composable
fun FeatureChips(c: Conn) {
    val chips = buildList {
        if (c.warp) add("WARP" to Pal.amber)
        if (c.exitIp.isNotEmpty()) add(("exit " + flagEmoji(c.exitCc) + " " + c.exitIp).replace("  ", " ") to Pal.accent2)
        if (c.cleanIp.isNotEmpty()) add("clean IP ${c.cleanIp}" to Pal.green)
        if (c.backups > 0) add(("${c.backups} backups" + if (c.switches > 0) " · ${c.switches} switched" else "") to Pal.accent)
        if (c.iranDirect) add("🇮🇷 direct" to Pal.muted)
    }
    if (chips.isEmpty() && c.note.isEmpty() && !c.warpAvail) return
    Spacer(Modifier.height(8.dp))
    FlowRow(
        horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
        verticalArrangement = Arrangement.spacedBy(6.dp),
        modifier = Modifier.fillMaxWidth(),
    ) { chips.forEach { (t, col) -> Pill(t, col) } }
    if (c.note.isNotEmpty()) {
        Spacer(Modifier.height(6.dp))
        Text(c.note, color = Pal.amber, fontSize = 11.sp)
    }
    if (c.warpAvail) {
        Spacer(Modifier.height(4.dp))
        TextButton(onClick = {
            Core.fire("retryWarp") { r -> if (r != null) Core.toast("WARP is back on") }
        }) { Text("Retry WARP") }
    }
}
