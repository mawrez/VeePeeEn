package com.veepeeen.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.net.VpnService
import android.os.Build
import android.os.ParcelFileDescriptor
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import com.veepeeen.gocore.vpncore.TunBuilder
import com.veepeeen.gocore.vpncore.Vpncore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

/**
 * The VPN: a foreground VpnService whose TUN is handed to the in-process sing-box (Go).
 * All apps are routed through it except VeePeeEn itself (so its own tests and the proxy's
 * connection to the server never loop back into the tunnel).
 */
class VeePeeEnVpnService : VpnService(), TunBuilder {
    companion object {
        const val ACTION_CONNECT = "com.veepeeen.app.CONNECT"
        const val ACTION_DISCONNECT = "com.veepeeen.app.DISCONNECT"
        const val EXTRA_ID = "id"
        private const val CHANNEL = "vpn"
        private const val NOTIF_ID = 1

        @Volatile
        var running = false
            private set

        fun connect(ctx: Context, id: String) {
            val i = Intent(ctx, VeePeeEnVpnService::class.java).setAction(ACTION_CONNECT).putExtra(EXTRA_ID, id)
            ContextCompat.startForegroundService(ctx, i)
        }

        fun disconnect(ctx: Context) {
            if (running) {
                ctx.startService(Intent(ctx, VeePeeEnVpnService::class.java).setAction(ACTION_DISCONNECT))
            } else {
                Core.scope.launch(Dispatchers.IO) { Vpncore.disconnectVPN() }
            }
        }
    }

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    @Volatile private var pfd: ParcelFileDescriptor? = null
    @Volatile private var wasConnected = false
    private var watchJob: Job? = null
    private var lastNotif = 0L

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_DISCONNECT -> {
                scope.launch { shutdown() }
            }
            ACTION_CONNECT, VpnService.SERVICE_INTERFACE -> {
                running = true
                startFg(notification("Connecting…", null))
                val id = intent.getStringExtra(EXTRA_ID) ?: ""
                wasConnected = false
                watch()
                scope.launch {
                    try {
                        Vpncore.connectVPN(id, this@VeePeeEnVpnService)
                    } catch (e: Throwable) {
                        Core.toast("Connect failed: " + (e.message ?: e.toString()))
                        shutdown()
                    }
                }
            }
            else -> if (!running) stopSelf()
        }
        return START_NOT_STICKY
    }

    private fun startFg(n: Notification) {
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTIF_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIF_ID, n)
        }
    }

    private fun watch() {
        if (watchJob != null) return
        watchJob = scope.launch {
            Core.conn.collectLatest { c ->
                when (c.state) {
                    "connected" -> {
                        wasConnected = true
                        val now = System.currentTimeMillis()
                        if (now - lastNotif > 2000) {
                            lastNotif = now
                            val flag = flagEmoji(c.cc)
                            val lat = if (c.latency > 0) " · ${c.latency} ms" else ""
                            postNotification(
                                notification(
                                    "Connected · ${if (flag.isNotEmpty()) "$flag " else ""}${c.serverName}",
                                    "↓ ${fmtRate(c.down)}  ↑ ${fmtRate(c.up)}$lat · proxy 127.0.0.1:${c.port}",
                                )
                            )
                        }
                    }
                    "error", "disconnected" -> if (wasConnected) {
                        if (c.state == "error") Core.toast("Connection lost: ${c.error}")
                        shutdown()
                    }
                }
            }
        }
    }

    private fun postNotification(n: Notification) {
        try {
            getSystemService(NotificationManager::class.java)?.notify(NOTIF_ID, n)
        } catch (_: Throwable) {
        }
    }

    private fun notification(title: String, text: String?): Notification {
        val nm = getSystemService(NotificationManager::class.java)
        if (Build.VERSION.SDK_INT >= 26 && nm != null && nm.getNotificationChannel(CHANNEL) == null) {
            nm.createNotificationChannel(NotificationChannel(CHANNEL, "VPN status", NotificationManager.IMPORTANCE_LOW))
        }
        val flags = PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP), flags,
        )
        val stop = PendingIntent.getService(
            this, 1, Intent(this, VeePeeEnVpnService::class.java).setAction(ACTION_DISCONNECT), flags,
        )
        val b = NotificationCompat.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_stat_vpn)
            .setContentTitle(title)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setContentIntent(open)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .addAction(0, "Disconnect", stop)
        if (text != null) b.setContentText(text)
        return b.build()
    }

    /** Called by Go (sing-box tun inbound) on a Go thread: establish the interface, return its fd. */
    override fun openTun(optionsJSON: String): Int {
        val o = JSONObject(optionsJSON)
        val b = Builder()
        b.setSession("VeePeeEn")
        b.setMtu(o.optInt("mtu", 9000))
        var has6 = false
        o.optJSONArray("inet4")?.let { a ->
            for (i in 0 until a.length()) {
                val (addr, len) = splitPrefix(a.getString(i))
                b.addAddress(addr, len)
            }
        }
        o.optJSONArray("inet6")?.let { a ->
            for (i in 0 until a.length()) {
                val (addr, len) = splitPrefix(a.getString(i))
                b.addAddress(addr, len)
                has6 = true
            }
        }
        val r4 = o.optJSONArray("routes4")
        if (r4 != null && r4.length() > 0) {
            for (i in 0 until r4.length()) {
                val (addr, len) = splitPrefix(r4.getString(i))
                b.addRoute(addr, len)
            }
        } else {
            b.addRoute("0.0.0.0", 0)
        }
        if (has6) {
            val r6 = o.optJSONArray("routes6")
            if (r6 != null && r6.length() > 0) {
                for (i in 0 until r6.length()) {
                    val (addr, len) = splitPrefix(r6.getString(i))
                    b.addRoute(addr, len)
                }
            } else {
                b.addRoute("::", 0)
            }
        }
        o.optJSONArray("dns")?.let { a ->
            for (i in 0 until a.length()) b.addDnsServer(a.getString(i))
        }
        try {
            // never route our own traffic (tests, sing-box's connection to the server) into the tunnel
            b.addDisallowedApplication(packageName)
        } catch (_: PackageManager.NameNotFoundException) {
        }
        if (Build.VERSION.SDK_INT >= 29) b.setMetered(false)
        b.setConfigureIntent(
            PendingIntent.getActivity(this, 2, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        )
        val p = b.establish()
            ?: throw IllegalStateException("VPN permission missing, or another app is set as always-on VPN")
        val old = pfd
        pfd = p
        try {
            old?.close()
        } catch (_: Throwable) {
        }
        return p.fd
    }

    private fun splitPrefix(s: String): Pair<String, Int> {
        val i = s.lastIndexOf('/')
        return if (i < 0) Pair(s, if (s.contains(':')) 128 else 32) else Pair(s.substring(0, i), s.substring(i + 1).toInt())
    }

    private suspend fun shutdown() {
        wasConnected = false
        try {
            Vpncore.disconnectVPN()
        } catch (_: Throwable) {
        }
        withContext(Dispatchers.Main) {
            try {
                pfd?.close()
            } catch (_: Throwable) {
            }
            pfd = null
            running = false
            wasConnected = false
            ServiceCompat.stopForeground(this@VeePeeEnVpnService, ServiceCompat.STOP_FOREGROUND_REMOVE)
            stopSelf()
        }
    }

    override fun onRevoke() {
        scope.launch { shutdown() }
    }

    override fun onDestroy() {
        running = false
        val p = pfd
        pfd = null
        Thread {
            try {
                Vpncore.disconnectVPN()
            } catch (_: Throwable) {
            }
            try {
                p?.close()
            } catch (_: Throwable) {
            }
        }.start()
        scope.cancel()
        super.onDestroy()
    }
}
