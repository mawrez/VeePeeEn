package com.veepeeen.app

import android.content.Context
import com.veepeeen.gocore.vpncore.EventSink
import com.veepeeen.gocore.vpncore.Vpncore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

/**
 * Bridge to the Go core (gomobile). Holds the UI state as StateFlows, fed by Go events.
 * Go calls onEvent on its own threads; StateFlow updates are thread-safe.
 */
object Core : EventSink {
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    private val lock = Any()
    private val servers = LinkedHashMap<String, Server>()

    val results = MutableStateFlow<List<Server>>(emptyList())
    val progress = MutableStateFlow(Progress())
    val testing = MutableStateFlow(false)
    val conn = MutableStateFlow(Conn())
    val subs = MutableStateFlow<List<Sub>>(emptyList())
    val settings = MutableStateFlow(Settings())
    val speed = MutableStateFlow(SpeedProg())
    val logs = MutableStateFlow<List<String>>(emptyList())
    val lastRun = MutableStateFlow("")
    val messages = MutableSharedFlow<String>(extraBufferCapacity = 16)
    val warp = MutableStateFlow(WarpInfo())
    val cleanIps = MutableStateFlow(CleanIps())
    val cleanScan = MutableStateFlow(CleanScan())

    @Volatile var version = ""
    @Volatile var singbox = ""
    @Volatile var speedOverhead = 20L * 1024

    @Volatile private var initialized = false
    @Volatile var initError: String? = null

    @Synchronized
    fun init(ctx: Context) {
        if (initialized) return
        try {
            Vpncore.init(ctx.filesDir.absolutePath + "/core", this)
            initialized = true
            refreshState()
        } catch (e: Throwable) {
            initError = e.message ?: e.toString()
        }
    }

    fun toast(msg: String) {
        messages.tryEmit(msg)
    }

    override fun onEvent(name: String, data: String) {
        try {
            when (name) {
                "progress" -> progress.value = Progress.from(JSONObject(data))
                "results" -> merge(Server.list(JSONArray(data)), replace = false)
                "subs" -> subs.value = Sub.list(JSONArray(data))
                "conn" -> conn.value = Conn.from(JSONObject(data))
                "log" -> {
                    val line = JSONArray("[$data]").getString(0)
                    val cur = logs.value
                    logs.value = if (cur.size >= 1500) cur.drop(cur.size - 1499) + line else cur + line
                }
                "test:start" -> {
                    testing.value = true
                    merge(emptyList(), replace = true)
                }
                "test:done" -> {
                    val o = JSONObject(data)
                    testing.value = false
                    val rs = o.optJSONArray("results")
                    if (rs != null) merge(Server.list(rs), replace = true)
                    val c = o.optJSONObject("counts")
                    val cancelled = o.optBoolean("cancelled")
                    val secs = o.optDouble("seconds", 0.0).toInt()
                    if (c != null) {
                        val summary = "${if (cancelled) "Cancelled" else "Done"} in ${secs}s · " +
                            "${c.optInt("input")} servers → ${c.optInt("stage1Alive")} reachable → " +
                            "${c.optInt("stage2Working")} working · ${c.optInt("stage3Exit")} deep-checked · " +
                            "~${fmtBytes(c.optLong("bytes"))} used"
                        lastRun.value = summary
                        toast(summary)
                    } else if (o.has("error")) {
                        toast("Test failed: " + o.optString("error"))
                    }
                }
                "speed" -> speed.value = SpeedProg.from(JSONObject(data))
                "warp" -> warp.value = WarpInfo.from(JSONObject(data))
                "cleanscan" -> cleanScan.value = CleanScan.from(JSONObject(data))
                "cleanips" -> cleanIps.value = CleanIps.from(JSONObject(data))
                "speed:error" -> toast("Speed test failed: " + JSONArray("[$data]").getString(0))
            }
        } catch (_: Throwable) {
        }
    }

    private fun merge(list: List<Server>, replace: Boolean) {
        synchronized(lock) {
            if (replace) servers.clear()
            for (s in list) servers[s.id] = s
            results.value = servers.values.sortedWith(
                compareBy<Server> { if (it.delay > 0) 0 else 1 }.thenBy { it.delay }.thenBy { it.tcpMs }
            )
        }
    }

    /** Runs a Go command on the IO dispatcher; errors become a snackbar message and null. */
    suspend fun call(method: String, args: JSONObject? = null): String? = withContext(Dispatchers.IO) {
        try {
            Vpncore.call(method, args?.toString() ?: "")
        } catch (e: Throwable) {
            toast(e.message ?: e.toString())
            null
        }
    }

    fun fire(method: String, args: JSONObject? = null, then: (String?) -> Unit = {}) {
        scope.launch { then(call(method, args)) }
    }

    fun refreshState() {
        scope.launch {
            val s = call("state") ?: return@launch
            val o = JSONObject(s)
            version = o.optString("version")
            singbox = o.optString("singbox")
            speedOverhead = o.optLong("speedOverhead", speedOverhead)
            settings.value = Settings(o.optJSONObject("settings") ?: JSONObject())
            subs.value = Sub.list(o.optJSONArray("subs"))
            merge(Server.list(o.optJSONArray("results")), replace = true)
            o.optJSONObject("conn")?.let { conn.value = Conn.from(it) }
            testing.value = o.optBoolean("testing")
            o.optJSONObject("speed")?.let { speed.value = SpeedProg.from(it) }
            o.optJSONObject("warp")?.let { warp.value = WarpInfo.from(it) }
            o.optJSONObject("cleanIps")?.let { cleanIps.value = CleanIps.from(it) }
            o.optJSONObject("cleanScan")?.let { cleanScan.value = CleanScan.from(it) }
        }
    }

    fun refreshLogs() {
        scope.launch {
            val s = call("logs") ?: return@launch
            val a = JSONArray(s)
            logs.value = (0 until a.length()).map { a.getString(it) }
        }
    }

    fun saveSettings(s: Settings, quiet: Boolean = false) {
        if (quiet) settings.value = s
        fire("saveSettings", JSONObject().put("settings", s.raw)) { r ->
            if (r != null) {
                settings.value = Settings(JSONObject(r))
                if (!quiet) toast("Settings saved")
            }
        }
    }

    fun resetSettings() {
        fire("resetSettings") { r -> if (r != null) settings.value = Settings(JSONObject(r)) }
    }

    fun setSubs(r: String?) {
        if (r != null) subs.value = Sub.list(JSONArray(r))
    }

    /** Data a speed test of n servers will roughly use. */
    fun speedEstimate(n: Int): Long = n * (settings.value.speedBytes + speedOverhead)

    fun speedTest(ids: List<String>) {
        if (ids.isEmpty()) {
            toast("No working servers yet: run a test first")
            return
        }
        fire("speedTest", JSONObject().put("ids", JSONArray(ids)))
    }

    fun connStateNow(): Conn = try {
        Conn.from(JSONObject(Vpncore.connState()))
    } catch (_: Throwable) {
        conn.value
    }
}

/** Runs block on the main thread. */
fun CoroutineScope.launchMain(block: suspend CoroutineScope.() -> Unit) = launch(Dispatchers.Main, block = block)
