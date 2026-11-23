package com.veepeeen.app

import org.json.JSONArray
import org.json.JSONObject

data class Server(
    val id: String,
    val name: String,
    val proto: String,
    val server: String,
    val port: Int,
    val tcpMs: Int,
    val delay: Int,
    val coldMs: Int,
    val exitIp: String,
    val country: String,
    val cc: String,
    val isp: String,
    val clean: Int,
    val cleanLabel: String,
    val speedTested: Boolean,
    val speedKBps: Double,
    val speedErr: String,
    val stage: Int,
) {
    companion object {
        fun from(o: JSONObject) = Server(
            id = o.optString("id"),
            name = o.optString("name"),
            proto = o.optString("proto"),
            server = o.optString("server"),
            port = o.optInt("port"),
            tcpMs = o.optInt("tcpMs"),
            delay = o.optInt("delay"),
            coldMs = o.optInt("coldMs"),
            exitIp = o.optString("exitIp"),
            country = o.optString("country"),
            cc = o.optString("cc"),
            isp = o.optString("isp"),
            clean = o.optInt("clean", -1),
            cleanLabel = o.optString("cleanLabel"),
            speedTested = o.optBoolean("speedTested"),
            speedKBps = o.optDouble("speedKBps", 0.0),
            speedErr = o.optString("speedErr"),
            stage = o.optInt("stage"),
        )

        fun list(a: JSONArray?): List<Server> {
            if (a == null) return emptyList()
            return (0 until a.length()).map { from(a.getJSONObject(it)) }
        }
    }
}

data class Progress(
    val stage: String = "",
    val done: Int = 0,
    val total: Int = 0,
    val alive: Int = 0,
    val elapsed: Double = 0.0,
    val message: String = "",
    val bytes: Long = 0,
) {
    companion object {
        fun from(o: JSONObject) = Progress(
            o.optString("stage"), o.optInt("done"), o.optInt("total"), o.optInt("alive"),
            o.optDouble("elapsed", 0.0), o.optString("message"), o.optLong("bytes"),
        )
    }
}

data class SubStat(
    val links: Int, val parsed: Int, val alive: Int, val working: Int,
    val clean: Int, val medium: Int, val dirty: Int, val rate: Double,
)

data class Sub(
    val url: String,
    val name: String,
    val enabled: Boolean,
    val lastCount: Int,
    val lastError: String,
    val lastVia: String,
    val stats: SubStat?,
) {
    companion object {
        fun from(o: JSONObject): Sub {
            val s = o.optJSONObject("stats")
            return Sub(
                o.optString("url"), o.optString("name"), o.optBoolean("enabled"), o.optInt("lastCount"),
                o.optString("lastError"), o.optString("lastVia"),
                s?.let {
                    SubStat(
                        it.optInt("links"), it.optInt("parsed"), it.optInt("alive"), it.optInt("working"),
                        it.optInt("clean"), it.optInt("medium"), it.optInt("dirty"), it.optDouble("rate", 0.0),
                    )
                },
            )
        }

        fun list(a: JSONArray?): List<Sub> {
            if (a == null) return emptyList()
            return (0 until a.length()).map { from(a.getJSONObject(it)) }
        }
    }
}

data class Conn(
    val state: String = "disconnected",
    val error: String = "",
    val serverId: String = "",
    val serverName: String = "",
    val proto: String = "",
    val cc: String = "",
    val port: Int = 10809,
    val since: Long = 0,
    val latency: Int = 0,
    val coldLatency: Int = 0,
    val tunnelDns: Boolean = false,
    val up: Long = 0,
    val down: Long = 0,
    val totalUp: Long = 0,
    val totalDown: Long = 0,
    val warp: Boolean = false,
    val exitIp: String = "",
    val exitCc: String = "",
    val backups: Int = 0,
    val switches: Int = 0,
    val iranDirect: Boolean = false,
    val cleanIp: String = "",
    val note: String = "",
    val warpAvail: Boolean = false,
) {
    val connected get() = state == "connected"
    val busy get() = state == "connecting"

    companion object {
        fun from(o: JSONObject) = Conn(
            o.optString("state", "disconnected"), o.optString("error"), o.optString("serverId"),
            o.optString("serverName"), o.optString("proto"), o.optString("cc"), o.optInt("port", 10809),
            o.optLong("since"), o.optInt("latency"), o.optInt("coldLatency"), o.optBoolean("tunnelDns"),
            o.optLong("up"), o.optLong("down"), o.optLong("totalUp"), o.optLong("totalDown"),
            o.optBoolean("warp"), o.optString("exitIp"), o.optString("exitCc"), o.optInt("backups"),
            o.optInt("switches"), o.optBoolean("iranDirect"), o.optString("cleanIp"), o.optString("note"), o.optBoolean("warpAvail"),
        )
    }
}

data class SpeedProg(
    val running: Boolean = false,
    val done: Int = 0,
    val total: Int = 0,
    val ok: Int = 0,
    val bytes: Long = 0,
    val current: String = "",
) {
    companion object {
        fun from(o: JSONObject) = SpeedProg(
            o.optBoolean("running"), o.optInt("done"), o.optInt("total"), o.optInt("ok"),
            o.optLong("bytes"), o.optString("current"),
        )
    }
}

/** Settings are kept as the raw JSON from Go so unknown fields round-trip untouched. */
data class Settings(val raw: JSONObject = JSONObject()) {
    val tunnelDns get() = raw.optBoolean("tunnelDns", true)
    val maxDeep get() = raw.optInt("maxDeep", 60)
    val inFlight get() = raw.optInt("inFlight", 24)
    val tcpConcurrency get() = raw.optInt("tcpConcurrency", 128)
    val fraudCheck get() = raw.optBoolean("fraudCheck", true)
    val ipapiIsKey get() = raw.optString("ipapiIsKey")
    val proxyCheckKey get() = raw.optString("proxyCheckKey")
    val speedBytes get() = raw.optLong("speedBytes", 512L * 1024)
    val testUrl get() = raw.optString("testUrl")
    val port get() = raw.optInt("port", 10809)
    val warpChain get() = raw.optBoolean("warpChain")
    val warpFallback get() = raw.optBoolean("warpFallback", true)
    val warpEndpoint get() = raw.optString("warpEndpoint")
    val cleanIp get() = raw.optBoolean("cleanIp")
    val cleanIpList get() = raw.optString("cleanIpList")
    val cleanIpSample get() = raw.optInt("cleanIpSample", 200)
    val cleanIpUse get() = raw.optInt("cleanIpUse", 5)
    val failover get() = raw.optBoolean("failover")
    val failoverPool get() = raw.optInt("failoverPool", 5)
    val failoverCheckSec get() = raw.optInt("failoverCheckSec", 45)
    val iranDirect get() = raw.optBoolean("iranDirect")
    val tlsFragment get() = raw.optBoolean("tlsFragment")
    val directDomains get() = raw.optString("directDomains")

    fun with(block: JSONObject.() -> Unit): Settings {
        val c = JSONObject(raw.toString())
        c.block()
        return Settings(c)
    }
}

data class WarpInfo(
    val configured: Boolean = false,
    val source: String = "",
    val address: String = "",
    val createdAt: Long = 0,
) {
    companion object {
        fun from(o: JSONObject) = WarpInfo(
            o.optBoolean("configured"), o.optString("source"), o.optString("address"), o.optLong("createdAt"),
        )
    }
}

data class CleanIp(val ip: String, val ms: Int, val coldMs: Int, val colo: String)

private fun cleanList(a: JSONArray?): List<CleanIp> {
    if (a == null) return emptyList()
    return (0 until a.length()).map {
        val o = a.getJSONObject(it)
        CleanIp(o.optString("ip"), o.optInt("ms"), o.optInt("coldMs"), o.optString("colo"))
    }
}

data class CleanIps(val scannedAt: Long = 0, val tested: Int = 0, val ips: List<CleanIp> = emptyList()) {
    companion object {
        fun from(o: JSONObject) = CleanIps(o.optLong("scannedAt"), o.optInt("tested"), cleanList(o.optJSONArray("ips")))
    }
}

data class CleanScan(
    val running: Boolean = false,
    val done: Int = 0,
    val total: Int = 0,
    val ok: Int = 0,
    val bytes: Long = 0,
) {
    companion object {
        fun from(o: JSONObject) = CleanScan(
            o.optBoolean("running"), o.optInt("done"), o.optInt("total"), o.optInt("ok"), o.optLong("bytes"),
        )
    }
}

fun flagEmoji(cc: String): String {
    if (cc.length != 2) return ""
    val up = cc.uppercase()
    if (!up[0].isLetter() || !up[1].isLetter()) return ""
    val a = Character.toChars(0x1F1E6 + (up[0] - 'A'))
    val b = Character.toChars(0x1F1E6 + (up[1] - 'A'))
    return String(a) + String(b)
}

fun fmtBytes(b: Long): String = when {
    b >= 1_000_000_000 -> String.format("%.2f GB", b / 1e9)
    b >= 1_000_000 -> String.format("%.1f MB", b / 1e6)
    b >= 1_000 -> String.format("%.0f KB", b / 1e3)
    else -> "$b B"
}

fun fmtRate(bps: Long): String = when {
    bps >= 1_000_000 -> String.format("%.1f MB/s", bps / 1e6)
    bps >= 1_000 -> String.format("%.0f KB/s", bps / 1e3)
    else -> "$bps B/s"
}
