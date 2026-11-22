@file:OptIn(ExperimentalMaterial3Api::class)

package com.veepeeen.app.ui

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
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
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.List
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.veepeeen.app.Core
import com.veepeeen.app.R

private data class Tab(val label: String, val icon: ImageVector)

private val tabs = listOf(
    Tab("Servers", Icons.Filled.Home),
    Tab("Subs", Icons.Filled.List),
    Tab("Settings", Icons.Filled.Settings),
    Tab("Logs", Icons.Filled.Info),
)

@Composable
fun AppRoot(onConnect: (String) -> Unit, onDisconnect: () -> Unit) {
    var tab by rememberSaveable { mutableIntStateOf(0) }
    val snack = remember { SnackbarHostState() }
    val conn by Core.conn.collectAsState()

    LaunchedEffect(Unit) {
        Core.messages.collect { snack.showSnackbar(it) }
    }

    Box(Modifier.fillMaxSize().background(Pal.bgBrush)) {
        Scaffold(
            containerColor = Color.Transparent,
            snackbarHost = { SnackbarHost(snack) },
            topBar = {
                Row(
                    Modifier.fillMaxWidth().padding(start = 18.dp, end = 18.dp, top = 14.dp, bottom = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Image(
                        painterResource(R.drawable.vee_logo), contentDescription = null,
                        modifier = Modifier.size(34.dp).clip(RoundedCornerShape(10.dp)),
                    )
                    Spacer(Modifier.width(12.dp))
                    Column(Modifier.weight(1f)) {
                        Text("VeePeeEn", fontWeight = FontWeight.Bold, fontSize = 20.sp, color = Pal.text)
                        Text(
                            tabs[tab].label.let { if (it == "Subs") "Subscriptions" else it },
                            fontSize = 12.sp, color = Pal.dim,
                        )
                    }
                    StatusChip(conn.state)
                }
            },
            bottomBar = { FloatingNav(tab) { tab = it } },
        ) { padding ->
            Box(Modifier.fillMaxSize().padding(padding)) {
                val err = Core.initError
                if (err != null) {
                    Text("Could not start the VeePeeEn core: $err", color = Pal.red, modifier = Modifier.padding(16.dp))
                } else {
                    AnimatedContent(
                        targetState = tab,
                        transitionSpec = { fadeIn() togetherWith fadeOut() },
                        label = "tab",
                    ) { t ->
                        when (t) {
                            0 -> ServersScreen(onConnect, onDisconnect)
                            1 -> SubsScreen()
                            2 -> SettingsScreen()
                            else -> LogsScreen()
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun StatusChip(state: String) {
    val (label, color) = when (state) {
        "connected" -> "Protected" to Pal.green
        "connecting" -> "Connecting" to Pal.amber
        "error" -> "Error" to Pal.red
        else -> "Off" to Pal.dim
    }
    val c by animateColorAsState(color, label = "chip")
    Row(
        Modifier
            .clip(CircleShape)
            .background(c.copy(alpha = 0.14f))
            .border(1.dp, c.copy(alpha = 0.35f), CircleShape)
            .padding(horizontal = 10.dp, vertical = 5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(7.dp).clip(CircleShape).background(c))
        Spacer(Modifier.width(6.dp))
        Text(label, color = c, fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
    }
}

@Composable
private fun FloatingNav(selected: Int, onSelect: (Int) -> Unit) {
    val shape = RoundedCornerShape(24.dp)
    Box(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp)) {
        Row(
            Modifier
                .fillMaxWidth()
                .clip(shape)
                .background(Color(0xF0121624))
                .border(1.dp, Pal.line, shape)
                .padding(6.dp),
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            tabs.forEachIndexed { i, t ->
                val on = i == selected
                val bg by animateColorAsState(if (on) Pal.accent.copy(alpha = 0.22f) else Color.Transparent, label = "navbg")
                val fg by animateColorAsState(if (on) Pal.text else Pal.dim, label = "navfg")
                Column(
                    Modifier
                        .weight(1f)
                        .clip(RoundedCornerShape(18.dp))
                        .background(bg)
                        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null) { onSelect(i) }
                        .padding(vertical = 8.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Icon(t.icon, contentDescription = t.label, tint = if (on) Pal.accent2 else fg, modifier = Modifier.size(22.dp))
                    Spacer(Modifier.height(2.dp))
                    Text(t.label, color = fg, fontSize = 11.sp, fontWeight = if (on) FontWeight.SemiBold else FontWeight.Normal)
                }
            }
        }
    }
}
