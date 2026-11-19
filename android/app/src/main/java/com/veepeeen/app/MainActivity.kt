package com.veepeeen.app

import android.Manifest
import android.content.pm.PackageManager
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.ContextCompat
import com.veepeeen.app.ui.AppRoot
import com.veepeeen.app.ui.VeePeeEnTheme

class MainActivity : ComponentActivity() {
    private var pendingConnectId: String? = null

    private val vpnPermission = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { res ->
        val id = pendingConnectId
        pendingConnectId = null
        if (res.resultCode == RESULT_OK && id != null) {
            VeePeeEnVpnService.connect(this, id)
        } else {
            Core.toast("VPN permission was not granted")
        }
    }

    private val notifPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Core.init(applicationContext)
        if (Build.VERSION.SDK_INT >= 33 &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            notifPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        setContent {
            VeePeeEnTheme {
                AppRoot(
                    onConnect = { id -> requestConnect(id) },
                    onDisconnect = { VeePeeEnVpnService.disconnect(this) },
                )
            }
        }
    }

    override fun onResume() {
        super.onResume()
        Core.refreshState()
    }

    /** id "" = best server (lowest latency among Clean ones, else lowest overall). */
    private fun requestConnect(id: String) {
        val intent = try {
            VpnService.prepare(this)
        } catch (e: Throwable) {
            Core.toast("VPN unavailable: ${e.message}")
            return
        }
        if (intent != null) {
            pendingConnectId = id
            vpnPermission.launch(intent)
        } else {
            VeePeeEnVpnService.connect(this, id)
        }
    }
}
