@file:OptIn(ExperimentalMaterial3Api::class)

package com.veepeeen.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.veepeeen.app.Core
import com.veepeeen.app.Sub
import com.veepeeen.app.launchMain
import org.json.JSONArray
import org.json.JSONObject

// ---------------- subscriptions ----------------

@Composable
fun SubsScreen() {
    val subs by Core.subs.collectAsState()
    var url by remember { mutableStateOf("") }
    var name by remember { mutableStateOf("") }
    var confirmDelete by remember { mutableStateOf<Sub?>(null) }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        item {
            Panel {
                Column {
                    Text("Add subscription", fontWeight = FontWeight.SemiBold)
                    Spacer(Modifier.height(6.dp))
                    OutlinedTextField(
                        value = url, onValueChange = { url = it.trim() }, label = { Text("URL (http/https)") },
                        singleLine = true, modifier = Modifier.fillMaxWidth(),
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri),
                    )
                    OutlinedTextField(
                        value = name, onValueChange = { name = it }, label = { Text("Name (optional)") },
                        singleLine = true, modifier = Modifier.fillMaxWidth(),
                    )
                    Spacer(Modifier.height(8.dp))
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(onClick = {
                            Core.fire("addSub", JSONObject().put("url", url).put("name", name)) { r ->
                                if (r != null) {
                                    Core.setSubs(r)
                                    url = ""
                                    name = ""
                                }
                            }
                        }, enabled = url.startsWith("http")) { Text("Add") }
                        OutlinedButton(onClick = { Core.fire("restoreSubs") { Core.setSubs(it) } }) { Text("Restore defaults") }
                    }
                    Spacer(Modifier.height(6.dp))
                    Text(
                        "raw.githubusercontent.com links fall back to the jsDelivr mirror automatically when GitHub is blocked.",
                        color = Pal.dim, fontSize = 11.sp,
                    )
                }
            }
        }
        items(subs, key = { it.url }) { s -> SubRow(s, onDelete = { confirmDelete = s }) }
        item { Spacer(Modifier.height(24.dp)) }
    }

    confirmDelete?.let { s ->
        AlertDialog(
            onDismissRequest = { confirmDelete = null },
            title = { Text("Remove subscription?") },
            text = { Text(s.name) },
            confirmButton = {
                TextButton(onClick = {
                    Core.fire("removeSub", JSONObject().put("url", s.url)) { Core.setSubs(it) }
                    confirmDelete = null
                }) { Text("Remove") }
            },
            dismissButton = { TextButton(onClick = { confirmDelete = null }) { Text("Cancel") } },
        )
    }
}

@Composable
private fun SubRow(s: Sub, onDelete: () -> Unit) {
    Panel {
        Column {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(s.name, fontWeight = FontWeight.Medium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    Text(s.url, color = Pal.dim, fontSize = 11.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                Switch(checked = s.enabled, onCheckedChange = { en ->
                    Core.fire("setSubEnabled", JSONObject().put("url", s.url).put("enabled", en)) { Core.setSubs(it) }
                })
                IconButton(onClick = onDelete) { Icon(Icons.Filled.Delete, contentDescription = "Remove", tint = Pal.muted) }
            }
            if (s.lastError.isNotEmpty()) {
                Text(s.lastError, color = Pal.red, fontSize = 11.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
            } else if (s.lastCount > 0) {
                Text("${s.lastCount} links · via ${s.lastVia}", color = Pal.muted, fontSize = 12.sp)
            }
            s.stats?.let { st ->
                Text(
                    "Last test: ${st.parsed} parsed · ${st.alive} reachable · ${st.working} working (${st.rate}%) · " +
                        "clean ${st.clean} / medium ${st.medium} / dirty ${st.dirty}",
                    color = Pal.muted, fontSize = 12.sp,
                )
            }
        }
    }
}

// ---------------- settings ----------------

@Composable
fun SettingsScreen() {
    val settings by Core.settings.collectAsState()
    val clip = LocalClipboardManager.current
    var tunnelDns by remember(settings) { mutableStateOf(settings.tunnelDns) }
    var fraud by remember(settings) { mutableStateOf(settings.fraudCheck) }
    var maxDeep by remember(settings) { mutableStateOf(settings.maxDeep.toString()) }
    var inFlight by remember(settings) { mutableStateOf(settings.inFlight.toString()) }
    var tcpConc by remember(settings) { mutableStateOf(settings.tcpConcurrency.toString()) }
    var ipapiKey by remember(settings) { mutableStateOf(settings.ipapiIsKey) }
    var pcKey by remember(settings) { mutableStateOf(settings.proxyCheckKey) }

    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Panel {
            Column {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text("Tunnel DNS", fontWeight = FontWeight.SemiBold)
                        Text(
                            "On: apps' DNS goes over the tunnel (DoH 1.1.1.1 via the proxy). Off: system DNS. " +
                                "Server domains always use system DNS. Applies on the next connect.",
                            color = Pal.muted, fontSize = 12.sp,
                        )
                    }
                    Switch(checked = tunnelDns, onCheckedChange = { tunnelDns = it })
                }
            }
        }
        ConnectivitySection()
        Text("TESTING & MORE", style = captionStyle, modifier = Modifier.padding(start = 4.dp, top = 6.dp))
        Panel {
            Column {
                Text("Testing", fontWeight = FontWeight.SemiBold)
                Spacer(Modifier.height(6.dp))
                NumField("Deep check: best N servers (exit IP + clean score)", maxDeep) { maxDeep = it }
                NumField("Servers tested at once (real delay)", inFlight) { inFlight = it }
                NumField("TCP pre-filter concurrency", tcpConc) { tcpConc = it }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text("Clean (fraud) score in deep check", modifier = Modifier.weight(1f))
                    Switch(checked = fraud, onCheckedChange = { fraud = it })
                }
                Text("Speed tests never run automatically.", color = Pal.dim, fontSize = 11.sp)
            }
        }
        Panel {
            Column {
                Text("Optional API keys", fontWeight = FontWeight.SemiBold)
                Text(
                    "ipapi.is: free key unlocks VPN/proxy/abuser flags. proxycheck.io: raises the daily limit.",
                    color = Pal.muted, fontSize = 12.sp,
                )
                OutlinedTextField(
                    value = ipapiKey, onValueChange = { ipapiKey = it.trim() }, label = { Text("ipapi.is key") },
                    singleLine = true, modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = pcKey, onValueChange = { pcKey = it.trim() }, label = { Text("proxycheck.io key") },
                    singleLine = true, modifier = Modifier.fillMaxWidth(),
                )
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Button(onClick = {
                Core.saveSettings(settings.with {
                    put("tunnelDns", tunnelDns)
                    put("fraudCheck", fraud)
                    put("maxDeep", (maxDeep.toIntOrNull() ?: 60).coerceIn(1, 2000))
                    put("inFlight", (inFlight.toIntOrNull() ?: 24).coerceIn(1, 128))
                    put("tcpConcurrency", (tcpConc.toIntOrNull() ?: 128).coerceIn(8, 512))
                    put("ipapiIsKey", ipapiKey)
                    put("proxyCheckKey", pcKey)
                })
            }) { Text("Save") }
            OutlinedButton(onClick = { Core.resetSettings() }) { Text("Reset defaults") }
        }
        Panel {
            Column {
                Text("Local proxy", fontWeight = FontWeight.SemiBold)
                Text(
                    "While connected, a SOCKS5 + HTTP proxy listens on 127.0.0.1:${settings.port}. " +
                        "All apps except VeePeeEn are routed through the VPN.",
                    color = Pal.muted, fontSize = 12.sp,
                )
            }
        }
        Panel {
            Column {
                Text("Export", fontWeight = FontWeight.SemiBold)
                Text("Copy working servers as a base64 subscription (v2rayN, Hiddify, NekoBox…).", color = Pal.muted, fontSize = 12.sp)
                Spacer(Modifier.height(6.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (onlyClean in listOf(false, true)) {
                        OutlinedButton(onClick = {
                            Core.fire("export", JSONObject().put("onlyClean", onlyClean)) { r ->
                                if (r != null) {
                                    val s = JSONArray("[$r]").getString(0)
                                    Core.scope.launchMain { clip.setText(AnnotatedString(s)); Core.toast("Subscription copied") }
                                }
                            }
                        }) { Text(if (onlyClean) "Copy clean only" else "Copy all working") }
                    }
                }
            }
        }
        Text("VeePeeEn ${Core.version} · ${Core.singbox}", color = Pal.dim, fontSize = 11.sp)
        Spacer(Modifier.height(24.dp))
    }
}

@Composable
private fun NumField(label: String, value: String, onChange: (String) -> Unit) {
    OutlinedTextField(
        value = value, onValueChange = { v -> onChange(v.filter { it.isDigit() }.take(4)) },
        label = { Text(label, fontSize = 12.sp) }, singleLine = true, modifier = Modifier.fillMaxWidth(),
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
    )
}

// ---------------- logs ----------------

@Composable
fun LogsScreen() {
    val logs by Core.logs.collectAsState()
    val clip = LocalClipboardManager.current
    val state = rememberLazyListState()
    LaunchedEffect(Unit) { Core.refreshLogs() }
    LaunchedEffect(logs.size) { if (logs.isNotEmpty()) state.scrollToItem(logs.size - 1) }
    Column(Modifier.fillMaxSize().padding(horizontal = 12.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(vertical = 6.dp)) {
            OutlinedButton(onClick = {
                clip.setText(AnnotatedString(logs.joinToString("\n")))
                Core.toast("Logs copied")
            }) { Text("Copy") }
            OutlinedButton(onClick = {
                Core.fire("clearLogs") { Core.logs.value = emptyList() }
            }) { Text("Clear") }
            Spacer(Modifier.width(4.dp))
        }
        LazyColumn(state = state, modifier = Modifier.fillMaxSize()) {
            items(logs) { line ->
                Text(
                    line, fontFamily = FontFamily.Monospace, fontSize = 10.5.sp, color = Pal.muted,
                    modifier = Modifier.padding(vertical = 1.dp),
                )
            }
        }
    }
}
