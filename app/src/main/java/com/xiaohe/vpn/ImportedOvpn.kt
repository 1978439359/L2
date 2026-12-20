package com.xiaohe.vpn

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

/**
 * L：用户手动导入的 OpenVPN `.ovpn` 配置（SAF 多选导入）。
 *
 * 存放：`filesDir/ovpn-import/<id>.ovpn` + `index.json`（id / 名称 / remote / proto / 导入时间）。
 * 引擎侧通过 [EngineBridge.applyLSettings] → `SetImportedOVPN(json)` 拿到配置原文，
 * 它们与 VPN Gate 节点走同一条 OpenVPN 出口路径（ID 以 `imp-` 开头）。
 *
 * 账号密码：配置里写了 `auth-user-pass` 但没有内联 `<auth-user-pass>` 块时，
 * 导入对话框可填用户名/密码，保存为内联块（只存在本机私有目录）。
 */
object ImportedOvpn {
    private const val DIR = "ovpn-import"
    private const val INDEX = "index.json"
    private const val MAX_BYTES = 256 * 1024

    data class Entry(
        val id: String,
        val name: String,
        val remote: String,
        val proto: String,
        val port: Int,
        val needsAuth: Boolean,
        val hasAuth: Boolean,
        val importedAt: Long,
    )

    private fun dir(ctx: Context) = File(ctx.filesDir, DIR).apply { mkdirs() }

    fun list(ctx: Context): List<Entry> = runCatching {
        val f = File(dir(ctx), INDEX)
        if (!f.isFile) return emptyList()
        val arr = JSONArray(f.readText())
        buildList {
            for (i in 0 until arr.length()) {
                val o = arr.optJSONObject(i) ?: continue
                val id = o.optString("id")
                if (id.isEmpty() || !File(dir(ctx), "$id.ovpn").isFile) continue
                add(
                    Entry(
                        id = id,
                        name = o.optString("name", id),
                        remote = o.optString("remote"),
                        proto = o.optString("proto", "udp"),
                        port = o.optInt("port", 0),
                        needsAuth = o.optBoolean("needsAuth"),
                        hasAuth = o.optBoolean("hasAuth"),
                        importedAt = o.optLong("importedAt"),
                    )
                )
            }
        }
    }.getOrDefault(emptyList())

    private fun saveIndex(ctx: Context, list: List<Entry>) {
        val arr = JSONArray()
        list.forEach {
            arr.put(
                JSONObject()
                    .put("id", it.id).put("name", it.name).put("remote", it.remote)
                    .put("proto", it.proto).put("port", it.port)
                    .put("needsAuth", it.needsAuth).put("hasAuth", it.hasAuth)
                    .put("importedAt", it.importedAt)
            )
        }
        File(dir(ctx), INDEX).writeText(arr.toString())
    }

    fun configText(ctx: Context, id: String): String =
        runCatching { File(dir(ctx), "$id.ovpn").readText() }.getOrDefault("")

    /** 解析出 remote / proto / 是否需要账号，用于列表展示与基本校验。 */
    private data class Meta(val remote: String, val port: Int, val proto: String, val needsAuth: Boolean, val hasAuth: Boolean, val hasCa: Boolean)

    private fun parse(text: String): Meta {
        var remote = ""
        var port = 0
        var proto = "udp"
        var needsAuth = false
        val hasAuth = text.contains("<auth-user-pass>", ignoreCase = true)
        val hasCa = text.contains("<ca>", ignoreCase = true)
        text.lineSequence().map { it.trim() }.filter { it.isNotEmpty() && !it.startsWith("#") && !it.startsWith(";") }.forEach { line ->
            val f = line.split(Regex("\\s+"))
            when (f[0].lowercase()) {
                "remote" -> if (remote.isEmpty()) {
                    remote = f.getOrElse(1) { "" }
                    port = f.getOrNull(2)?.toIntOrNull() ?: 1194
                    f.getOrNull(3)?.let { proto = it.lowercase() }
                }
                "proto" -> proto = f.getOrElse(1) { "udp" }.lowercase()
                "auth-user-pass" -> needsAuth = true
            }
        }
        if (proto.startsWith("tcp")) proto = "tcp" else if (proto.startsWith("udp")) proto = "udp"
        return Meta(remote, port, proto, needsAuth, hasAuth, hasCa)
    }

    /** 导入结果：成功条数 + 每条失败原因。 */
    data class ImportResult(val added: List<Entry>, val errors: List<String>)

    fun import(ctx: Context, uris: List<Uri>, user: String = "", pass: String = ""): ImportResult {
        val cur = list(ctx).toMutableList()
        val added = ArrayList<Entry>()
        val errors = ArrayList<String>()
        for (uri in uris) {
            val name = displayName(ctx, uri)
            try {
                val bytes = ctx.contentResolver.openInputStream(uri)?.use { it.readBytes() }
                    ?: throw IllegalStateException("读不到文件")
                if (bytes.size > MAX_BYTES) throw IllegalStateException("文件过大（>${MAX_BYTES / 1024} KB）")
                var text = String(bytes, Charsets.UTF_8).replace("\r\n", "\n")
                val m = parse(text)
                if (m.remote.isEmpty()) throw IllegalStateException("没有 remote 行")
                if (!m.hasCa) throw IllegalStateException("没有内联 <ca> 证书块（需把 ca 证书内联进 .ovpn）")
                var hasAuth = m.hasAuth
                if (m.needsAuth && !hasAuth && user.isNotBlank()) {
                    text = text.trimEnd() + "\n<auth-user-pass>\n${user.trim()}\n${pass}\n</auth-user-pass>\n"
                    hasAuth = true
                }
                val id = "imp-" + Integer.toHexString((name + m.remote + m.port + System.nanoTime()).hashCode())
                File(dir(ctx), "$id.ovpn").writeText(text)
                val e = Entry(
                    id = id,
                    name = name.removeSuffix(".ovpn").ifBlank { m.remote },
                    remote = m.remote, proto = m.proto, port = m.port,
                    needsAuth = m.needsAuth, hasAuth = hasAuth,
                    importedAt = System.currentTimeMillis(),
                )
                cur.add(e)
                added.add(e)
            } catch (t: Throwable) {
                errors.add("$name：${t.message}")
            }
        }
        saveIndex(ctx, cur)
        return ImportResult(added, errors)
    }

    fun delete(ctx: Context, id: String) {
        File(dir(ctx), "$id.ovpn").delete()
        saveIndex(ctx, list(ctx).filter { it.id != id })
    }

    /** 交给引擎的 JSON：[{id,name,config}]。 */
    fun engineJson(ctx: Context): String {
        val arr = JSONArray()
        list(ctx).forEach { e ->
            val cfg = configText(ctx, e.id)
            if (cfg.isNotBlank()) arr.put(JSONObject().put("id", e.id).put("name", e.name).put("config", cfg))
        }
        return arr.toString()
    }

    /** 连接候选：选中的那个排第一；选「全部」时按 UDP 优先、导入顺序。 */
    fun candidates(ctx: Context, s: AppSettings): List<Entry> {
        val all = list(ctx)
        if (s.ovpnImportSel.isNotEmpty()) {
            return all.filter { it.id == s.ovpnImportSel }
        }
        val (udp, tcp) = all.partition { it.proto == "udp" }
        return udp + tcp
    }

    private fun displayName(ctx: Context, uri: Uri): String = runCatching {
        ctx.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst()) c.getString(0) else null
        }
    }.getOrNull() ?: (uri.lastPathSegment ?: "config.ovpn")
}
