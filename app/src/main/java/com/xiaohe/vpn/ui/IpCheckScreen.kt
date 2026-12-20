package com.xiaohe.vpn.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.xiaohe.vpn.AppSettings
import com.xiaohe.vpn.EngineBridge
import com.xiaohe.vpn.IpCheck
import com.xiaohe.vpn.VpnState
import com.xiaohe.vpn.tr
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * L：IP 检测页。最终出口在上，节点预检单独一块（预检只是拿节点 IP 去查库，不经过节点）。
 */
@Composable
fun IpCheckScreen(settings: AppSettings, state: VpnState, onBack: () -> Unit) {
    val ctx = LocalContext.current
    val lang = settings.lang
    val scope = rememberCoroutineScope()
    var exitBusy by remember { mutableStateOf(false) }
    var exitReport by remember { mutableStateOf<IpCheck.Report?>(null) }
    var exitErr by remember { mutableStateOf("") }
    var nodeIp by remember { mutableStateOf("") }
    var nodeBusy by remember { mutableStateOf(false) }
    var nodeReport by remember { mutableStateOf<IpCheck.Report?>(null) }
    var nodeErr by remember { mutableStateOf("") }

    PageScaffold(
        title = tr(lang, "IP 检测", "IP check"),
        backLabel = tr(lang, "返回", "Back"),
        onBack = onBack,
    ) {
        Spacer(Modifier.height(8.dp))
        Text(
            tr(
                lang,
                "多源交叉验证：IPLogs、ipnet.coffee、ipto、IP2Location、ip-api、ipwho.is，另加 proxycheck.io / ipapi.is（免费额度），" +
                    "填了 Key 的 AbuseIPDB / IPQualityScore / MaxMind / Scamalytics / IPinfo 作附加证据。" +
                    "超时、限流、无数据记为「未知」并跳过，未知不算不干净；任何结论都至少要两个来源一致。",
                "Multi-source cross-check. Unknown (timeout/limit/no data) is skipped, never counted as unclean; no single source decides.",
            ),
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )

        GroupHeader(tr(lang, "最终出口", "Final exit"))
        GroupedCard {
            Column(Modifier.padding(16.dp)) {
                Text(
                    if (state.isConnected) tr(lang, "检测当前连接的真实出口（与你的流量同一路径）", "Checks the live exit")
                    else tr(lang, "当前未连接：检测的是本机直连出口", "Not connected: checks your direct IP"),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Spacer(Modifier.height(10.dp))
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Button(enabled = !exitBusy, onClick = {
                        exitBusy = true; exitErr = ""
                        scope.launch {
                            try {
                                val proxy = IpCheck.proxyFor(settings, state.socks)
                                val ip = withContext(Dispatchers.IO) { runCatching { IpCheck.myIp(proxy) }.getOrDefault("") }
                                if (ip.isBlank()) {
                                    exitErr = tr(lang, "取不到出口 IP（网络不通？）", "Could not get exit IP")
                                } else {
                                    exitReport = IpCheck.check(ip, "exit", settings, proxy)
                                    EngineBridge.note("[ipcheck] 出口 $ip：${exitReport?.residential?.detail} / ${exitReport?.type?.detail}")
                                }
                            } catch (t: Throwable) {
                                exitErr = t.message ?: t.javaClass.simpleName
                            } finally {
                                exitBusy = false
                            }
                        }
                    }) { Text(tr(lang, "检测出口", "Check exit")) }
                    if (exitBusy) {
                        Spacer(Modifier.width(10.dp))
                        CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                    }
                }
                if (exitErr.isNotEmpty()) {
                    Spacer(Modifier.height(6.dp))
                    Text(exitErr, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
        exitReport?.let { ReportCard(it, lang, ctx) }

        GroupHeader(tr(lang, "节点预检（单独）", "Node pre-check"))
        GroupedCard {
            Column(Modifier.padding(16.dp)) {
                Text(
                    tr(lang, "输入节点 IP（例如 VPN Gate 节点或 .ovpn 的 remote）。只查数据库，不连节点。", "Looks up a node IP; does not connect to it."),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Spacer(Modifier.height(8.dp))
                OutlinedTextField(
                    value = nodeIp,
                    onValueChange = { nodeIp = it.trim() },
                    singleLine = true,
                    label = { Text("IP") },
                    modifier = Modifier.fillMaxWidth(),
                )
                Spacer(Modifier.height(8.dp))
                Row(verticalAlignment = Alignment.CenterVertically) {
                    OutlinedButton(enabled = !nodeBusy && nodeIp.isNotBlank(), onClick = {
                        nodeBusy = true; nodeErr = ""
                        scope.launch {
                            try {
                                nodeReport = IpCheck.check(nodeIp, "node", settings, IpCheck.proxyFor(settings, state.socks))
                            } catch (t: Throwable) {
                                nodeErr = t.message ?: t.javaClass.simpleName
                            } finally {
                                nodeBusy = false
                            }
                        }
                    }) { Text(tr(lang, "预检", "Pre-check")) }
                    if (nodeBusy) {
                        Spacer(Modifier.width(10.dp))
                        CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                    }
                }
                if (nodeErr.isNotEmpty()) {
                    Spacer(Modifier.height(6.dp))
                    Text(nodeErr, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
        nodeReport?.let { ReportCard(it, lang, ctx) }
    }
}

@Composable
private fun ReportCard(r: IpCheck.Report, lang: String, ctx: Context) {
    Spacer(Modifier.height(10.dp))
    GroupedCard {
        Column(Modifier.padding(16.dp)) {
            Text(r.ip, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
            if (r.geo.isNotBlank()) {
                Text(r.geo, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Spacer(Modifier.height(10.dp))
            (listOf(r.residential, r.purity, r.type) + r.risks).forEach { v -> VerdictLine(v) }
            Spacer(Modifier.height(10.dp))
            Text(tr(lang, "各来源", "Sources"), style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.SemiBold)
            r.sources.forEach { s ->
                val tags = buildList {
                    s.type?.let { add(it) }
                    if (s.vpn == true) add("VPN")
                    if (s.proxy == true) add("proxy")
                    if (s.tor == true) add("Tor")
                    if (s.resProxy == true) add("res-proxy")
                    if (s.blacklist == true) add("blacklist")
                    s.purity?.let { add("纯净 $it") }
                    s.abuse?.let { add("abuse $it") }
                }
                Text(
                    "${s.name}${if (s.optional) "（可选）" else ""}：" +
                        if (s.status == IpCheck.St.OK) (tags.joinToString(" · ").ifBlank { "无标记" } + if (s.note.isNotBlank()) " · ${s.note}" else "")
                        else "未知（${s.note}）—— 已跳过",
                    style = MaterialTheme.typography.labelSmall,
                    color = if (s.status == IpCheck.St.OK) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Spacer(Modifier.height(8.dp))
            OutlinedButton(onClick = {
                val text = buildString {
                    appendLine("IP ${r.ip}  ${r.geo}")
                    (listOf(r.residential, r.purity, r.type) + r.risks).forEach { appendLine("${it.label}: ${it.detail}") }
                    r.sources.forEach { appendLine("- ${it.name}: ${it.status} ${it.type ?: ""} ${it.note}") }
                }
                (ctx.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager)
                    ?.setPrimaryClip(ClipData.newPlainText("L ip check", text))
            }) { Text(tr(lang, "复制结果", "Copy")) }
        }
    }
}

@Composable
private fun VerdictLine(v: IpCheck.Verdict) {
    val color = when (v.level) {
        "yes" -> if (v.label in setOf("家宽可信度", "纯净度", "类型")) Color(0xFF15803D) else MaterialTheme.colorScheme.error
        "no" -> if (v.label in setOf("家宽可信度", "纯净度")) MaterialTheme.colorScheme.error else Color(0xFF15803D)
        "hint" -> Color(0xFFB45309)
        else -> MaterialTheme.colorScheme.onSurfaceVariant
    }
    Row(Modifier.padding(vertical = 2.dp)) {
        Text("${v.label}：", style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.Medium)
        Text(v.detail, style = MaterialTheme.typography.bodySmall, color = color)
    }
}
