package com.xiaohe.vpn

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject
import java.util.Locale
import kotlin.math.ln
import kotlin.math.sqrt

/** Persisted history contains only actual OpenVPN probe results; it never imports API Ping/Speed. */
object NodeQualityStore {
    const val MAX_SAMPLES_PER_NODE = 30
    const val MAX_NODES = 1200
    const val MIN_SAMPLES = 3
    private const val PREFS = "vpngate-quality-history-v1"
    private const val HISTORY = "history"
    private const val FAVORITES = "favorites"
    private const val BLOCKED = "blocked"

    data class Sample(val at: Long, val success: Boolean, val handshakeMs: Int, val downloadBps: Long)
    enum class Metric { QUALITY, FEWEST_USERS, FASTEST_DOWNLOAD, LOWEST_LATENCY, UPTIME, OFFICIAL_SCORE, SUCCESS_RATE, STABILITY, LOWEST_LOAD }
    data class Filter(
        val country: String = "", val ipType: String = "", val minDownloadBps: Long = 0,
        val maxLatencyMs: Int = 0, val maxSessions: Int = -1, val minSuccessPercent: Int = -1,
        val minStabilityPercent: Int = -1,
    )
    data class Stats(val count: Int, val successCount: Int, val successPercent: Int?, val stabilityPercent: Int?, val quality: Int?)

    fun keyOf(subMode: Boolean, id: String): String = (if (subMode) "sub|" else "warp|") + id

    @Synchronized fun samples(ctx: Context, id: String, subMode: Boolean): List<Sample> = readHistory(ctx)[keyOf(subMode, id)].orEmpty()

    @Synchronized fun record(ctx: Context, id: String, sample: Sample, subMode: Boolean) {
        recordAll(ctx, subMode, listOf(id to sample))
    }

    @Synchronized fun recordAll(ctx: Context, subMode: Boolean, samples: List<Pair<String, Sample>>) {
        if (samples.isEmpty()) return
        val all = readHistory(ctx).toMutableMap()
        var changed = false
        for ((nodeId, sample) in samples) {
            val id = keyOf(subMode, nodeId)
            if (id.isBlank() || sample.at <= 0) continue
            val rows = all[id].orEmpty().toMutableList()
            if (rows.any { it.at == sample.at && it.success == sample.success && it.handshakeMs == sample.handshakeMs && it.downloadBps == sample.downloadBps }) continue
            rows.add(sample)
            all[id] = rows.sortedByDescending { it.at }.take(MAX_SAMPLES_PER_NODE)
            changed = true
        }
        if (!changed) return
        val capped = all.entries.sortedByDescending { e -> e.value.maxOfOrNull { it.at } ?: 0L }.take(MAX_NODES).associate { it.key to it.value }
        writeHistory(ctx, capped)
    }

    @Synchronized fun isFavorite(ctx: Context, id: String): Boolean = id in readSet(ctx, FAVORITES)
    @Synchronized fun isBlocked(ctx: Context, id: String): Boolean = id in readSet(ctx, BLOCKED)
    @Synchronized fun toggleFavorite(ctx: Context, id: String): Boolean = toggle(ctx, FAVORITES, id)
    @Synchronized fun toggleBlocked(ctx: Context, id: String): Boolean = toggle(ctx, BLOCKED, id)

    fun stats(node: VpnGateNode, history: List<Sample>): Stats {
        val samples = history.sortedByDescending { it.at }.take(MAX_SAMPLES_PER_NODE)
        val success = samples.count { it.success }
        val rate = if (samples.size >= MIN_SAMPLES) (100.0 * success / samples.size).toInt() else null
        val good = samples.filter { it.success && it.handshakeMs > 0 }
        val speeds = samples.filter { it.success && it.downloadBps > 0 }.map { it.downloadBps.toDouble() }
        val stability = if (samples.size >= MIN_SAMPLES && good.size >= MIN_SAMPLES && speeds.size >= MIN_SAMPLES) {
            val latencyCv = coefficientOfVariation(good.map { it.handshakeMs.toDouble() })
            val speedCv = coefficientOfVariation(speeds)
            (100.0 * (1.0 - ((latencyCv + speedCv) / 2.0).coerceIn(0.0, 1.0))).toInt()
        } else null
        // VPNGate exposes current sessions and cumulative totalUsers, but no concurrency capacity.
        // Therefore an online-load score cannot be computed, and the 10% load component is missing.
        val loadScore: Double? = null
        val quality = if (rate != null && stability != null && good.size >= MIN_SAMPLES && speeds.size >= MIN_SAMPLES && loadScore != null) {
            val speedScore = (100.0 * (ln((speeds.average() / 1024.0).coerceAtLeast(1.0)) / ln(10240.0))).coerceIn(0.0, 100.0)
            val latencyScore = (100.0 * (1.0 - (good.map { it.handshakeMs }.average() / 30_000.0).coerceIn(0.0, 1.0)))
            val officialScore = (100.0 * (ln(node.officialScore.coerceAtLeast(0) + 1.0) / ln(100_000_001.0)).coerceIn(0.0, 1.0))
            (rate * .25 + stability * .20 + speedScore * .20 + latencyScore * .20 + loadScore * .10 + officialScore * .05).toInt()
        } else null
        return Stats(samples.size, success, rate, stability, quality)
    }

    /** Stability is explicitly based on repeated measured handshake-latency and download-speed variation. */
    private fun coefficientOfVariation(values: List<Double>): Double {
        if (values.size < MIN_SAMPLES) return 1.0
        val avg = values.average()
        if (avg <= 0.0) return 1.0
        val sd = sqrt(values.sumOf { (it - avg) * (it - avg) } / values.size)
        return sd / avg
    }

    fun filter(nodes: List<VpnGateNode>, histories: Map<String, List<Sample>>, filter: Filter): List<VpnGateNode> = nodes.filter { n ->
        if (filter.country.isNotBlank() && !n.cc.equals(filter.country, true)) return@filter false
        if (filter.ipType.isNotBlank() && !n.cls.equals(filter.ipType, true)) return@filter false
        if (filter.minDownloadBps > 0 && (histories[n.id].orEmpty().filter { it.success }.maxOfOrNull { it.downloadBps } ?: 0L) < filter.minDownloadBps) return@filter false
        if (filter.maxLatencyMs > 0 && (histories[n.id].orEmpty().filter { it.success && it.handshakeMs > 0 }.minOfOrNull { it.handshakeMs } ?: Int.MAX_VALUE) > filter.maxLatencyMs) return@filter false
        if (filter.maxSessions >= 0 && n.sessions > filter.maxSessions) return@filter false
        val stats = stats(n, histories[n.id].orEmpty())
        if (filter.minSuccessPercent >= 0 && (stats.successPercent ?: -1) < filter.minSuccessPercent) return@filter false
        if (filter.minStabilityPercent >= 0 && (stats.stabilityPercent ?: -1) < filter.minStabilityPercent) return@filter false
        true
    }

    fun rank(nodes: List<VpnGateNode>, histories: Map<String, List<Sample>>, metric: Metric): List<VpnGateNode> {
        // Only include nodes with an actual value for this metric. In particular, zero/default
        // values must not turn untested download or latency into the bottom of a ranking.
        val eligible = nodes.filter { node ->
            val samples = histories[node.id].orEmpty()
            when (metric) {
                Metric.QUALITY -> stats(node, samples).quality != null
                Metric.FEWEST_USERS -> node.sessions >= 0
                Metric.FASTEST_DOWNLOAD -> samples.any { it.success && it.downloadBps > 0 }
                Metric.LOWEST_LATENCY -> samples.any { it.success && it.handshakeMs > 0 }
                Metric.UPTIME -> node.officialUptimeSeconds > 0
                Metric.OFFICIAL_SCORE -> node.officialScore > 0
                Metric.SUCCESS_RATE -> stats(node, samples).successPercent != null
                Metric.STABILITY -> stats(node, samples).stabilityPercent != null
                // VPNGate gives current sessions but no concurrency capacity.
                Metric.LOWEST_LOAD -> false
            }
        }
        if (eligible.isEmpty()) return emptyList()
        val comparator = when (metric) {
            Metric.QUALITY -> compareByDescending<VpnGateNode> { stats(it, histories[it.id].orEmpty()).quality ?: -1 }
            Metric.FEWEST_USERS -> compareBy<VpnGateNode> { it.sessions }
            Metric.FASTEST_DOWNLOAD -> compareByDescending<VpnGateNode> { histories[it.id].orEmpty().filter { s -> s.success && s.downloadBps > 0 }.maxOfOrNull { s -> s.downloadBps } ?: 0L }
            Metric.LOWEST_LATENCY -> compareBy<VpnGateNode> { histories[it.id].orEmpty().filter { s -> s.success && s.handshakeMs > 0 }.minOfOrNull { s -> s.handshakeMs } ?: Int.MAX_VALUE }
            Metric.UPTIME -> compareByDescending<VpnGateNode> { it.officialUptimeSeconds }
            Metric.OFFICIAL_SCORE -> compareByDescending<VpnGateNode> { it.officialScore }
            Metric.SUCCESS_RATE -> compareByDescending<VpnGateNode> { stats(it, histories[it.id].orEmpty()).successPercent ?: -1 }
            Metric.STABILITY -> compareByDescending<VpnGateNode> { stats(it, histories[it.id].orEmpty()).stabilityPercent ?: -1 }
            Metric.LOWEST_LOAD -> error("Handled above: online load is unavailable without node capacity")
        }
        return eligible.sortedWith(comparator.thenBy { it.id })
    }

    fun export(nodes: List<VpnGateNode>, histories: Map<String, List<Sample>>, format: String): String = when (format.lowercase(Locale.ROOT)) {
        "csv" -> buildString {
            appendLine("id,ip,port,country,ip_type,sessions,total_users,total_traffic,official_score,official_uptime_seconds,ip_api_evidence,ip_api_as,ip_api_isp,ip_api_hosting,ip_api_proxy,ip_api_mobile,ipwho_evidence,ipwho_asn,ipwho_isp,ipwho_type,ipwho_hosting,ipwho_vpn,ipwho_proxy,ipwho_tor,measured_samples,success_rate_percent,stability_percent,measured_handshake_ms,measured_download_bps,history_samples,packet_loss")
            nodes.forEach { n ->
                val h = histories[n.id].orEmpty()
                val st = stats(n, h)
                val ms = h.filter { it.success && it.handshakeMs > 0 }.map { it.handshakeMs }.average().takeIf { it.isFinite() }?.toInt()?.toString().orEmpty()
                val bps = h.filter { it.success && it.downloadBps > 0 }.map { it.downloadBps }.average().takeIf { it.isFinite() }?.toLong()?.toString().orEmpty()
                val samplesJson = JSONArray().also { a -> h.forEach { x -> a.put(JSONObject().put("at", x.at).put("success", x.success).put("handshakeMs", x.handshakeMs).put("downloadBps", x.downloadBps)) } }.toString()
                appendLine(listOf(n.id,n.ip,n.port.toString(),n.cc,n.cls,n.sessions.toString(),n.totalUsers.toString(),n.totalTraffic.toString(),n.officialScore.toString(),n.officialUptimeSeconds.toString(),n.ipApiSeen.toString(),n.ipApiAs,n.ipApiIsp,n.ipApiHosting.toString(),n.ipApiProxy.toString(),n.ipApiMobile.toString(),n.ipWhoSeen.toString(),n.ipWhoAsn.toString(),n.ipWhoIsp,n.ipWhoType,n.ipWhoHosting.toString(),n.ipWhoVpn.toString(),n.ipWhoProxy.toString(),n.ipWhoTor.toString(),st.count.toString(),st.successPercent?.toString().orEmpty(),st.stabilityPercent?.toString().orEmpty(),ms,bps,samplesJson,"unknown").joinToString(",") { csv(it) })
            }
        }
        "txt" -> nodes.joinToString("\n") { n ->
            "${n.id}\t${n.ip}:${n.port}\t${n.cc}\t官方 Score=${n.officialScore} uptime=${n.officialUptimeSeconds}s sessions=${n.sessions}" +
                histories[n.id].orEmpty().sortedBy { it.at }.joinToString(separator = "", prefix = "") { s -> "\n  ${s.at}\t${if (s.success) "success" else "failure"}\thandshakeMs=${s.handshakeMs}\tdownloadBps=${s.downloadBps}" } +
                "\n  packet-loss=unknown"
        }
        else -> JSONArray().also { arr -> nodes.forEach { n ->
            val s = stats(n, histories[n.id].orEmpty())
            arr.put(JSONObject().put("id", n.id).put("ip", n.ip).put("port", n.port).put("country", n.cc).put("ipType", n.cls)
                .put("sessions", n.sessions).put("totalUsers", n.totalUsers).put("officialScore", n.officialScore)
                .put("totalTraffic", n.totalTraffic).put("officialUptimeSeconds", n.officialUptimeSeconds).put("samples", s.count)
                .put("ipApiSeen", n.ipApiSeen).put("ipWhoSeen", n.ipWhoSeen).put("ipApiVerdict", n.ipApiVerdict)
                .put("ipWhoVerdict", n.ipWhoVerdict).put("classEvidence", n.classEvidence)
                .put("ipApiAs", n.ipApiAs).put("ipApiIsp", n.ipApiIsp).put("ipApiHosting", n.ipApiHosting).put("ipApiProxy", n.ipApiProxy)
                .put("ipApiMobile", n.ipApiMobile)
                .put("ipWhoAsn", n.ipWhoAsn).put("ipWhoIsp", n.ipWhoIsp).put("ipWhoType", n.ipWhoType)
                .put("ipWhoHosting", n.ipWhoHosting).put("ipWhoVpn", n.ipWhoVpn).put("ipWhoProxy", n.ipWhoProxy).put("ipWhoTor", n.ipWhoTor)
                .put("successRatePercent", s.successPercent ?: JSONObject.NULL).put("stabilityPercent", s.stabilityPercent ?: JSONObject.NULL)
                .put("packetLoss", JSONObject.NULL).put("packetLossStatus", "unknown")
                .put("history", JSONArray().also { h -> histories[n.id].orEmpty().forEach { x -> h.put(JSONObject().put("at", x.at).put("success", x.success).put("handshakeMs", x.handshakeMs).put("downloadBps", x.downloadBps)) } }))
        } }.toString(2)
    }

    private fun csv(value: String): String = "\"${value.replace("\"", "\"\"")}\""
    private fun readSet(ctx: Context, key: String): Set<String> = runCatching { ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getStringSet(key, emptySet())?.toSet().orEmpty() }.getOrDefault(emptySet())
    private fun toggle(ctx: Context, key: String, id: String): Boolean {
        if (id.isBlank()) return false
        val values = readSet(ctx, key).toMutableSet()
        val enabled = if (id in values) { values.remove(id); false } else { values.add(id); true }
        runCatching { ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putStringSet(key, values).apply() }
        return enabled
    }
    private fun readHistory(ctx: Context): Map<String, List<Sample>> = runCatching {
        val raw = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(HISTORY, "{}") ?: "{}"
        val root = JSONObject(raw)
        buildMap {
            val keys = root.keys()
            while (keys.hasNext()) {
                val id = keys.next()
                val a = root.optJSONArray(id) ?: continue
                val rows = ArrayList<Sample>()
                for (i in 0 until a.length()) {
                    val o = a.optJSONObject(i) ?: continue
                    val at = o.optLong("at", 0L)
                    if (at > 0) rows.add(Sample(at, o.optBoolean("success"), o.optInt("handshakeMs").coerceAtLeast(0), o.optLong("downloadBps").coerceAtLeast(0)))
                }
                if (rows.isNotEmpty()) put(id, rows.sortedByDescending { it.at }.take(MAX_SAMPLES_PER_NODE))
            }
        }
    }.getOrDefault(emptyMap())
    private fun writeHistory(ctx: Context, history: Map<String, List<Sample>>) {
        runCatching {
            val root = JSONObject()
            history.forEach { (id, rows) -> root.put(id, JSONArray().also { a -> rows.take(MAX_SAMPLES_PER_NODE).forEach { s -> a.put(JSONObject().put("at", s.at).put("success", s.success).put("handshakeMs", s.handshakeMs).put("downloadBps", s.downloadBps)) } }) }
            ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(HISTORY, root.toString()).apply()
        }
    }
}
