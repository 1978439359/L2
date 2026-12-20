package com.xiaohe.vpn

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.InetSocketAddress
import java.net.Proxy
import java.net.URL
import java.net.URLEncoder

/**
 * L：免费多源 IP 检测（交叉验证）。
 *
 * 规则（用户要求）：
 *  - 多个来源各自给证据，**没有任何一个来源能单独定论**（类型/风险都要 ≥2 个来源一致才下结论）；
 *  - 超时、限流、无数据 = 「未知」，**未知直接跳过，不计入分母、不算不干净**；
 *  - IPQualityScore / MaxMind / Scamalytics / IPinfo / proxycheck / ipapi.is / AbuseIPDB 只在填了 Key
 *    （proxycheck、ipapi.is 无 Key 也会尝试少量免费查询）时参与，只作附加证据。
 *
 * 免费来源（2026-12-20 用 curl 实测过真实端点，均无需 Key）：
 *  - IPLogs       https://iplogs.com/v1/check/{ip}            （verdict/score、vpn/proxy/tor/relay/hosting、ip_info.type）
 *  - ipnet.coffee https://ipnet.coffee/api/v1/ip/{ip}          （type、flags、DNSBL 黑名单、纯净度 score）
 *  - ipto         https://ipto.to/v1/ip/{ip}                   （is_residential/mobile/datacenter、vpn/proxy/tor/abuser）
 *  - IP2Location  https://api.ip2location.io/?ip={ip}          （无 Key 1000 次/天：is_proxy、AS）
 *  - ip-api       http://ip-api.com/json/{ip}?fields=…         （mobile/proxy/hosting，免费版只有 HTTP）
 *  - ipwho.is     https://ipwho.is/{ip}                        （国家/ISP/ASN，交叉核对归属）
 *  「IPSpot」是一个 Python 库（openscilab/ipspot），本身不提供 HTTP 端点，已从来源中去掉。
 */
object IpCheck {

    enum class St { OK, UNKNOWN }

    data class Src(
        val name: String,
        val optional: Boolean,
        val status: St,
        val note: String = "",
        /** residential / mobile / business / datacenter；null = 该源没给类型 */
        val type: String? = null,
        val vpn: Boolean? = null,
        val proxy: Boolean? = null,
        val tor: Boolean? = null,
        val resProxy: Boolean? = null,
        val blacklist: Boolean? = null,
        /** 0–100，越高越干净；null = 没给 */
        val purity: Int? = null,
        /** 0–100 滥用置信度（AbuseIPDB）；null = 没给 */
        val abuse: Int? = null,
        val country: String = "",
        val isp: String = "",
        val asn: String = "",
    )

    data class Verdict(
        val label: String,
        /** yes / no / hint / unknown */
        val level: String,
        val detail: String,
    )

    data class Report(
        val ip: String,
        val target: String,
        val sources: List<Src>,
        val residential: Verdict,
        val type: Verdict,
        val purity: Verdict,
        val risks: List<Verdict>,
        val geo: String,
        val at: Long = System.currentTimeMillis(),
    )

    private const val UA = "Mozilla/5.0 (Linux; Android 14) L-ipcheck/1.0"
    private const val TIMEOUT_MS = 10_000

    // ------------------------------------------------------------------ HTTP

    private class HttpRes(val code: Int, val body: String)

    private fun http(url: String, proxy: Proxy?, headers: Map<String, String> = emptyMap()): HttpRes {
        val c = (if (proxy != null) URL(url).openConnection(proxy) else URL(url).openConnection()) as HttpURLConnection
        c.connectTimeout = TIMEOUT_MS
        c.readTimeout = TIMEOUT_MS + 4000
        c.setRequestProperty("User-Agent", UA)
        c.setRequestProperty("Accept", "application/json")
        headers.forEach { (k, v) -> c.setRequestProperty(k, v) }
        return try {
            val code = c.responseCode
            val stream = if (code in 200..299) c.inputStream else c.errorStream
            val body = stream?.bufferedReader()?.use { it.readText() }.orEmpty()
            HttpRes(code, body)
        } finally {
            c.disconnect()
        }
    }

    private fun json(url: String, proxy: Proxy?, headers: Map<String, String> = emptyMap()): JSONObject {
        val r = http(url, proxy, headers)
        if (r.code == 429) throw IllegalStateException("限流 (429)")
        if (r.code !in 200..299) throw IllegalStateException("HTTP ${r.code}")
        return JSONObject(r.body)
    }

    private fun enc(s: String) = URLEncoder.encode(s, "UTF-8")

    private fun JSONObject.bool(k: String): Boolean? = if (has(k) && !isNull(k)) optBoolean(k) else null
    private fun JSONObject.intOrNull(k: String): Int? = if (has(k) && !isNull(k)) optDouble(k).takeIf { !it.isNaN() }?.toInt() else null

    private fun normType(raw: String?): String? {
        val t = raw?.lowercase()?.trim().orEmpty()
        return when {
            t.isEmpty() -> null
            t.contains("resid") || t == "isp" || t.contains("fixed line") || t.contains("broadband") -> "residential"
            t.contains("mobile") || t.contains("cellular") || t.contains("wireless") -> "mobile"
            t.contains("hosting") || t.contains("data center") || t.contains("datacenter") || t.contains("dch") ||
                t.contains("cdn") || t.contains("transit") || t.contains("content delivery") -> "datacenter"
            t.contains("business") || t.contains("corporate") || t.contains("commercial") || t.contains("education") ||
                t.contains("government") || t.contains("organization") || t.contains("university") -> "business"
            else -> null
        }
    }

    // --------------------------------------------------------------- sources

    private fun srcIplogs(ip: String, p: Proxy?): Src {
        val o = json("https://iplogs.com/v1/check/${enc(ip)}", p)
        val info = o.optJSONObject("ip_info") ?: JSONObject()
        val signals = o.optJSONArray("signals")
        var resProxy: Boolean? = false
        if (signals != null) for (i in 0 until signals.length()) {
            val sg = signals.optJSONObject(i) ?: continue
            if (sg.optBoolean("matched") && sg.optString("type").contains("residential_proxy")) resProxy = true
        }
        val score = o.optDouble("score", Double.NaN)
        return Src(
            "IPLogs", false, St.OK,
            note = "verdict=${o.optString("verdict")}",
            type = normType(info.optString("type")),
            vpn = o.bool("is_vpn"), proxy = o.bool("is_proxy").let { a -> if (o.optBoolean("is_relay")) true else a },
            tor = o.bool("is_tor"), resProxy = resProxy,
            purity = if (score.isNaN()) null else (100 - (score * 100).toInt()).coerceIn(0, 100),
            country = info.optString("country_code"), isp = info.optString("isp").ifBlank { info.optString("org") },
            asn = info.optString("asn"),
        )
    }

    private fun srcIpnet(ip: String, p: Proxy?): Src {
        val o = json("https://ipnet.coffee/api/v1/ip/${enc(ip)}", p)
        val f = o.optJSONObject("flags") ?: JSONObject()
        val bl = o.optJSONObject("blacklist")
        val net = o.optJSONObject("network") ?: JSONObject()
        val loc = o.optJSONObject("location") ?: JSONObject()
        val type = normType(o.optString("type")) ?: when {
            f.optBoolean("datacenter") -> "datacenter"
            f.optBoolean("mobile") -> "mobile"
            else -> null
        }
        return Src(
            "ipnet.coffee", false, St.OK,
            type = type, vpn = f.bool("vpn"), proxy = f.bool("proxy"), tor = f.bool("tor"),
            blacklist = bl?.let { if (it.optInt("checked", 0) > 0) it.optInt("listed", 0) > 0 else null },
            purity = o.intOrNull("score"),
            country = loc.optString("country_code"), isp = net.optString("isp"), asn = net.optString("asn"),
            note = bl?.let { "DNSBL ${it.optInt("listed")}/${it.optInt("checked")}" }.orEmpty(),
        )
    }

    private fun srcIpto(ip: String, p: Proxy?): Src {
        val o = json("https://ipto.to/v1/ip/${enc(ip)}", p)
        val type = when {
            o.optBoolean("is_datacenter") -> "datacenter"
            o.optBoolean("is_mobile") -> "mobile"
            o.optBoolean("is_residential") -> "residential"
            else -> normType(o.optString("asn_type"))
        }
        return Src(
            "ipto", false, St.OK,
            type = type, vpn = o.bool("is_vpn"), proxy = o.bool("is_proxy"), tor = o.bool("is_tor"),
            blacklist = o.bool("is_abuser"),
            country = o.optString("country_code"), isp = o.optString("asn_org"), asn = "AS" + o.optString("asn"),
        )
    }

    private fun srcIp2location(ip: String, p: Proxy?): Src {
        val o = json("https://api.ip2location.io/?ip=${enc(ip)}", p)
        if (o.has("error")) throw IllegalStateException(o.optJSONObject("error")?.optString("error_message") ?: "error")
        return Src(
            "IP2Location", false, St.OK,
            proxy = o.bool("is_proxy"),
            country = o.optString("country_code"), isp = o.optString("as"), asn = "AS" + o.optString("asn"),
        )
    }

    private fun srcIpApi(ip: String, p: Proxy?): Src {
        val o = json("http://ip-api.com/json/${enc(ip)}?fields=status,message,countryCode,isp,org,as,mobile,proxy,hosting,query", p)
        if (o.optString("status") != "success") throw IllegalStateException(o.optString("message", "fail"))
        // ip-api 只给 hosting/mobile 两个布尔：hosting=false 不等于住宅，所以不判住宅（避免单源定论）。
        val type = when {
            o.optBoolean("hosting") -> "datacenter"
            o.optBoolean("mobile") -> "mobile"
            else -> null
        }
        return Src(
            "ip-api", false, St.OK, type = type, proxy = o.bool("proxy"),
            country = o.optString("countryCode"), isp = o.optString("isp"), asn = o.optString("as").substringBefore(' '),
        )
    }

    private fun srcIpwho(ip: String, p: Proxy?): Src {
        val o = json("https://ipwho.is/${enc(ip)}", p)
        if (!o.optBoolean("success", false)) throw IllegalStateException(o.optString("message", "fail"))
        val c = o.optJSONObject("connection") ?: JSONObject()
        return Src(
            "ipwho.is", false, St.OK,
            country = o.optString("country_code"), isp = c.optString("isp").ifBlank { c.optString("org") },
            asn = c.optInt("asn").let { if (it > 0) "AS$it" else "" },
            note = tr("zh", "仅归属/运营商交叉核对", ""),
        )
    }

    private fun srcProxycheck(ip: String, p: Proxy?, key: String): Src {
        val k = if (key.isNotBlank()) "&key=${enc(key)}" else ""
        val o = json("https://proxycheck.io/v2/${enc(ip)}?vpn=3&asn=1&risk=1$k", p)
        if (o.optString("status") == "denied" || o.optString("status") == "error") throw IllegalStateException(o.optString("message").take(60))
        val d = o.optJSONObject(ip) ?: throw IllegalStateException("无数据")
        val t = d.optString("type")
        val isProxy = d.optString("proxy") == "yes"
        val isVpn = d.optString("vpn") == "yes" || t.equals("VPN", true)
        return Src(
            "proxycheck.io", true, St.OK,
            type = normType(t.takeIf { it.equals("Residential", true) || it.equals("Business", true) || it.equals("Hosting", true) || it.equals("Wireless", true) }),
            proxy = isProxy, vpn = isVpn, tor = t.equals("TOR", true),
            resProxy = if (isProxy && t.equals("Residential", true)) true else null,
            purity = d.intOrNull("risk")?.let { 100 - it.coerceIn(0, 100) },
            country = d.optString("isocode"), isp = d.optString("provider"), asn = d.optString("asn"),
        )
    }

    private fun srcIpapiIs(ip: String, p: Proxy?, key: String): Src {
        val k = if (key.isNotBlank()) "&key=${enc(key)}" else ""
        val o = json("https://api.ipapi.is/?q=${enc(ip)}$k", p)
        if (o.has("error")) throw IllegalStateException(o.optString("error").take(60))
        val company = o.optJSONObject("company")
        val asn = o.optJSONObject("asn")
        val type = when {
            o.optBoolean("is_datacenter") -> "datacenter"
            o.optBoolean("is_mobile") -> "mobile"
            else -> normType(company?.optString("type")) ?: normType(asn?.optString("type"))
        }
        return Src(
            "ipapi.is", true, St.OK, type = type,
            vpn = o.bool("is_vpn"), proxy = o.bool("is_proxy"), tor = o.bool("is_tor"), blacklist = o.bool("is_abuser"),
            country = o.optJSONObject("location")?.optString("country_code").orEmpty(),
            isp = company?.optString("name").orEmpty(), asn = asn?.optInt("asn")?.let { "AS$it" }.orEmpty(),
        )
    }

    private fun srcAbuse(ip: String, p: Proxy?, key: String): Src {
        val o = json("https://api.abuseipdb.com/api/v2/check?ipAddress=${enc(ip)}&maxAgeInDays=90", p, mapOf("Key" to key))
        val d = o.optJSONObject("data") ?: throw IllegalStateException("无数据")
        val score = d.intOrNull("abuseConfidenceScore")
        return Src(
            "AbuseIPDB", true, St.OK,
            type = normType(d.optString("usageType")),
            tor = d.bool("isTor"),
            blacklist = score?.let { it >= 25 },
            abuse = score,
            purity = score?.let { 100 - it },
            note = "90 天举报 ${d.optInt("totalReports")} 次",
            country = d.optString("countryCode"), isp = d.optString("isp"),
        )
    }

    private fun srcIpqs(ip: String, p: Proxy?, key: String): Src {
        val o = json("https://ipqualityscore.com/api/json/ip/${enc(key)}/${enc(ip)}?strictness=0", p)
        if (!o.optBoolean("success", false)) throw IllegalStateException(o.optString("message").take(60))
        val fraud = o.intOrNull("fraud_score")
        return Src(
            "IPQualityScore", true, St.OK,
            type = normType(o.optString("connection_type")),
            vpn = o.bool("vpn"), proxy = o.bool("proxy"), tor = o.bool("tor"),
            blacklist = o.bool("recent_abuse"), purity = fraud?.let { 100 - it },
            country = o.optString("country_code"), isp = o.optString("ISP"), asn = o.optString("ASN").let { if (it.isNotBlank()) "AS$it" else "" },
        )
    }

    private fun srcMaxmind(ip: String, p: Proxy?, acct: String, lic: String): Src {
        val auth = android.util.Base64.encodeToString("$acct:$lic".toByteArray(), android.util.Base64.NO_WRAP)
        val o = json("https://geoip.maxmind.com/geoip/v2.1/insights/${enc(ip)}", p, mapOf("Authorization" to "Basic $auth"))
        val t = o.optJSONObject("traits") ?: JSONObject()
        return Src(
            "MaxMind", true, St.OK,
            type = normType(t.optString("user_type")),
            vpn = t.bool("is_anonymous_vpn"), proxy = t.bool("is_public_proxy") ?: t.bool("is_anonymous_proxy"),
            tor = t.bool("is_tor_exit_node"), resProxy = t.bool("is_residential_proxy"),
            country = o.optJSONObject("country")?.optString("iso_code").orEmpty(), isp = t.optString("isp"),
            asn = t.optInt("autonomous_system_number").let { if (it > 0) "AS$it" else "" },
        )
    }

    private fun srcScamalytics(ip: String, p: Proxy?, user: String, key: String): Src {
        val o = json("https://api11.scamalytics.com/v3/${enc(user)}/?key=${enc(key)}&ip=${enc(ip)}", p)
        val s = o.optJSONObject("scamalytics") ?: o
        if (s.optString("status").let { it.isNotEmpty() && it != "ok" }) throw IllegalStateException(s.optString("error", s.optString("status")).take(60))
        val score = s.intOrNull("scamalytics_score") ?: s.intOrNull("score")
        val px = s.optJSONObject("scamalytics_proxy")
        return Src(
            "Scamalytics", true, St.OK,
            vpn = px?.bool("is_vpn"),
            purity = score?.let { 100 - it.coerceIn(0, 100) },
            note = s.optString("scamalytics_risk").ifBlank { s.optString("risk") },
        )
    }

    private fun srcIpinfo(ip: String, p: Proxy?, token: String): Src {
        val o = json("https://ipinfo.io/${enc(ip)}/json?token=${enc(token)}", p)
        val pr = o.optJSONObject("privacy")
        val asnObj = o.optJSONObject("asn")
        return Src(
            "IPinfo", true, St.OK,
            type = normType(asnObj?.optString("type")) ?: normType(o.optJSONObject("company")?.optString("type")),
            vpn = pr?.bool("vpn"), proxy = pr?.bool("proxy"), tor = pr?.bool("tor"),
            country = o.optString("country"), isp = o.optString("org"),
        )
    }

    // ------------------------------------------------------------ orchestration

    /** 当前出口 IP（经与正常流量相同的路径）。 */
    fun myIp(p: Proxy?): String {
        val r = http("https://1.1.1.1/cdn-cgi/trace", p)
        val ip = r.body.lineSequence().firstOrNull { it.startsWith("ip=") }?.substringAfter("ip=")?.trim().orEmpty()
        if (ip.isNotEmpty()) return ip
        return json("https://ipwho.is/", p).optString("ip")
    }

    fun proxyFor(s: AppSettings, socks: String): Proxy? {
        if (!s.isProxyMode) return null
        val addr = socks.ifBlank { s.proxyListenAddr() }.replace("0.0.0.0", "127.0.0.1")
        val host = addr.substringBeforeLast(':')
        val port = addr.substringAfterLast(':').toIntOrNull() ?: return null
        return Proxy(Proxy.Type.SOCKS, InetSocketAddress.createUnresolved(host, port))
    }

    suspend fun check(ip: String, target: String, s: AppSettings, p: Proxy?): Report = withContext(Dispatchers.IO) {
        val tasks = ArrayList<Pair<String, Pair<Boolean, () -> Src>>>()
        fun add(name: String, opt: Boolean, f: () -> Src) { tasks.add(name to (opt to f)) }
        add("IPLogs", false) { srcIplogs(ip, p) }
        add("ipnet.coffee", false) { srcIpnet(ip, p) }
        add("ipto", false) { srcIpto(ip, p) }
        add("IP2Location", false) { srcIp2location(ip, p) }
        add("ip-api", false) { srcIpApi(ip, p) }
        add("ipwho.is", false) { srcIpwho(ip, p) }
        add("proxycheck.io", true) { srcProxycheck(ip, p, s.keyProxycheck) }
        add("ipapi.is", true) { srcIpapiIs(ip, p, s.keyIpapiIs) }
        if (s.keyAbuseIpdb.isNotBlank()) add("AbuseIPDB", true) { srcAbuse(ip, p, s.keyAbuseIpdb) }
        if (s.keyIpqs.isNotBlank()) add("IPQualityScore", true) { srcIpqs(ip, p, s.keyIpqs) }
        if (s.keyMaxmindAccount.isNotBlank() && s.keyMaxmindLicense.isNotBlank()) add("MaxMind", true) { srcMaxmind(ip, p, s.keyMaxmindAccount, s.keyMaxmindLicense) }
        if (s.keyScamalyticsUser.isNotBlank() && s.keyScamalyticsKey.isNotBlank()) add("Scamalytics", true) { srcScamalytics(ip, p, s.keyScamalyticsUser, s.keyScamalyticsKey) }
        if (s.keyIpinfo.isNotBlank()) add("IPinfo", true) { srcIpinfo(ip, p, s.keyIpinfo) }

        val results = coroutineScope {
            tasks.map { (name, of) ->
                async(Dispatchers.IO) {
                    val (opt, f) = of
                    withTimeoutOrNull(16_000L) {
                        runCatching { f() }.getOrElse { Src(name, opt, St.UNKNOWN, note = (it.message ?: it.javaClass.simpleName).take(80)) }
                    } ?: Src(name, opt, St.UNKNOWN, note = "超时")
                }
            }.awaitAll()
        }
        aggregate(ip, target, results)
    }

    private fun aggregate(ip: String, target: String, src: List<Src>): Report {
        val ok = src.filter { it.status == St.OK }
        // 类型：只统计给了类型的来源；未知不进分母。
        val typed = ok.mapNotNull { s -> s.type?.let { s.name to it } }
        val counts = typed.groupingBy { it.second }.eachCount()
        val top = counts.maxByOrNull { it.value }
        val typeZh = mapOf("residential" to "住宅", "mobile" to "移动", "business" to "商业", "datacenter" to "机房")
        val typeVerdict = when {
            typed.isEmpty() -> Verdict("类型", "unknown", "没有来源给出类型（全部未知，已跳过）")
            typed.size < 2 -> Verdict("类型", "hint", "仅 ${typed[0].first} 认为是${typeZh[typed[0].second]}（单一来源不定论）")
            top != null && top.value * 2 > typed.size && top.value >= 2 ->
                Verdict("类型", "yes", "${typeZh[top.key]}（${top.value}/${typed.size} 个来源一致）")
            else -> Verdict("类型", "hint", "来源分歧：" + counts.entries.joinToString("，") { "${typeZh[it.key]} ${it.value}" })
        }
        val resLike = typed.count { it.second == "residential" || it.second == "mobile" }
        val resProxyHits = ok.count { it.resProxy == true }
        val resVerdict = when {
            typed.isEmpty() -> Verdict("家宽可信度", "unknown", "未知（没有来源给出类型）")
            typed.size < 2 -> Verdict("家宽可信度", "hint", "证据不足：只有 1 个来源给出类型")
            resLike * 3 >= typed.size * 2 && resLike >= 2 && resProxyHits < 2 ->
                Verdict("家宽可信度", "yes", "高：$resLike/${typed.size} 个来源认定住宅/移动" +
                    if (resProxyHits == 1) "（1 个来源提示住宅代理，未达成共识）" else "")
            resLike * 2 > typed.size ->
                Verdict("家宽可信度", "hint", "中：$resLike/${typed.size} 个来源认定住宅/移动" +
                    if (resProxyHits >= 2) "，但 $resProxyHits 个来源标为住宅代理" else "")
            else -> Verdict("家宽可信度", "no", "低：仅 $resLike/${typed.size} 个来源认定住宅/移动")
        }
        val purities = ok.mapNotNull { s -> s.purity?.let { s.name to it } }
        val purityVerdict = if (purities.isEmpty()) {
            Verdict("纯净度", "unknown", "未知（没有来源给分，已跳过）")
        } else {
            val avg = purities.sumOf { it.second } / purities.size
            Verdict(
                "纯净度", if (purities.size >= 2) (if (avg >= 70) "yes" else if (avg >= 40) "hint" else "no") else "hint",
                "≈ $avg/100（${purities.size} 个来源平均：" + purities.joinToString("、") { "${it.first} ${it.second}" } + "）",
            )
        }
        fun risk(label: String, pick: (Src) -> Boolean?): Verdict {
            val known = ok.mapNotNull { s -> pick(s)?.let { s.name to it } }
            val hits = known.filter { it.second }.map { it.first }
            return when {
                known.isEmpty() -> Verdict(label, "unknown", "未知（无来源数据）")
                hits.size >= 2 -> Verdict(label, "yes", "命中：${hits.size}/${known.size}（${hits.joinToString("、")}）")
                hits.size == 1 -> Verdict(label, "hint", "单源提示：${hits[0]}（1/${known.size}，不定论）")
                else -> Verdict(label, "no", "未命中（0/${known.size}）")
            }
        }
        val risks = listOf(
            risk("VPN") { it.vpn },
            risk("代理") { it.proxy },
            risk("Tor") { it.tor },
            risk("住宅代理") { it.resProxy },
            risk("黑名单/滥用") { s -> s.blacklist ?: s.abuse?.let { it >= 25 } },
        )
        val cc = ok.map { it.country.uppercase() }.filter { it.length == 2 }.groupingBy { it }.eachCount().maxByOrNull { it.value }
        val isp = ok.map { it.isp }.filter { it.isNotBlank() }.groupingBy { it }.eachCount().maxByOrNull { it.value }?.key.orEmpty()
        val asn = ok.map { it.asn }.filter { it.startsWith("AS") && it.length > 2 }.groupingBy { it }.eachCount().maxByOrNull { it.value }?.key.orEmpty()
        val geo = listOfNotNull(
            cc?.let { "${flagEmoji(it.key)} ${it.key}（${it.value} 源）" },
            asn.ifBlank { null }, isp.ifBlank { null },
        ).joinToString(" · ")
        return Report(ip, target, src, resVerdict, typeVerdict, purityVerdict, risks, geo)
    }
}
