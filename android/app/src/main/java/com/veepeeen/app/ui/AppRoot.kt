@file:OptIn(ExperimentalMaterial3Api::class)

package com.veepeeen.app.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.background
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.List
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationBarItemDefaults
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.veepeeen.app.Core

@Composable
fun AppRoot(onConnect: (String) -> Unit, onDisconnect: () -> Unit) {
    var tab by rememberSaveable { mutableIntStateOf(0) }
    val snack = remember { SnackbarHostState() }
    val conn by Core.conn.collectAsState()

    LaunchedEffect(Unit) {
        Core.messages.collect { snack.showSnackbar(it) }
    }

    Scaffold(
        containerColor = Pal.bg,
        snackbarHost = { SnackbarHost(snack) },
        topBar = {
            Row(
                Modifier.fillMaxWidth().background(Pal.bg).padding(horizontal = 16.dp, vertical = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(
                    Modifier.size(10.dp).clip(CircleShape).background(
                        when (conn.state) {
                            "connected" -> Pal.green
                            "connecting" -> Pal.amber
                            "error" -> Pal.red
                            else -> Pal.dim
                        }
                    )
                )
                Spacer(Modifier.width(10.dp))
                Column(Modifier.weight(1f)) {
                    Text("VeePeeEn", fontWeight = FontWeight.Bold, fontSize = 18.sp, color = Pal.text)
                    Text(
                        when (tab) {
                            0 -> "Servers"
                            1 -> "Subscriptions"
                            2 -> "Settings"
                            else -> "Logs"
                        },
                        fontSize = 12.sp, color = Pal.dim,
                    )
                }
            }
        },
        bottomBar = {
            NavigationBar(containerColor = Pal.bg2, tonalElevation = 0.dp) {
                val items = listOf(
                    Triple("Servers", Icons.Filled.Home, 0),
                    Triple("Subs", Icons.Filled.List, 1),
                    Triple("Settings", Icons.Filled.Settings, 2),
                    Triple("Logs", Icons.Filled.Info, 3),
                )
                for ((label, icon, idx) in items) {
                    NavigationBarItem(
                        selected = tab == idx,
                        onClick = { tab = idx },
                        icon = { Icon(icon, contentDescription = label) },
                        label = { Text(label) },
                        colors = NavigationBarItemDefaults.colors(
                            selectedIconColor = Pal.text,
                            selectedTextColor = Pal.text,
                            indicatorColor = MaterialTheme.colorScheme.primaryContainer,
                            unselectedIconColor = Pal.muted,
                            unselectedTextColor = Pal.muted,
                        ),
                    )
                }
            }
        },
    ) { padding ->
        Box(Modifier.fillMaxSize().padding(padding)) {
            val err = Core.initError
            if (err != null) {
                Text("Could not start the VeePeeEn core: $err", color = Pal.red, modifier = Modifier.padding(16.dp))
            } else {
                when (tab) {
                    0 -> ServersScreen(onConnect, onDisconnect)
                    1 -> SubsScreen()
                    2 -> SettingsScreen()
                    else -> LogsScreen()
                }
            }
        }
    }
}
