package com.xiaohe.vpn.ui

import android.widget.Toast
import android.content.ClipData
import android.content.ClipboardManager
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.AltRoute
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.ExpandMore
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.xiaohe.vpn.AppLang
import com.xiaohe.vpn.AppSettings
import com.xiaohe.vpn.EngineBridge
import com.xiaohe.vpn.LANG_OPTIONS
import com.xiaohe.vpn.LocalNetwork
import com.xiaohe.vpn.NodeSpeedStore
import com.xiaohe.vpn.NodeQualityStore
import com.xiaohe.vpn.VpnGateNode
import com.xiaohe.vpn.VpnState
import com.xiaohe.vpn.countryDisplayName
import com.xiaohe.vpn.flagEmoji
import com.xiaohe.vpn.tr
import com.xiaohe.vpn.vpnGateNodeOrder
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.Locale

/**
 * 极简设置页：分层分组列表 + Accordion 折叠高级项 + Bottom Sheet 选择器。
 * 保留全部既有配置项与底层逻辑，清理长篇说明文案与重复入口。
 */
@Composable
fun SettingsScreen(
    state: VpnState,
    settings: AppSettings,
    onChange: (AppSettings) -> Unit,
    onClearLogs: () -> Unit,
    onPickApps: () -> Unit,
    onOpenLanShare: () -> Unit,
    onOpenMode: () -> Unit,
    onBack: () -> Unit,
    /** L：选择即切换 —— 已连接时用新设置立即重连。 */
    onReconnect: (AppSettings) -> Unit = {},
    onOpenIpCheck: () -> Unit = {},
) {
    val ctx = LocalContext.current
    val lang = settings.lang
    val locale = if (AppLang.isEnglish(lang)) Locale.ENGLISH else Locale.SIMPLIFIED_CHINESE

    // Psiphon 地区状态
    var regionPicker by remember { mutableStateOf(false) }
    var exitRegions by remember { mutableStateOf(emptyList<String>()) }
    var regionUpdating by remember { mutableStateOf(false) }
    var regionUpdateError by remember { mutableStateOf("") }
    var regionTouched by remember { mutableStateOf(false) }
    var regionProbing by remember { mutableStateOf(false) }
    var regionProbes by remember { mutableStateOf(mapOf<String, EngineBridge.PsiphonProbeUi>()) }
    var regionUpdateJob by remember { mutableStateOf<Job?>(null) }
    var regionProbeJob by remember { mutableStateOf<Job?>(null) }
    val regionScope = rememberCoroutineScope()

    fun updateRegions() {
        if (regionUpdating) return
        regionUpdating = true
        regionUpdateError = ""
        regionUpdateJob = regionScope.launch {
            try {
                val res = withContext(Dispatchers.IO) { EngineBridge.refreshPsiphonRegionsWithStatus(ctx) }
                exitRegions = res.regions
                regionUpdateError = if (res.ok) "" else res.error.ifBlank {
                    tr(lang, "地区列表更新失败，请查看运行日志", "Failed to update regions")
                }
            } catch (_: kotlinx.coroutines.CancellationException) {
            } finally {
                regionUpdating = false
            }
        }
    }

    fun probeRegions() {
        if (regionProbing || exitRegions.isEmpty()) return
        regionProbing = true
        regionUpdateError = ""
        regionProbes = emptyMap()
        val main = android.os.Handler(android.os.Looper.getMainLooper())
        EngineBridge.regionProbeListener = { region, ms, bps, ok, err ->
            main.post {
                regionProbes = regionProbes + (region to EngineBridge.PsiphonProbeUi(ms, bps, ok, err))
            }
        }
        regionProbeJob = regionScope.launch {
            try {
                withContext(Dispatchers.IO) {
                    EngineBridge.probePsiphonRegions(ctx, exitRegions)
                }
            } catch (_: kotlinx.coroutines.CancellationException) {
            } finally {
                EngineBridge.regionProbeListener = null
                regionProbing = false
            }
        }
    }

    LaunchedEffect(settings.psiphon, regionPicker) {
        if (!settings.psiphon) {
            exitRegions = emptyList()
            return@LaunchedEffect
        }
        exitRegions = withContext(Dispatchers.IO) { EngineBridge.psiphonRegions(ctx) }
        // 读回上次测出的地区延迟：重进页面/重启 App 后仍然显示并按它排序，
        // 不用为看结果再等一两分钟。没测过就是空表，不影响任何逻辑。
        if (regionProbes.isEmpty()) {
            val saved = withContext(Dispatchers.IO) { EngineBridge.loadRegionProbes(ctx) }
            if (saved.isNotEmpty()) regionProbes = saved
        }
        if (regionPicker && exitRegions.isEmpty() && !regionTouched) {
            regionTouched = true
            updateRegions()
        }
    }

    // OpenVPN 节点状态
    var nodePicker by remember { mutableStateOf(false) }
    var nodeVersion by remember { mutableStateOf(0) }
    var refreshing by remember { mutableStateOf(false) }
    var probing by remember { mutableStateOf(false) }
    var probeJob by remember { mutableStateOf<Job?>(null) }
    var probeBatch by remember { mutableStateOf(0) }
    var refreshJob by remember { mutableStateOf<Job?>(null) }
    val ovpnScope = rememberCoroutineScope()
    val nodes = remember(settings.openvpn, nodeVersion) {
        if (settings.openvpn) EngineBridge.vpnGateNodes(ctx) else emptyList()
    }

    // 弹层与折叠状态
    var splitSheetOpen by remember { mutableStateOf(false) }
    var rulesSheetOpen by remember { mutableStateOf(false) }
    var clearLogsConfirm by remember { mutableStateOf(false) }
    var advancedExpanded by remember { mutableStateOf(false) }
    var routingExpanded by remember { mutableStateOf(false) }

    // 大陆路由表状态
    var cnInfo by remember { mutableStateOf<String?>(null) }
    var updatingCn by remember { mutableStateOf(false) }
    var cnActionMsg by remember { mutableStateOf("") }
    var cnActionErr by remember { mutableStateOf(false) }
    val cnScope = rememberCoroutineScope()
    LaunchedEffect(Unit) {
        cnInfo = withContext(Dispatchers.IO) { EngineBridge.cnRoutesText(ctx) }
    }

    val egressMode = when {
        settings.psiphon -> "psiphon"
        settings.openvpn && settings.ovpnImported -> "ovpn-import"
        settings.openvpn -> "openvpn"
        else -> "direct"
    }

    // L：导入的 .ovpn
    var importSheet by remember { mutableStateOf(false) }
    var importVersion by remember { mutableStateOf(0) }
    var importUser by remember { mutableStateOf("") }
    var importPass by remember { mutableStateOf("") }
    var importMsg by remember { mutableStateOf("") }
    val imported = remember(importVersion) { com.xiaohe.vpn.ImportedOvpn.list(ctx) }
    val importLauncher = androidx.activity.compose.rememberLauncherForActivityResult(
        androidx.activity.result.contract.ActivityResultContracts.OpenMultipleDocuments()
    ) { uris ->
        if (uris.isNotEmpty()) {
            val r = com.xiaohe.vpn.ImportedOvpn.import(ctx, uris, importUser, importPass)
            importMsg = tr(lang, "导入 ${r.added.size} 个", "Imported ${r.added.size}") +
                if (r.errors.isNotEmpty()) "；" + r.errors.joinToString("；") else ""
            EngineBridge.note("[ui] 导入 .ovpn：$importMsg")
            importVersion++
            EngineBridge.applyLSettings(ctx)
        }
    }
    var resetWarpConfirm by remember { mutableStateOf(false) }
    var keysExpanded by remember { mutableStateOf(false) }

    val lanIp = LocalNetwork.ipv4(ctx)
    val listened = state.socks.ifBlank { settings.proxyListenAddr() }
    val shownAddr = if (listened.startsWith("0.0.0.0:")) {
        lanIp.ifBlank { "0.0.0.0" } + listened.removePrefix("0.0.0.0")
    } else {
        listened
    }
    val proxyActive = settings.isProxyMode || settings.localProxy || settings.proxyLan

    val splitAppsCount = remember(settings.splitApps) {
        parsePackageList(settings.splitApps).size
    }
    val splitMissingApps = settings.splitMode != "off" && splitAppsCount == 0

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(MaterialTheme.colorScheme.background)
            .statusBarsPadding()
            .navigationBarsPadding(),
    ) {
        MinimalTopBar(
            title = tr(lang, "设置", "Settings"),
            backLabel = tr(lang, "返回", "Back"),
            onBack = onBack,
        )

        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp),
        ) {
            // ---------------- 连接与路由 ----------------
            GroupHeader(tr(lang, "连接与出口", "Connection & Egress"))
            GroupedCard {
                NavSettingRow(
                    title = tr(lang, "前置模式", "Tunnel mode"),
                    value = if (settings.isSubscription) tr(lang, "订阅模式", "Subscription")
                    else "WARP",
                    valueColor = MaterialTheme.colorScheme.primary,
                    onClick = onOpenMode,
                )
                RowDivider()
                SegmentedSettingRow(
                    title = tr(lang, "接管方式", "Mode"),
                    subtitle = if (settings.isProxyMode) {
                        tr(lang, "仅开本地 SOCKS5 端口", "Local SOCKS5 only")
                    } else {
                        tr(lang, "系统 VPN 接管流量", "System VPN tunnel")
                    },
                    options = listOf(
                        "vpn" to tr(lang, "VPN 模式", "VPN"),
                        "proxy" to tr(lang, "仅代理", "Proxy"),
                    ),
                    selected = settings.mode,
                    onSelect = { onChange(settings.copy(mode = it)) },
                )
                RowDivider()
                SegmentedSettingRow(
                    title = tr(lang, "最终出口", "Egress"),
                    subtitle = if (settings.isProxyMode) {
                        tr(lang, "仅 VPN 模式可用", "VPN mode only")
                    } else {
                        ""
                    },
                    options = listOf(
                        "direct" to tr(lang, "WARP直出", "Direct"),
                        "psiphon" to "Psiphon",
                        "openvpn" to "OpenVPN",
                        "ovpn-import" to tr(lang, "导入", "Import"),
                    ),
                    selected = egressMode,
                    enabled = !settings.isProxyMode,
                    onSelect = { chosen ->
                        when (chosen) {
                            "psiphon" -> onChange(settings.copy(psiphon = true, openvpn = false, ovpnImported = false))
                            "openvpn" -> onChange(settings.copy(psiphon = false, openvpn = true, ovpnImported = false))
                            "ovpn-import" -> onChange(settings.copy(psiphon = false, openvpn = true, ovpnImported = true))
                            else -> onChange(settings.copy(psiphon = false, openvpn = false, ovpnImported = false))
                        }
                    },
                )
                if (!settings.isProxyMode) {
                    Text(
                        com.xiaohe.vpn.EGRESS_OPTIONS.firstOrNull { it.id == egressMode }?.let { "${it.zh}：${it.hint}" }.orEmpty(),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 8.dp),
                    )
                }
                AnimatedVisibility(
                    visible = !settings.isProxyMode && (settings.psiphon || settings.openvpn),
                    enter = expandVertically(tween(220)) + fadeIn(tween(180)),
                    exit = shrinkVertically(tween(180)) + fadeOut(tween(140)),
                ) {
                    Column(Modifier.fillMaxWidth()) {
                        RowDivider()
                        if (settings.psiphon) {
                            val offered = settings.exitRegion.isEmpty() ||
                                exitRegions.isEmpty() ||
                                exitRegions.contains(settings.exitRegion)
                            NavSettingRow(
                                title = tr(lang, "出口地区", "Exit region"),
                                subtitle = if (!offered) tr(lang, "当前列表无此地区", "Not in current region list") else "",
                                value = if (settings.exitRegion.isEmpty()) {
                                    tr(lang, "自动", "Auto")
                                } else {
                                    "${flagEmoji(settings.exitRegion)} ${countryDisplayName(settings.exitRegion, locale)}"
                                },
                                valueColor = if (!offered) MaterialTheme.colorScheme.error else null,
                                onClick = { regionPicker = true },
                            )
                        } else if (settings.ovpnImported) {
                            NavSettingRow(
                                title = tr(lang, "导入的配置", "Imported configs"),
                                value = imported.firstOrNull { it.id == settings.ovpnImportSel }?.name
                                    ?: if (imported.isEmpty()) tr(lang, "未导入", "None") else tr(lang, "全部 (${imported.size})", "All (${imported.size})"),
                                valueColor = if (imported.isEmpty()) MaterialTheme.colorScheme.error else null,
                                onClick = { importSheet = true },
                            )
                        } else {
                            NavSettingRow(
                                title = tr(lang, "节点与地区", "Node & region"),
                                value = openvpnSummary(settings, nodes, lang, locale),
                                onClick = { nodePicker = true },
                            )
                        }
                    }
                }
            }

            // ---------------- 分流与共享 ----------------
            GroupHeader(tr(lang, "分应用与共享", "Apps & Sharing"))
            GroupedCard {
                NavSettingRow(
                    title = tr(lang, "分应用代理", "Split tunneling"),
                    subtitle = when {
                        settings.isProxyMode -> tr(lang, "仅 VPN 模式可用", "VPN mode only")
                        splitMissingApps -> tr(lang, "尚未选择应用", "No apps selected")
                        else -> ""
                    },
                    value = when {
                        settings.isProxyMode -> tr(lang, "不可用", "Unavailable")
                        settings.splitMode == "off" -> tr(lang, "关闭", "Off")
                        settings.splitMode == "proxy" -> tr(lang, "仅代理 $splitAppsCount 个", "Proxy $splitAppsCount")
                        else -> tr(lang, "直连 $splitAppsCount 个", "Bypass $splitAppsCount")
                    },
                    valueColor = if (!settings.isProxyMode && splitMissingApps) MaterialTheme.colorScheme.error else null,
                    enabled = !settings.isProxyMode,
                    onClick = { splitSheetOpen = true },
                )
                RowDivider()
                NavSettingRow(
                    title = tr(lang, "本地代理与局域网共享", "Local proxy & LAN share"),
                    value = if (proxyActive) shownAddr else tr(lang, "关闭", "Off"),
                    valueColor = if (state.socks.isNotBlank()) MaterialTheme.colorScheme.primary else null,
                    onClick = onOpenLanShare,
                )
            }

            // ---------------- 高级选项（默认折叠） ----------------
            GroupHeader(tr(lang, "高级", "Advanced"))
            AccordionCard(
                title = tr(lang, "网络与连接参数", "Network & connection"),
                summary = "MTU ${settings.mtu}" + if (settings.ipv6) " · IPv6" else "",
                expanded = advancedExpanded,
                onToggle = { advancedExpanded = !advancedExpanded },
                icon = Icons.Outlined.Tune,
            ) {
                SwitchSettingRow(
                    title = "IPv6",
                    subtitle = tr(lang, "路由 ::/0 流量", "Route IPv6 traffic"),
                    checked = settings.ipv6,
                    onChange = { onChange(settings.copy(ipv6 = it)) },
                )
                RowDivider()
                InputSettingRow(
                    title = "MTU",
                    subtitle = tr(lang, "范围 576–1500，推荐 1280", "576–1500, 1280 recommended"),
                    value = settings.mtu.toString(),
                    onChange = { v ->
                        v.toIntOrNull()?.let { onChange(settings.copy(mtu = it.coerceIn(576, 1500))) }
                    },
                )
                RowDivider()
                InputSettingRow(
                    title = tr(lang, "自定义 DNS", "Custom DNS"),
                    subtitle = tr(lang, "逗号分隔，留空用 1.1.1.1", "Comma-separated, blank = 1.1.1.1"),
                    value = settings.dns,
                    onChange = { onChange(settings.copy(dns = it)) },
                )
                RowDivider()
                SwitchSettingRow(
                    title = tr(lang, "DNS 防泄漏", "DNS leak guard"),
                    subtitle = tr(lang, "强制 DNS 走隧道并剔除国内解析器", "Force DNS over tunnel"),
                    checked = settings.dnsGuard,
                    helpTitle = tr(lang, "DNS 防泄漏原理", "About DNS leak guard"),
                    helpText = tr(
                        lang,
                        "开启后将自动剔除常见国内公共解析器、为 DNS 添加主机路由强制进隧道，并在未开 IPv6 时拦截 ::/0 防止解析旁路。\n\n注：WARP 直连时若检测工具按 IP 归属地判定 Cloudflare 解析器为 US 而出口为 CN，属于归属地显示差异，查询本身并未出隧道。",
                        "Filters out domestic resolvers, pins DNS IPs inside the tunnel, and blocks IPv6 DNS bypasses.",
                    ),
                    helpCloseLabel = tr(lang, "知道了", "Got it"),
                    onChange = { onChange(settings.copy(dnsGuard = it)) },
                )
                RowDivider()
                InputSettingRow(
                    title = tr(lang, "连接超时（秒）", "Handshake timeout (s)"),
                    subtitle = tr(lang, "1–15 秒", "1–15 seconds"),
                    value = settings.timeoutSec.toString(),
                    onChange = { v ->
                        v.toIntOrNull()?.let { onChange(settings.copy(timeoutSec = it.coerceIn(1, 15))) }
                    },
                )
                RowDivider()
                SwitchSettingRow(
                    title = tr(lang, "健康守护", "Health guard"),
                    subtitle = tr(lang, "断流异常时自动重连", "Auto-reconnect on stall"),
                    checked = settings.healthGuard,
                    onChange = { onChange(settings.copy(healthGuard = it)) },
                )
                RowDivider()
                InputSettingRow(
                    title = tr(lang, "OpenVPN 优先端口", "Preferred OpenVPN ports"),
                    subtitle = tr(lang, "逗号分隔；UDP 优先，同协议内按此顺序", "UDP first, then these ports"),
                    value = settings.ovpnPreferPorts,
                    onChange = { onChange(settings.copy(ovpnPreferPorts = it)) },
                )
                RowDivider()
                InputSettingRow(
                    title = tr(lang, "刷新并发线程", "Refresh threads"),
                    subtitle = tr(lang, "节点刷新的 TCP 拨号阶段，默认 4（1–16）", "Default 4 (1–16)"),
                    value = settings.probeRefreshThreads.toString(),
                    onChange = { v -> v.toIntOrNull()?.let { onChange(settings.copy(probeRefreshThreads = it.coerceIn(1, 16))) } },
                )
                RowDivider()
                InputSettingRow(
                    title = tr(lang, "连接质量测速线程", "Quality-test threads"),
                    subtitle = tr(lang, "OpenVPN 实测并发，默认 2（1–8）", "Default 2 (1–8)"),
                    value = settings.probeQualityThreads.toString(),
                    onChange = { v -> v.toIntOrNull()?.let { onChange(settings.copy(probeQualityThreads = it.coerceIn(1, 8))) } },
                )
                RowDivider()
                InputSettingRow(
                    title = tr(lang, "单节点测速超时（秒）", "Per-node test timeout (s)"),
                    subtitle = tr(lang, "控制 OpenVPN 握手与实测下载，默认 20 秒（5–60）", "OpenVPN handshake/download timeout; default 20s (5–60)"),
                    value = settings.probeQualityTimeoutSec.toString(),
                    onChange = { v -> v.toIntOrNull()?.let { onChange(settings.copy(probeQualityTimeoutSec = it.coerceIn(5, 60))) } },
                )
                RowDivider()
                NavSettingRow(
                    title = tr(lang, "重置 WARP 账号", "Reset WARP account"),
                    subtitle = if (state.isConnected || state.isBusy) tr(lang, "请先断开连接", "Disconnect first")
                    else tr(lang, "账号默认复用；出问题时手动重置，下次连接重新注册", "Account is reused; reset re-registers"),
                    enabled = !(state.isConnected || state.isBusy),
                    valueColor = MaterialTheme.colorScheme.error,
                    onClick = { resetWarpConfirm = true },
                )
            }

            Spacer(Modifier.height(10.dp))
            AccordionCard(
                title = tr(lang, "分流与路由规则", "Routing rules"),
                summary = rulePolicyLabel(settings.rulePolicy, lang),
                expanded = routingExpanded,
                onToggle = { routingExpanded = !routingExpanded },
                icon = Icons.AutoMirrored.Outlined.AltRoute,
            ) {
                SegmentedSettingRow(
                    title = tr(lang, "规则策略", "Policy"),
                    subtitle = rulePolicySubtitle(settings.rulePolicy, settings.mode, settings.isSubscription, lang),
                    options = listOf(
                        "global" to tr(lang, "全局", "Global"),
                        "bypass-cn" to tr(lang, "绕过大陆", "Bypass CN"),
                        "blacklist" to tr(lang, "黑名单", "Blacklist"),
                    ),
                    selected = settings.rulePolicy,
                    onSelect = {
                        onChange(settings.copy(rulePolicy = it))
                        EngineBridge.syncRules(ctx, it, settings.ruleText)
                    },
                )
                RowDivider()
                val ruleLines = settings.ruleText.lines().count { it.isNotBlank() && !it.trim().startsWith("#") }
                NavSettingRow(
                    title = tr(lang, "自定义规则", "Custom rules"),
                    value = tr(lang, "$ruleLines 条", "$ruleLines rules"),
                    onClick = { rulesSheetOpen = true },
                )
                RowDivider()
                ValueSettingRow(
                    title = tr(lang, "大陆路由表", "CN routes"),
                    value = cnInfo ?: tr(lang, "读取中…", "Loading…"),
                )
                RowDivider()
                NavSettingRow(
                    title = tr(lang, "更新路由表", "Update CN routes"),
                    subtitle = cnActionMsg,
                    value = if (updatingCn) tr(lang, "更新中…", "Updating…") else "",
                    valueColor = if (cnActionErr) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.primary,
                    enabled = !updatingCn,
                    onClick = {
                        updatingCn = true
                        cnActionMsg = ""
                        cnActionErr = false
                        cnScope.launch {
                            cnInfo = tr(lang, "更新中…", "Updating…")
                            val r = withContext(Dispatchers.IO) { EngineBridge.refreshCNRoutes(ctx) }
                            EngineBridge.note("[ui] $r")
                            cnActionMsg = r
                            cnActionErr = r.contains("失败") || r.contains("错误")
                            cnInfo = withContext(Dispatchers.IO) { EngineBridge.cnRoutesText(ctx) }
                            EngineBridge.syncRules(ctx, settings.rulePolicy, settings.ruleText)
                            updatingCn = false
                        }
                    },
                )
            }

            // ---------------- L：IP 检测 ----------------
            GroupHeader(tr(lang, "IP 检测", "IP check"))
            GroupedCard {
                NavSettingRow(
                    title = tr(lang, "出口 IP 检测（多源交叉）", "Exit IP check (multi-source)"),
                    subtitle = tr(lang, "家宽可信度 / 纯净度 / 类型 / 风险；也可预检节点 IP", "Residential / purity / risk"),
                    onClick = onOpenIpCheck,
                )
            }
            Spacer(Modifier.height(10.dp))
            AccordionCard(
                title = tr(lang, "可选 API Key（只作附加证据）", "Optional API keys"),
                summary = listOf(settings.keyProxycheck, settings.keyIpapiIs, settings.keyAbuseIpdb, settings.keyIpqs,
                    settings.keyMaxmindLicense, settings.keyScamalyticsKey, settings.keyIpinfo).count { it.isNotBlank() }.toString(),
                expanded = keysExpanded,
                onToggle = { keysExpanded = !keysExpanded },
                icon = Icons.Outlined.Tune,
            ) {
                InputSettingRow(title = "proxycheck.io", subtitle = tr(lang, "免费 Key：1000 次/天", "free key"), value = settings.keyProxycheck, onChange = { onChange(settings.copy(keyProxycheck = it.trim())) })
                RowDivider()
                InputSettingRow(title = "ipapi.is", subtitle = tr(lang, "免费 Key（无 Key 也可少量查询）", "free key"), value = settings.keyIpapiIs, onChange = { onChange(settings.copy(keyIpapiIs = it.trim())) })
                RowDivider()
                InputSettingRow(title = "AbuseIPDB", subtitle = tr(lang, "滥用历史；免费 Key 必填才可查", "abuse history (free key)"), value = settings.keyAbuseIpdb, onChange = { onChange(settings.copy(keyAbuseIpdb = it.trim())) })
                RowDivider()
                InputSettingRow(title = "IPQualityScore", subtitle = tr(lang, "可选，附加证据", "optional"), value = settings.keyIpqs, onChange = { onChange(settings.copy(keyIpqs = it.trim())) })
                RowDivider()
                InputSettingRow(title = "MaxMind Account ID", value = settings.keyMaxmindAccount, onChange = { onChange(settings.copy(keyMaxmindAccount = it.trim())) })
                RowDivider()
                InputSettingRow(title = "MaxMind License Key", subtitle = tr(lang, "GeoIP2 Insights / GeoLite 网络服务", "GeoIP2 web service"), value = settings.keyMaxmindLicense, onChange = { onChange(settings.copy(keyMaxmindLicense = it.trim())) })
                RowDivider()
                InputSettingRow(title = "Scamalytics 用户名", value = settings.keyScamalyticsUser, onChange = { onChange(settings.copy(keyScamalyticsUser = it.trim())) })
                RowDivider()
                InputSettingRow(title = "Scamalytics Key", value = settings.keyScamalyticsKey, onChange = { onChange(settings.copy(keyScamalyticsKey = it.trim())) })
                RowDivider()
                InputSettingRow(title = "IPinfo Token", value = settings.keyIpinfo, onChange = { onChange(settings.copy(keyIpinfo = it.trim())) })
            }

            // ---------------- 界面与维护 ----------------
            GroupHeader(tr(lang, "界面与维护", "Appearance & Logs"))
            GroupedCard {
                SegmentedSettingRow(
                    title = tr(lang, "主题", "Theme"),
                    options = listOf(
                        "light" to tr(lang, "浅色", "Light"),
                        "dark" to tr(lang, "深色", "Dark"),
                        "auto" to tr(lang, "跟随系统", "Auto"),
                    ),
                    selected = settings.theme,
                    onSelect = { onChange(settings.copy(theme = it)) },
                )
                RowDivider()
                SegmentedSettingRow(
                    title = tr(lang, "语言 / Language", "Language"),
                    options = LANG_OPTIONS.map { (id, label) ->
                        if (id == "system") id to tr(lang, label, "System") else id to label
                    },
                    selected = settings.lang,
                    onSelect = { onChange(settings.copy(lang = it)) },
                )
                RowDivider()
                SwitchSettingRow(
                    title = tr(lang, "记录运行日志", "Record logs"),
                    subtitle = tr(lang, "关闭后不再写日志（崩溃记录除外）；复制/分享在首页日志面板", "Copy/share in the home log panel"),
                    checked = settings.logEnabled,
                    onChange = { onChange(settings.copy(logEnabled = it)) },
                )
                RowDivider()
                SwitchSettingRow(
                    title = tr(lang, "内核详细日志", "Verbose core log"),
                    subtitle = tr(lang, "关闭时合并内核连接日志，排障时再打开", "Off: core connection logs merged; turn on to debug"),
                    checked = settings.verboseCoreLog,
                    onChange = { onChange(settings.copy(verboseCoreLog = it)) },
                )
                RowDivider()
                SwitchSettingRow(
                    title = tr(lang, "日志自动滚动", "Auto-scroll logs"),
                    subtitle = tr(lang, "关闭可冻结日志内容", "Pause updates for reading"),
                    checked = settings.logAutoScroll,
                    onChange = { onChange(settings.copy(logAutoScroll = it)) },
                )
                RowDivider()
                NavSettingRow(
                    title = tr(lang, "清空日志", "Clear logs"),
                    valueColor = MaterialTheme.colorScheme.error,
                    showChevron = false,
                    onClick = { clearLogsConfirm = true },
                )
            }

            Spacer(Modifier.height(28.dp))
        }
    }

    // ---------------- Bottom Sheets & Dialogs ----------------

    if (splitSheetOpen) {
        MinimalBottomSheet(
            title = tr(lang, "分应用代理", "Split tunneling"),
            onDismiss = { splitSheetOpen = false },
        ) {
            Column(modifier = Modifier.padding(horizontal = 16.dp)) {
                GroupedCard {
                    SegmentedSettingRow(
                        title = tr(lang, "模式", "Mode"),
                        options = listOf(
                            "off" to tr(lang, "关闭", "Off"),
                            "proxy" to tr(lang, "仅代理所选", "Proxy selected"),
                            "direct" to tr(lang, "所选直连", "Bypass selected"),
                        ),
                        selected = settings.splitMode,
                        onSelect = { onChange(settings.copy(splitMode = it)) },
                    )
                    RowDivider()
                    NavSettingRow(
                        title = tr(lang, "选择应用", "Select apps"),
                        value = tr(lang, "已选 $splitAppsCount 个", "$splitAppsCount selected"),
                        valueColor = if (splitMissingApps) MaterialTheme.colorScheme.error
                        else MaterialTheme.colorScheme.primary,
                        onClick = {
                            splitSheetOpen = false
                            onPickApps()
                        },
                    )
                }
            }
        }
    }

    if (rulesSheetOpen) {
        MinimalBottomSheet(
            title = tr(lang, "自定义规则", "Custom rules"),
            onDismiss = { rulesSheetOpen = false },
            actions = {
                HelpTipButton(
                    title = tr(lang, "规则语法", "Rule syntax"),
                    message = tr(
                        lang,
                        "一行一条：direct,域名 或 proxy,IP/CIDR；# 开头为注释。订阅模式与仅代理模式支持域名及 IP 规则，纯 VPN 模式按 IP/CIDR 网段执行。",
                        "One rule per line: direct,domain or proxy,IP/CIDR; # for comments. Subscription and Proxy enforce domains and IPs; VPN mode enforces IP/CIDR routes.",
                    ),
                    closeLabel = tr(lang, "知道了", "Got it"),
                )
            },
        ) {
            Column(modifier = Modifier.padding(horizontal = 16.dp)) {
                OutlinedTextField(
                    value = settings.ruleText,
                    onValueChange = {
                        onChange(settings.copy(ruleText = it))
                        EngineBridge.syncRules(ctx, settings.rulePolicy, it)
                    },
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 160.dp, max = 300.dp),
                    placeholder = { Text("direct,example.com\nproxy,1.2.3.0/24") },
                    shape = RoundedCornerShape(AppRadius.Control),
                    colors = OutlinedTextFieldDefaults.colors(
                        unfocusedBorderColor = MaterialTheme.colorScheme.outlineVariant,
                        focusedBorderColor = MaterialTheme.colorScheme.primary,
                    ),
                    textStyle = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                )
            }
        }
    }

    if (clearLogsConfirm) {
        AlertDialog(
            onDismissRequest = { clearLogsConfirm = false },
            title = { Text(tr(lang, "清空日志", "Clear logs")) },
            text = { Text(tr(lang, "确定清除界面日志与本地日志文件？", "Delete all runtime and saved log files?")) },
            confirmButton = {
                TextButton(onClick = {
                    clearLogsConfirm = false
                    onClearLogs()
                }) {
                    Text(tr(lang, "清空", "Clear"), color = MaterialTheme.colorScheme.error)
                }
            },
            dismissButton = {
                TextButton(onClick = { clearLogsConfirm = false }) {
                    Text(tr(lang, "取消", "Cancel"))
                }
            },
        )
    }

    if (resetWarpConfirm) {
        AlertDialog(
            onDismissRequest = { resetWarpConfirm = false },
            title = { Text(tr(lang, "重置 WARP 账号？", "Reset WARP account?")) },
            text = { Text(tr(lang, "会删除本机缓存的 WARP / MASQUE 设备账号，下次连接重新注册（可能需要几秒到几十秒）。", "Deletes cached WARP/MASQUE identities; next connect re-registers.")) },
            confirmButton = {
                TextButton(onClick = {
                    resetWarpConfirm = false
                    val n = EngineBridge.resetWarpAccount(ctx)
                    Toast.makeText(ctx, tr(lang, "已重置（删除 $n 个文件）", "Reset ($n files)"), Toast.LENGTH_SHORT).show()
                }) { Text(tr(lang, "重置", "Reset"), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton(onClick = { resetWarpConfirm = false }) { Text(tr(lang, "取消", "Cancel")) } },
        )
    }

    if (importSheet) {
        MinimalBottomSheet(
            title = tr(lang, "导入的 OpenVPN 配置", "Imported OpenVPN configs"),
            onDismiss = { importSheet = false },
            actions = {
                TextButton(onClick = {
                    importLauncher.launch(arrayOf("application/x-openvpn-profile", "application/octet-stream", "text/plain", "*/*"))
                }) { Text(tr(lang, "导入 .ovpn", "Import .ovpn")) }
            },
        ) {
            Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp)) {
                Text(
                    tr(lang, "可多选。配置需内联 <ca> 证书；若需要账号密码而文件里没有 <auth-user-pass> 块，先在下面填好再导入。选中一个 = 只用它；选「全部」= 按 UDP 优先依次尝试。",
                        "Multi-select. Needs inline <ca>. Fill user/pass below before importing if required."),
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Spacer(Modifier.height(8.dp))
                GroupedCard {
                    InputSettingRow(title = tr(lang, "用户名（可选）", "Username (optional)"), value = importUser, onChange = { importUser = it })
                    RowDivider()
                    InputSettingRow(title = tr(lang, "密码（可选）", "Password (optional)"), value = importPass, onChange = { importPass = it })
                }
                if (importMsg.isNotEmpty()) {
                    Spacer(Modifier.height(6.dp))
                    Text(importMsg, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
                }
                Spacer(Modifier.height(8.dp))
                GroupedCard {
                    SheetRegionRow(
                        label = tr(lang, "全部（UDP 优先依次尝试）", "All (UDP first)"),
                        code = "",
                        selected = settings.ovpnImportSel.isEmpty(),
                        onClick = {
                            val next = settings.copy(ovpnImportSel = "")
                            onChange(next); onReconnect(next)
                        },
                    )
                    imported.forEach { e ->
                        RowDivider()
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Box(Modifier.weight(1f)) {
                                SheetRegionRow(
                                    label = "${e.name} · ${e.proto.uppercase()} ${e.remote}:${e.port}" +
                                        if (e.needsAuth && !e.hasAuth) tr(lang, "（缺账号）", " (no auth)") else "",
                                    code = "",
                                    selected = settings.ovpnImportSel == e.id,
                                    onClick = {
                                        val next = settings.copy(ovpnImportSel = e.id)
                                        onChange(next); onReconnect(next)
                                    },
                                )
                            }
                            TextButton(onClick = {
                                com.xiaohe.vpn.ImportedOvpn.delete(ctx, e.id)
                                if (settings.ovpnImportSel == e.id) onChange(settings.copy(ovpnImportSel = ""))
                                importVersion++
                                EngineBridge.applyLSettings(ctx)
                            }) { Text(tr(lang, "删除", "Delete"), color = MaterialTheme.colorScheme.error) }
                        }
                    }
                }
                Spacer(Modifier.height(16.dp))
            }
        }
    }

    if (regionPicker) {
        val liveState by EngineBridge.state.collectAsStateWithLifecycle()
        val liveUpdateNote = if (regionUpdating) {
            liveState.logs.lastOrNull {
                it.contains("[psiphon]") || it.contains("Psiphon 地区")
            }?.substringAfter("] ")?.trim().orEmpty()
        } else ""
        PsiphonRegionSheet(
            lang = lang,
            locale = locale,
            selectedRegion = settings.exitRegion,
            regions = exitRegions,
            updating = regionUpdating,
            probing = regionProbing,
            updateNote = liveUpdateNote,
            errorNote = regionUpdateError,
            probes = regionProbes,
            logs = liveState.logs,
            onProbe = { probeRegions() },
            onUpdate = { updateRegions() },
            onCancel = {
                EngineBridge.note("[ui] 已停止 Psiphon 地区刷新/测延迟")
                runCatching { EngineBridge.cancelLongTask(ctx) }
                regionUpdateJob?.cancel()
                regionProbeJob?.cancel()
                EngineBridge.regionProbeListener = null
                regionUpdating = false
                regionProbing = false
            },
            onSelect = { region ->
                val next = settings.copy(exitRegion = region)
                onChange(next)
                onReconnect(next)
                regionPicker = false
            },
            onDismiss = { regionPicker = false },
        )
    }

    if (nodePicker) {
        val engineState by EngineBridge.state.collectAsStateWithLifecycle()
        val probeProgress = if (probing) {
            engineState.logs.lastOrNull { it.contains("握手测试 ") }
                ?: engineState.logs.lastOrNull { it.contains("[probe]") }
        } else null

        OpenVpnNodeSheet(
            lang = lang,
            locale = locale,
            nodes = nodes,
            subMode = settings.isSubscription,
            onBatchDownload = { candidates ->
                if (probing || refreshing || EngineBridge.longTaskRunning(ctx)) {
                    Toast.makeText(ctx, tr(lang, "已有节点任务在进行", "A node task is already running"), Toast.LENGTH_SHORT).show()
                } else if (EngineBridge.state.value.isBusy) {
                    Toast.makeText(ctx, tr(lang, "请先等待连接操作完成", "Wait for the connection operation to finish"), Toast.LENGTH_SHORT).show()
                } else {
                    val targets = candidates.take(3)
                    if (targets.isNotEmpty()) {
                        probing = true
                        probeJob = ovpnScope.launch {
                            try {
                                EngineBridge.note("[ui] 排行榜前 ${targets.size} 名批量实测下载（最多 3 个节点；受低并发、超时与流量上限约束）")
                                val results = withContext(Dispatchers.IO) {
                                    EngineBridge.testOpenVpnNodes(ctx, targets.map { it.id }, download = true)
                                }
                                if (results.isEmpty()) {
                                    EngineBridge.note("[ui] 批量下载未返回结果；保留已有历史")
                                } else {
                                    results.filter { it.ok && it.bps > 0 }.forEach { NodeSpeedStore.remember(ctx, it.id, it.bps) }
                                    EngineBridge.note("[ui] 批量下载完成：${results.size}/${targets.size} 个，${results.count { it.ok && it.bps > 0 }} 个拿到真实下载样本")
                                }
                            } catch (_: kotlinx.coroutines.CancellationException) {
                            } catch (t: Throwable) {
                                EngineBridge.note("[ui] 批量下载异常：${t.javaClass.simpleName}: ${t.message}")
                            } finally {
                                probing = false
                                nodeVersion++
                            }
                        }
                    }
                }
            },
            selectedCountry = settings.openvpnCountry,
            selectedNodeId = settings.openvpnNodeId,
            refreshing = refreshing,
            probing = probing,
            refreshNote = if (refreshing) {
                engineState.logs.lastOrNull { it.contains("[vpngate]") }
                    ?.substringAfter("[vpngate] ")?.trim().orEmpty()
            } else "",
            progress = probeProgress?.let { line ->
                val n = line.substringAfter("握手测试 ", "").substringBefore("：", "")
                if (n.isEmpty()) line.substringAfter("[probe] ").take(42) else n
            } ?: "",
            onCancel = {
                EngineBridge.note("[ui] 已停止节点测速/刷新（已测结果保留）")
                runCatching { EngineBridge.cancelLongTask(ctx) }
                probeJob?.cancel()
                refreshJob?.cancel()
                probing = false
                refreshing = false
                nodeVersion++
            },
            onProbe = { kind ->
                if (!probing && probeJob?.isActive != true) {
                    if (EngineBridge.state.value.isBusy) {
                        val msg = tr(lang, "正在连接或断开，请完成后再测速", "Busy connecting; wait before probing")
                        EngineBridge.note("[ui] $msg")
                        Toast.makeText(ctx, msg, Toast.LENGTH_SHORT).show()
                    } else if (EngineBridge.longTaskRunning(ctx)) {
                        // 引擎侧还有任务（弹窗关掉再打开时本地状态会丢，只有引擎知道
                        // 真实情况）。这时**不能**开新一轮，也不能清零已有进度。
                        val msg = tr(lang, "已有节点刷新或测速在进行，请等它结束", "A probe is already running")
                        EngineBridge.note("[ui] $msg")
                        Toast.makeText(ctx, msg, Toast.LENGTH_SHORT).show()
                    } else {
                        probing = true
                        probeJob = ovpnScope.launch {
                            try {
                                val cc = settings.openvpnCountry
                                val pinned = settings.openvpnNodeId
                                // L：三种测速范围 ——
                                //   all      小批握手抽样（默认 8、上限 32，不对整个节点库发起探测）
                                //   selected 测选中：选中的节点 / 选中的国家
                                //   next     翻批：下一批（每批 2×质量并发）还没测过的节点
                                val threads = settings.probeQualityThreads.coerceIn(1, 8)
                                val batch = if (kind == "auto") 1 else threads * (if (kind == "all") 4 else 2)
                                val scopeNodes = when (kind) {
                                    "selected" -> when {
                                        pinned.isNotEmpty() -> nodes.filter { it.id == pinned }
                                        cc.isNotEmpty() -> nodes.filter { it.cc == cc }
                                        else -> nodes
                                    }.sortedWith(vpnGateNodeOrder).take(batch)
                                    "auto" -> {
                                        val pool = if (cc.isNotEmpty()) nodes.filter { it.cc == cc } else nodes
                                        pool.filter { !it.hasProbe }.take(batch).ifEmpty { pool.sortedWith(vpnGateNodeOrder).take(batch) }
                                    }
                                    "next" -> {
                                        val pool = (if (cc.isNotEmpty()) nodes.filter { it.cc == cc } else nodes)
                                            .sortedWith(vpnGateNodeOrder)
                                        val untested = pool.filter { !it.hasProbe }
                                        if (untested.isNotEmpty()) untested.take(batch) else {
                                            val start = (probeBatch * batch).let { if (it >= pool.size) 0 else it }
                                            probeBatch = start / batch
                                            pool.drop(start).take(batch)
                                        }.also { probeBatch++ }
                                    }
                                    else -> nodes.sortedWith(vpnGateNodeOrder).take(batch)
                                }
                                val ids = scopeNodes.map { it.id }
                                if (ids.isEmpty()) {
                                    EngineBridge.note("[ui] 没有可测的节点，请先刷新节点列表")
                                    return@launch
                                }
                                val scopeText = when (kind) {
                                    "next" -> "翻批"
                                    "auto" -> "自动小批"
                                    "all" -> "有限抽样"
                                    else -> when {
                                        pinned.isNotEmpty() -> "当前节点"
                                        cc.isNotEmpty() -> "地区 ${countryDisplayName(cc)}"
                                        else -> "有限抽样"
                                    }
                                }
                                EngineBridge.note(
                                    if (kind == "auto") "[ui] 自动真实质量测试：1 个节点，OpenVPN 握手 + 下载"
                                    else "[ui] 开始小批握手抽样：${ids.size} 个节点（$scopeText，并发 $threads）；只握手，不测下载、不建系统 VPN"
                                )
                                val results = withContext(Dispatchers.IO) {
                                    if (kind == "auto") {
                                        scopeNodes.take(1).mapNotNull { EngineBridge.testOpenVpnDownload(ctx, it.id) }
                                    } else EngineBridge.testOpenVpnNodes(ctx, ids)
                                }
                                // 空结果 = 引擎拒绝（已有任务在跑）或调用失败。
                                // 这时**不能**写「本轮 0/N 个已测」—— 那行会把上一轮
                                // 的进度清零，看起来像刚测的全失败了（真机日志里
                                // 这行连刷十几次）。
                                if (results.isEmpty()) {
                                    EngineBridge.note("[ui] 本轮没有拿到结果（引擎忙或调用失败），保留上一轮进度")
                                    return@launch
                                }
                                var recorded = 0
                                results.forEach { r ->
                                    if (r.ok && r.bps > 0) {
                                        NodeSpeedStore.remember(ctx, r.id, r.bps)
                                        recorded++
                                    }
                                }
                                EngineBridge.note(
                                    "[ui] 本轮 ${results.size}/${ids.size} 个已测，" +
                                        "${results.count { it.ok }} 个能握手" +
                                        (if (recorded > 0) "，$recorded 个测到了速度" else "")
                                )
                            } catch (_: kotlinx.coroutines.CancellationException) {
                            } catch (t: Throwable) {
                                EngineBridge.note("[ui] 握手测速异常：${t.javaClass.simpleName}: ${t.message}")
                            } finally {
                                probing = false
                                nodeVersion++
                            }
                        }
                    }
                }
            },
            onRefresh = {
                if (!refreshing && !probing && refreshJob?.isActive != true) {
                    if (EngineBridge.state.value.isBusy) {
                        val msg = tr(lang, "正在连接或断开，请完成后再刷新", "Busy connecting; wait before refreshing")
                        EngineBridge.note("[ui] $msg")
                        Toast.makeText(ctx, msg, Toast.LENGTH_SHORT).show()
                    } else if (EngineBridge.longTaskRunning(ctx)) {
                        EngineBridge.note("[ui] 自动刷新已跳过：已有节点测速或刷新任务")
                    } else {
                        refreshing = true
                        refreshJob = ovpnScope.launch {
                            try {
                                val msg = withContext(Dispatchers.IO) {
                                    EngineBridge.refreshVPNGateNodes(ctx)
                                }
                                EngineBridge.note("[ui] $msg")
                            } catch (_: kotlinx.coroutines.CancellationException) {
                            } catch (t: Throwable) {
                                EngineBridge.note("[ui] 刷新节点异常：${t.javaClass.simpleName}: ${t.message}")
                            } finally {
                                refreshing = false
                                nodeVersion++
                            }
                        }
                    }
                }
            },
            onPickAuto = {
                val next = settings.copy(openvpnCountry = "", openvpnNodeId = "", openvpnNodeLabel = "")
                onChange(next)
                onReconnect(next)
                nodePicker = false
            },
            onPickCountry = { cc ->
                val next = settings.copy(openvpnCountry = cc, openvpnNodeId = "", openvpnNodeLabel = "")
                onChange(next)
                onReconnect(next)
                nodePicker = false
            },
            onPickNode = { n, slot ->
                val next = settings.copy(openvpnCountry = n.cc, openvpnNodeId = n.id, openvpnNodeLabel = slot)
                onChange(next)
                onReconnect(next)
                nodePicker = false
            },
            onTestDownload = { n ->
                if (probing || EngineBridge.longTaskRunning(ctx)) {
                    Toast.makeText(ctx, tr(lang, "已有测速在进行", "A probe is running"), Toast.LENGTH_SHORT).show()
                } else {
                    probing = true
                    probeJob = ovpnScope.launch {
                        try {
                            EngineBridge.note("[ui] 单节点测下载：${n.id}（握手 + 下载，只测这一个）")
                            val r = withContext(Dispatchers.IO) { EngineBridge.testOpenVpnDownload(ctx, n.id) }
                            if (r != null && r.ok && r.bps > 0) NodeSpeedStore.remember(ctx, r.id, r.bps)
                            val msg = when {
                                r == null -> tr(lang, "测下载失败（看日志）", "Download test failed")
                                !r.ok -> tr(lang, "握手失败：", "Handshake failed: ") + r.error.take(60)
                                r.bps > 0 -> "${n.id}：${NodeSpeedStore.text(r.bps)} · ${r.ms}ms"
                                else -> tr(lang, "握手成功但没测出速度", "Handshake ok, no speed")
                            }
                            EngineBridge.note("[ui] $msg")
                            Toast.makeText(ctx, msg, Toast.LENGTH_SHORT).show()
                        } finally {
                            probing = false
                            nodeVersion++
                        }
                    }
                }
            },
            onDismiss = { nodePicker = false },
        )
    }
}

@Composable
private fun PsiphonRegionSheet(
    lang: String,
    locale: Locale,
    selectedRegion: String,
    regions: List<String>,
    updating: Boolean,
    probing: Boolean,
    updateNote: String,
    errorNote: String,
    probes: Map<String, EngineBridge.PsiphonProbeUi>,
    logs: List<String>,
    onProbe: () -> Unit,
    onUpdate: () -> Unit,
    onCancel: () -> Unit,
    onSelect: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    // 测延迟完成后**默认按延迟排序**（用户 2026-11-28 要求）。
    //
    // 只在「测延迟结束后」排序，测的过程中保持传入顺序：边测边排会让行不停
    // 跳（刚跳到第一行，下一批又把它挤下去），用户根本点不准。
    // 没测过的排中间、失败的垫底 —— 与节点列表同一口径。
    val regionsSorted = remember(regions, probes, probing) {
        if (probing || probes.isEmpty()) {
            regions
        } else {
            regions.sortedWith(
                compareBy(
                    { cc: String ->
                        val p = probes[cc]
                        when {
                            p == null -> 1
                            p.ok -> 0
                            else -> 2
                        }
                    },
                    { cc: String -> probes[cc]?.ms ?: Long.MAX_VALUE },
                    { cc: String -> cc },
                )
            )
        }
    }
    MinimalBottomSheet(
        title = tr(lang, "出口地区", "Exit region"),
        onDismiss = onDismiss,
        actions = {
            if (updating || probing) {
                TextButton(
                    onClick = onCancel,
                    contentPadding = PaddingValues(horizontal = 8.dp),
                ) {
                    Text(tr(lang, "停止", "Stop"), color = MaterialTheme.colorScheme.error)
                }
            }
            TextButton(
                onClick = onProbe,
                enabled = !probing && !updating && regions.isNotEmpty(),
                contentPadding = PaddingValues(horizontal = 8.dp),
            ) {
                // 只测延迟（用户 2026-11-28 要求）：地区列表用来选落地国家，
                // 要的是「连上之后一跳多久」，不是下载带宽。
                Text(
                    if (probing) tr(lang, "测延迟中", "Probing")
                    else tr(lang, "测延迟", "Latency")
                )
            }
            TextButton(
                onClick = onUpdate,
                enabled = !updating && !probing,
                contentPadding = PaddingValues(horizontal = 8.dp),
            ) {
                Text(if (updating) tr(lang, "更新中", "Updating") else tr(lang, "更新", "Refresh"))
            }
        },
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp),
        ) {
            AnimatedVisibility(visible = probing || updating || errorNote.isNotEmpty() || regions.isEmpty()) {
                Row(
                    modifier = Modifier.padding(bottom = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (probing || updating) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(13.dp),
                            strokeWidth = 2.dp,
                            color = MaterialTheme.colorScheme.primary,
                        )
                        Spacer(Modifier.width(8.dp))
                    }
                    val statusText = when {
                        probing -> {
                            val line = logs.lastOrNull {
                                (it.contains("地区测延迟 ") || it.contains("地区测速 ")) && it.contains("/")
                            }.orEmpty()
                            val prog = when {
                                line.contains("地区测延迟 ") ->
                                    line.substringAfter("地区测延迟 ").substringBefore("：").trim()
                                line.contains("地区测速 ") ->
                                    line.substringAfter("地区测速 ").substringBefore("：").trim()
                                else -> ""
                            }
                            tr(lang, "测延迟中", "Probing") + if (prog.isNotEmpty()) "：$prog" else "…"
                        }
                        updating -> tr(lang, "更新中", "Refreshing") +
                            if (updateNote.isNotEmpty()) "：$updateNote" else "…"
                        errorNote.isNotEmpty() -> errorNote
                        else -> tr(lang, "暂无地区列表，请点右上角更新", "Empty list, tap Refresh")
                    }
                    Text(
                        statusText,
                        style = MaterialTheme.typography.labelMedium,
                        color = if (!updating && !probing && (errorNote.isNotEmpty() || regions.isEmpty())) {
                            MaterialTheme.colorScheme.error
                        } else {
                            MaterialTheme.colorScheme.primary
                        },
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 420.dp),
                shape = RoundedCornerShape(AppRadius.Card),
                color = MaterialTheme.colorScheme.surface,
                border = BorderStroke(0.6.dp, MaterialTheme.colorScheme.outlineVariant),
            ) {
                LazyColumn(modifier = Modifier.fillMaxWidth()) {
                    item(key = "auto") {
                        SheetRegionRow(
                            label = tr(lang, "自动选择", "Auto"),
                            code = "",
                            selected = selectedRegion.isEmpty(),
                            onClick = { onSelect("") },
                        )
                    }
                    items(regionsSorted, key = { it }) { cc ->
                        RowDivider()
                        val probe = probes[cc]
                        val extra = when {
                            probe == null -> ""
                            // 只显示延迟：地区测速不再测下载速度。
                            probe.ok -> "${probe.ms}ms"
                            else -> tr(lang, "失败", "Failed")
                        }
                        SheetRegionRow(
                            label = "${flagEmoji(cc)} ${countryDisplayName(cc, locale)}",
                            code = cc,
                            extra = extra,
                            extraError = probe != null && !probe.ok,
                            selected = cc == selectedRegion,
                            onClick = { onSelect(cc) },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun OpenVpnNodeSheet(
    lang: String,
    locale: Locale,
    nodes: List<VpnGateNode>,
    subMode: Boolean,
    selectedCountry: String,
    selectedNodeId: String,
    refreshing: Boolean,
    probing: Boolean,
    refreshNote: String,
    progress: String,
    onRefresh: () -> Unit,
    onProbe: (String) -> Unit,
    onBatchDownload: (List<VpnGateNode>) -> Unit,
    onCancel: () -> Unit,
    onTestDownload: (VpnGateNode) -> Unit,
    onPickAuto: () -> Unit,
    onPickCountry: (String) -> Unit,
    onPickNode: (VpnGateNode, String) -> Unit,
    onDismiss: () -> Unit,
) {
    var expanded by remember { mutableStateOf(selectedCountry) }
    val context = LocalContext.current
    var qualityMetric by remember { mutableStateOf(NodeQualityStore.Metric.OFFICIAL_SCORE) }
    var globalTopTen by remember { mutableStateOf(false) }
    var rankCountry by remember { mutableStateOf(selectedCountry.ifBlank { nodes.firstOrNull()?.cc.orEmpty() }) }
    var favoriteOnly by remember { mutableStateOf(false) }
    var showFilters by remember { mutableStateOf(false) }
    var showBlocked by remember { mutableStateOf(false) }
    var historyExpandedId by remember { mutableStateOf("") }
    var filterVersion by remember { mutableStateOf(0) }
    var minDownload by remember { mutableStateOf("") }
    var maxLatency by remember { mutableStateOf("") }
    var maxSessions by remember { mutableStateOf("") }
    var minSuccess by remember { mutableStateOf("") }
    var minStability by remember { mutableStateOf("") }
    var ipType by remember { mutableStateOf("") }
    val histories = remember(nodes, filterVersion, subMode) { nodes.associate { it.id to NodeQualityStore.samples(context, it.id, subMode) } }
    val currentCc = rankCountry.ifBlank { selectedCountry.ifBlank { nodes.firstOrNull()?.cc.orEmpty() } }
    val smartFilter = NodeQualityStore.Filter(
        country = currentCc.takeIf { !globalTopTen }.orEmpty(), ipType = ipType,
        minDownloadBps = minDownload.toLongOrNull()?.times(1024) ?: 0,
        maxLatencyMs = maxLatency.toIntOrNull() ?: 0,
        maxSessions = maxSessions.toIntOrNull() ?: -1,
        minSuccessPercent = minSuccess.toIntOrNull() ?: -1,
        minStabilityPercent = minStability.toIntOrNull() ?: -1,
    )
    val filteredNodes = remember(nodes, histories, globalTopTen, smartFilter, favoriteOnly, showBlocked, filterVersion) {
        NodeQualityStore.filter(nodes, histories, smartFilter).filter { n ->
            (showBlocked || !NodeQualityStore.isBlocked(context, n.id)) &&
                (!favoriteOnly || NodeQualityStore.isFavorite(context, n.id))
        }
    }
    // The country scope is already applied by smartFilter when globalTopTen is false.
    val filteredRanked = remember(filteredNodes, histories, qualityMetric) {
        NodeQualityStore.rank(filteredNodes, histories, qualityMetric)
    }
    val ranked = remember(filteredRanked) { filteredRanked.take(10) }
    val canBatchDownload = !probing && !refreshing && ranked.isNotEmpty()
    val browseNodes = remember(filteredNodes) { filteredNodes.sortedWith(vpnGateNodeOrder) }
    val groups = remember(browseNodes) {
        browseNodes.groupBy { it.cc }.entries.sortedBy { e ->
            e.value.filter { it.hasProbe && it.handshakeOk && it.probeBps > 0 }.minOfOrNull { it.handshakeMs }
                ?: (999_999 + e.value.minOf { it.displayLatencyMs.takeIf { l -> l > 0 } ?: 999_999 })
        }
    }
    var autoTest by remember { mutableStateOf(false) }
    var autoRefreshMinutes by remember { mutableStateOf(0) }
    val latestOnProbe by androidx.compose.runtime.rememberUpdatedState(onProbe)
    val latestOnRefresh by androidx.compose.runtime.rememberUpdatedState(onRefresh)
    androidx.compose.runtime.LaunchedEffect(autoTest) {
        while (autoTest) {
            kotlinx.coroutines.delay(30 * 60_000L)
            if (autoTest) latestOnProbe("auto")
        }
    }
    androidx.compose.runtime.LaunchedEffect(autoRefreshMinutes) {
        while (autoRefreshMinutes > 0) {
            kotlinx.coroutines.delay(autoRefreshMinutes * 60_000L)
            if (autoRefreshMinutes > 0) latestOnRefresh()
        }
    }

    MinimalBottomSheet(
        title = tr(lang, "OpenVPN 节点", "OpenVPN nodes"),
        onDismiss = onDismiss,
        actions = {
            if (probing || refreshing) {
                TextButton(
                    onClick = onCancel,
                    contentPadding = PaddingValues(horizontal = 8.dp),
                ) {
                    Text(tr(lang, "停止", "Stop"), color = MaterialTheme.colorScheme.error)
                }
            }
            val canProbe = !probing && !refreshing && nodes.isNotEmpty()
            TextButton(
                onClick = { onProbe("all") },
                enabled = canProbe,
                contentPadding = PaddingValues(horizontal = 6.dp),
            ) {
                Text(if (probing) tr(lang, "测速中", "Probing") else tr(lang, "测小批", "Test small batch"))
            }
            TextButton(
                onClick = { onProbe("selected") },
                enabled = canProbe,
                contentPadding = PaddingValues(horizontal = 6.dp),
            ) { Text(tr(lang, "测选中", "Test sel.")) }
            TextButton(
                onClick = { onProbe("next") },
                enabled = canProbe,
                contentPadding = PaddingValues(horizontal = 6.dp),
            ) { Text(tr(lang, "翻批", "Next batch")) }
            TextButton(
                onClick = onRefresh,
                enabled = !refreshing && !probing,
                contentPadding = PaddingValues(horizontal = 8.dp),
            ) {
                Text(if (refreshing) tr(lang, "刷新中", "Refreshing") else tr(lang, "刷新", "Refresh"))
            }
        },
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp),
        ) {
            Text(
                tr(lang, "sessions 是当前连接，totalUsers 是累计人数；VPNGate 未提供并发容量，在线负载未知，负载榜不可用，综合质量分因此数据不足。官方 Score/Uptime 与实测分开；握手失败不等于丢包。",
                    "sessions are current connections; totalUsers is cumulative. VPNGate provides no concurrency capacity, so load is unknown, its ranking is unavailable, and composite quality is insufficient. Official metrics are separate from probes; handshake failure is not packet loss."),
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(bottom = 6.dp),
            )
            Row(modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                TextButton(onClick = { globalTopTen = !globalTopTen }) { Text(if (globalTopTen) "全球范围" else "国家范围") }
                TextButton(onClick = {
                    val countries = nodes.map { it.cc }.distinct().sorted()
                    if (countries.isNotEmpty()) rankCountry = countries[(countries.indexOf(currentCc).coerceAtLeast(0) + 1) % countries.size]
                }) { Text("国家：${currentCc.ifBlank { "—" }}") }
                TextButton(onClick = { qualityMetric = NodeQualityStore.Metric.values()[(qualityMetric.ordinal + 1) % NodeQualityStore.Metric.values().size] }) {
                    Text("排行：${qualityMetricLabel(qualityMetric)}")
                }
                TextButton(onClick = { favoriteOnly = !favoriteOnly }) { Text(if (favoriteOnly) "仅收藏" else "全部") }
                TextButton(onClick = { showFilters = !showFilters }) { Text(if (showFilters) "收起筛选" else "筛选") }
            }
            Row(modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                TextButton(onClick = { autoTest = !autoTest }) { Text(if (autoTest) "自动测：开(30分/1节点)" else "自动测：关") }
                TextButton(
                    onClick = { onBatchDownload(ranked.take(3)) },
                    enabled = canBatchDownload,
                ) { Text("实测下载前 3") }
                TextButton(onClick = { autoRefreshMinutes = when (autoRefreshMinutes) { 0 -> 15; 15 -> 60; else -> 0 } }) {
                    Text(if (autoRefreshMinutes == 0) "自动刷新：关" else "自动刷新：${autoRefreshMinutes}分")
                }
                TextButton(onClick = {
                    val next = when (ipType) { "residential" -> "datacenter"; "datacenter" -> ""; else -> "residential" }
                    ipType = next
                }) { Text("IP类型：${ipType.ifBlank { "全部" }}") }
                TextButton(onClick = { showBlocked = !showBlocked }) { Text(if (showBlocked) "含黑名单" else "排除黑名单") }
            }
            Row(modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                TextButton(onClick = {
                    val text = NodeQualityStore.export(filteredNodes, histories, "json")
                    (context.getSystemService(android.content.Context.CLIPBOARD_SERVICE) as ClipboardManager)
                        .setPrimaryClip(ClipData.newPlainText("VPNGate JSON", text))
                    Toast.makeText(context, "JSON 已复制（${filteredNodes.size} 个）", Toast.LENGTH_SHORT).show()
                }) { Text("导出 JSON") }
                TextButton(onClick = {
                    val text = NodeQualityStore.export(filteredNodes, histories, "csv")
                    (context.getSystemService(android.content.Context.CLIPBOARD_SERVICE) as ClipboardManager)
                        .setPrimaryClip(ClipData.newPlainText("VPNGate CSV", text))
                    Toast.makeText(context, "CSV 已复制（${filteredNodes.size} 个）", Toast.LENGTH_SHORT).show()
                }) { Text("CSV") }
                TextButton(onClick = {
                    val text = NodeQualityStore.export(filteredNodes, histories, "txt")
                    (context.getSystemService(android.content.Context.CLIPBOARD_SERVICE) as ClipboardManager)
                        .setPrimaryClip(ClipData.newPlainText("VPNGate nodes", text))
                    Toast.makeText(context, "TXT 节点/IP 已复制（${filteredNodes.size} 个）", Toast.LENGTH_SHORT).show()
                }) { Text("TXT/IP") }
            }
            if (showFilters) {
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    OutlinedTextField(minDownload, { minDownload = it.filter(Char::isDigit) }, label = { Text("最低实测 KB/s") }, modifier = Modifier.weight(1f), singleLine = true)
                    OutlinedTextField(maxLatency, { maxLatency = it.filter(Char::isDigit) }, label = { Text("最高实测 ms") }, modifier = Modifier.weight(1f), singleLine = true)
                    OutlinedTextField(maxSessions, { maxSessions = it.filter(Char::isDigit) }, label = { Text("最多 sessions") }, modifier = Modifier.weight(1f), singleLine = true)
                }
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    OutlinedTextField(minSuccess, { minSuccess = it.filter(Char::isDigit).take(3) }, label = { Text("最低成功率 %") }, modifier = Modifier.weight(1f), singleLine = true)
                    OutlinedTextField(minStability, { minStability = it.filter(Char::isDigit).take(3) }, label = { Text("最低稳定性 %") }, modifier = Modifier.weight(1f), singleLine = true)
                    TextButton(onClick = { minDownload = ""; maxLatency = ""; maxSessions = ""; minSuccess = ""; minStability = ""; ipType = "" }) { Text("清除") }
                }
            }
            AnimatedVisibility(visible = probing || refreshing || nodes.isEmpty()) {
                Row(
                    modifier = Modifier.padding(bottom = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (probing || refreshing) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(13.dp),
                            strokeWidth = 2.dp,
                            color = MaterialTheme.colorScheme.primary,
                        )
                        Spacer(Modifier.width(8.dp))
                    }
                    val note = when {
                        probing -> tr(lang, "测速中", "Probing") +
                            if (progress.isNotEmpty()) "：$progress" else "…"
                        refreshing -> tr(lang, "刷新中", "Refreshing") +
                            if (refreshNote.isNotEmpty()) "：$refreshNote" else "…"
                        else -> tr(lang, "节点列表为空，请点右上角刷新", "Empty list, tap Refresh")
                    }
                    Text(
                        note,
                        style = MaterialTheme.typography.labelMedium,
                        color = if (nodes.isEmpty() && !probing && !refreshing) MaterialTheme.colorScheme.onSurfaceVariant
                        else MaterialTheme.colorScheme.primary,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            Surface(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 460.dp),
                shape = RoundedCornerShape(AppRadius.Card),
                color = MaterialTheme.colorScheme.surface,
                border = BorderStroke(0.6.dp, MaterialTheme.colorScheme.outlineVariant),
            ) {
                LazyColumn(modifier = Modifier.fillMaxWidth()) {
                    item(key = "auto") {
                        SheetRegionRow(
                            label = tr(lang, "自动选择", "Auto"),
                            code = "",
                            selected = selectedCountry.isEmpty() && selectedNodeId.isEmpty(),
                            onClick = onPickAuto,
                        )
                    }
                    item(key = "ranking-header") {
                        RowDivider()
                        Text(
                            "排行榜 · ${qualityMetricLabel(qualityMetric)} · 前 ${ranked.size} 名",
                            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                            style = MaterialTheme.typography.labelMedium,
                            color = MaterialTheme.colorScheme.primary,
                        )
                    }
                    if (ranked.isEmpty() && filteredNodes.isNotEmpty()) {
                        item(key = "empty-filter-result") {
                            Text(
                                when {
                                    qualityMetric == NodeQualityStore.Metric.LOWEST_LOAD -> "在线负载未知：VPNGate 未提供节点并发容量，无法排行"
                                    qualityMetric == NodeQualityStore.Metric.QUALITY -> "综合质量未知：缺少在线负载，无法计算或排序"
                                    else -> "当前范围没有具备该项真实数据的节点"
                                },
                                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                    if (ranked.isNotEmpty()) {
                        items(ranked, key = { "rank_${it.id}" }) { n ->
                            OpenVpnNodeRow(
                                slot = "#${(ranked.indexOf(n) + 1).toString().padStart(2, '0')} · ${rankValueLabel(n, qualityMetric, histories[n.id].orEmpty())}",
                                n = n,
                                lang = lang,
                                selected = n.id == selectedNodeId,
                                history = histories[n.id].orEmpty(),
                                historyExpanded = historyExpandedId == n.id,
                                onToggleHistory = { historyExpandedId = if (historyExpandedId == n.id) "" else n.id },
                                onClick = { onPickNode(n, slotOf(nodes, n)) },
                                onLongClick = { onTestDownload(n) },
                            )
                            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                                TextButton(onClick = { NodeQualityStore.toggleFavorite(context, n.id); filterVersion++ }) {
                                    Text(if (NodeQualityStore.isFavorite(context, n.id)) "★ 收藏" else "☆ 收藏")
                                }
                                TextButton(onClick = { NodeQualityStore.toggleBlocked(context, n.id); filterVersion++ }) {
                                    Text(if (NodeQualityStore.isBlocked(context, n.id)) "移出黑名单" else "黑名单")
                                }
                                TextButton(onClick = {
                                    (context.getSystemService(android.content.Context.CLIPBOARD_SERVICE) as ClipboardManager)
                                        .setPrimaryClip(ClipData.newPlainText("VPNGate IP", n.ip))
                                    Toast.makeText(context, "IP 已复制", Toast.LENGTH_SHORT).show()
                                }) { Text("复制 IP") }
                                TextButton(onClick = {
                                    (context.getSystemService(android.content.Context.CLIPBOARD_SERVICE) as ClipboardManager)
                                        .setPrimaryClip(ClipData.newPlainText("VPNGate node", n.id))
                                    Toast.makeText(context, "节点 ID 已复制", Toast.LENGTH_SHORT).show()
                                }) { Text("复制节点") }
                            }
                        }
                    }
                    item(key = "browse-header") {
                        RowDivider()
                        Text(
                            "当前筛选范围全部节点 · ${browseNodes.size}",
                            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                            style = MaterialTheme.typography.labelMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    if (filteredNodes.isEmpty()) {
                        item(key = "empty-browse-result") {
                            Text(
                                "没有符合当前筛选条件的节点",
                                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp),
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                    groups.forEach { (cc, list) ->
                        val open = expanded == cc
                        item(key = "hdr_$cc") {
                            RowDivider()
                            val usable = list.count { it.hasProbe && it.handshakeOk && it.probeBps > 0 }
                            val probed = list.count { it.hasProbe }
                            val responded = list.count { it.latencyMs > 0 }
                            val arrowRot by animateFloatAsState(
                                targetValue = if (open) 180f else 0f,
                                animationSpec = tween(200),
                                label = "ovpnCountryArrow",
                            )
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable { expanded = if (open) "" else cc }
                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    "${flagEmoji(cc)} ${countryDisplayName(cc, locale)}",
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = FontWeight.Medium,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    "${list.size}" + when {
                                        probed > 0 -> " · $usable ${tr(lang, "可用", "ok")}"
                                        responded > 0 -> " · $responded ${tr(lang, "响应", "ping")}"
                                        else -> ""
                                    },
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                                if (cc == selectedCountry && selectedNodeId.isEmpty()) {
                                    Spacer(Modifier.width(6.dp))
                                    Icon(
                                        Icons.Filled.Check,
                                        contentDescription = null,
                                        tint = MaterialTheme.colorScheme.primary,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                                Spacer(Modifier.width(4.dp))
                                Icon(
                                    Icons.Filled.ExpandMore,
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.onSurfaceVariant,
                                    modifier = Modifier
                                        .size(18.dp)
                                        .graphicsLayer { rotationZ = arrowRot },
                                )
                            }
                        }
                        if (open) {
                            item(key = "auto_$cc") {
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.45f)),
                                ) {
                                    SheetRegionRow(
                                        label = tr(
                                            lang,
                                            "自动选 ${countryDisplayName(cc, locale)}",
                                            "Auto (${countryDisplayName(cc, locale)})",
                                        ),
                                        code = "",
                                        selected = cc == selectedCountry && selectedNodeId.isEmpty(),
                                        onClick = { onPickCountry(cc) },
                                    )
                                }
                            }
                            val sorted = list
                            val slots = HashMap<String, Int>()
                            val numbered = sorted.map { n ->
                                val cls = classKeyOf(n.tier)
                                val next = (slots[cls] ?: 0) + 1
                                slots[cls] = next
                                n to ("$cc${classTagOf(cls)}" + next.toString().padStart(2, '0'))
                            }
                            items(numbered, key = { "node_${it.first.id}" }) { (n, slot) ->
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .background(MaterialTheme.colorScheme.surfaceVariant.copy(alpha = 0.45f)),
                                ) {
                                    OpenVpnNodeRow(
                                        slot = slot,
                                        n = n,
                                        lang = lang,
                                        selected = n.id == selectedNodeId,
                                        history = histories[n.id].orEmpty(),
                                        historyExpanded = historyExpandedId == n.id,
                                        onToggleHistory = { historyExpandedId = if (historyExpandedId == n.id) "" else n.id },
                                        onClick = { onPickNode(n, slot) },
                                        onLongClick = { onTestDownload(n) },
                                    )
                                    Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                                        TextButton(onClick = { NodeQualityStore.toggleFavorite(context, n.id); filterVersion++ }) {
                                            Text(if (NodeQualityStore.isFavorite(context, n.id)) "★ 收藏" else "☆ 收藏")
                                        }
                                        TextButton(onClick = { NodeQualityStore.toggleBlocked(context, n.id); filterVersion++ }) {
                                            Text(if (NodeQualityStore.isBlocked(context, n.id)) "移出黑名单" else "黑名单")
                                        }
                                        TextButton(onClick = {
                                            (context.getSystemService(android.content.Context.CLIPBOARD_SERVICE) as ClipboardManager)
                                                .setPrimaryClip(ClipData.newPlainText("VPNGate IP", n.ip))
                                            Toast.makeText(context, "IP 已复制", Toast.LENGTH_SHORT).show()
                                        }) { Text("复制 IP") }
                                        TextButton(onClick = {
                                            (context.getSystemService(android.content.Context.CLIPBOARD_SERVICE) as ClipboardManager)
                                                .setPrimaryClip(ClipData.newPlainText("VPNGate node", n.id))
                                            Toast.makeText(context, "节点 ID 已复制", Toast.LENGTH_SHORT).show()
                                        }) { Text("复制节点") }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SheetRegionRow(
    label: String,
    code: String,
    extra: String = "",
    extraError: Boolean = false,
    selected: Boolean = false,
    onClick: () -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            label,
            style = MaterialTheme.typography.bodyMedium,
            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
            color = if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
            modifier = Modifier.weight(1f),
        )
        if (extra.isNotEmpty()) {
            Text(
                extra,
                style = MaterialTheme.typography.labelSmall,
                color = if (extraError) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.primary,
            )
            Spacer(Modifier.width(8.dp))
        }
        if (code.isNotEmpty()) {
            Text(
                code,
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        if (selected) {
            Spacer(Modifier.width(6.dp))
            Icon(
                Icons.Filled.Check,
                contentDescription = null,
                tint = MaterialTheme.colorScheme.primary,
                modifier = Modifier.size(16.dp),
            )
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun OpenVpnNodeRow(
    slot: String,
    n: VpnGateNode,
    lang: String,
    selected: Boolean,
    history: List<NodeQualityStore.Sample>,
    historyExpanded: Boolean = false,
    onToggleHistory: () -> Unit = {},
    onClick: () -> Unit,
    onLongClick: () -> Unit = {},
) {
    val speedBps = if (n.probeBps > 0) n.probeBps else n.measuredBps
    val tail: String
    val tailColor: Color
    when {
        n.hasProbe && !n.handshakeOk -> {
            tail = tr(lang, "握手失败", "Handshake fail")
            tailColor = MaterialTheme.colorScheme.error
        }
        n.hasProbe && n.probeBps > 0 -> {
            tail = "实测 ${NodeSpeedStore.text(n.probeBps)} · 握手 ${n.handshakeMs}ms"
            tailColor = MaterialTheme.colorScheme.onSurface
        }
        n.hasProbe -> {
            tail = tr(lang, "测速失败", "Speed fail")
            tailColor = MaterialTheme.colorScheme.error
        }
        speedBps > 0 -> {
            tail = "实测 ${NodeSpeedStore.text(speedBps)} · ${tr(lang, "未测", "Untested")}"
            tailColor = MaterialTheme.colorScheme.onSurfaceVariant
        }
        else -> {
            tail = tr(lang, "未测", "Untested")
            tailColor = MaterialTheme.colorScheme.onSurfaceVariant
        }
    }

    val stats = NodeQualityStore.stats(n, history)
    val lastCheck = history.maxOfOrNull { it.at }?.let {
        java.text.SimpleDateFormat("MM-dd HH:mm", Locale.getDefault()).format(java.util.Date(it))
    } ?: "无实测"
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .combinedClickable(onClick = onClick, onLongClick = onLongClick)
            .padding(horizontal = 20.dp, vertical = 9.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                slot,
                style = MaterialTheme.typography.labelMedium,
                modifier = Modifier.weight(1f),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                color = when (n.tier) {
                    "confirmed" -> Color(0xFF15803D)
                    "suspected" -> Color(0xFFB45309)
                    else -> MaterialTheme.colorScheme.onSurfaceVariant
                },
            )
            Spacer(Modifier.width(8.dp))
            Text(tail, style = MaterialTheme.typography.labelSmall, maxLines = 1, textAlign = TextAlign.End, color = tailColor)
            if (selected) {
                Spacer(Modifier.width(6.dp))
                Icon(Icons.Filled.Check, contentDescription = null, tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(15.dp))
            }
        }
        Text(
            "官方 Ping=${n.pingMs}ms Speed=${n.speedBps} bit/s Score=${n.officialScore} uptime=${n.officialUptimeSeconds}s totalUsers累计=${n.totalUsers} sessions当前=${n.sessions} 在线负载=未知 traffic=${n.totalTraffic}  |  " +
                "实测质量 ${stats.quality?.let { "$it/100" } ?: "数据不足"} · 样本 ${stats.count} · 成功率 ${stats.successPercent?.let { "$it%" } ?: "数据不足"} · 稳定性 ${stats.stabilityPercent?.let { "$it%" } ?: "数据不足"} · $lastCheck",
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            "IP 类型 ${n.cls} (${n.classEvidence}) · ip-api ${if (n.ipApiSeen) "ASN=${n.ipApiAs} ISP=${n.ipApiIsp} host=${n.ipApiHosting} mobile=${n.ipApiMobile} proxy=${n.ipApiProxy} verdict=${n.ipApiVerdict.ifBlank { "unknown" }}" else "未返回"} · " +
                "ipwho.is ${if (n.ipWhoSeen) "ASN=${n.ipWhoAsn} ISP=${n.ipWhoIsp} type=${n.ipWhoType} host=${n.ipWhoHosting} VPN=${n.ipWhoVpn} proxy=${n.ipWhoProxy} Tor=${n.ipWhoTor}" else "未返回"} · packet loss unknown",
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        TextButton(onClick = onToggleHistory, contentPadding = PaddingValues(0.dp)) {
            Text(if (historyExpanded) "收起趋势" else "历史趋势 (${history.size})")
        }
        if (historyExpanded) NodeQualityTrend(history)
    }
}

@Composable
private fun NodeQualityTrend(history: List<NodeQualityStore.Sample>) {
    if (history.isEmpty()) {
        Text("暂无真实实测历史；ICMP 延迟/丢包未知", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        return
    }
    val stamp = remember { java.text.SimpleDateFormat("MM-dd HH:mm:ss", Locale.getDefault()) }
    Column(modifier = Modifier.padding(start = 8.dp, bottom = 6.dp)) {
        history.sortedByDescending { it.at }.forEach { sample ->
            val measured = if (!sample.success) {
                "握手失败 · 延迟未知 · 下载未知"
            } else {
                "握手 ${sample.handshakeMs.takeIf { it > 0 }?.let { "${it}ms" } ?: "未知"} · " +
                    "下载 ${sample.downloadBps.takeIf { it > 0 }?.let { NodeSpeedStore.text(it) } ?: "未测"}"
            }
            Text(
                "${stamp.format(java.util.Date(sample.at))} · $measured",
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

private fun qualityMetricLabel(metric: NodeQualityStore.Metric): String = when (metric) {
    NodeQualityStore.Metric.QUALITY -> "质量分（负载数据不足）"
    NodeQualityStore.Metric.FEWEST_USERS -> "当前 sessions 少"
    NodeQualityStore.Metric.FASTEST_DOWNLOAD -> "实测下载快"
    NodeQualityStore.Metric.LOWEST_LATENCY -> "实测延迟低"
    NodeQualityStore.Metric.UPTIME -> "官方在线时长"
    NodeQualityStore.Metric.OFFICIAL_SCORE -> "官方 Score"
    NodeQualityStore.Metric.SUCCESS_RATE -> "实测握手成功率"
    NodeQualityStore.Metric.STABILITY -> "实测稳定性"
    NodeQualityStore.Metric.LOWEST_LOAD -> "在线负载（未知）"
}

private fun rankValueLabel(
    node: VpnGateNode,
    metric: NodeQualityStore.Metric,
    history: List<NodeQualityStore.Sample>,
): String {
    val stats = NodeQualityStore.stats(node, history)
    return when (metric) {
        NodeQualityStore.Metric.QUALITY -> "质量 ${stats.quality ?: "未知"}"
        NodeQualityStore.Metric.FEWEST_USERS -> "${node.sessions} sessions"
        NodeQualityStore.Metric.FASTEST_DOWNLOAD -> history
            .filter { it.success && it.downloadBps > 0 }
            .maxOfOrNull { it.downloadBps }
            ?.let { NodeSpeedStore.text(it) } ?: "未知"
        NodeQualityStore.Metric.LOWEST_LATENCY -> history
            .filter { it.success && it.handshakeMs > 0 }
            .minOfOrNull { it.handshakeMs }
            ?.let { "${it}ms" } ?: "未知"
        NodeQualityStore.Metric.UPTIME -> "${node.officialUptimeSeconds}s"
        NodeQualityStore.Metric.OFFICIAL_SCORE -> "Score ${node.officialScore}"
        NodeQualityStore.Metric.SUCCESS_RATE -> "成功率 ${stats.successPercent ?: "未知"}%"
        NodeQualityStore.Metric.STABILITY -> "稳定性 ${stats.stabilityPercent ?: "未知"}%"
        NodeQualityStore.Metric.LOWEST_LOAD -> "未知"
    }
}

private fun openvpnSummary(
    s: AppSettings,
    nodes: List<VpnGateNode>,
    lang: String,
    locale: Locale,
): String {
    if (s.openvpnNodeId.isNotEmpty()) {
        val node = nodes.firstOrNull { it.id == s.openvpnNodeId }
        return if (node != null) slotOf(nodes, node) else s.openvpnNodeLabel.ifEmpty { s.openvpnNodeId }
    }
    if (s.openvpnCountry.isNotEmpty()) {
        return "${flagEmoji(s.openvpnCountry)} ${countryDisplayName(s.openvpnCountry, locale)}"
    }
    return if (nodes.isEmpty()) tr(lang, "待刷新", "Empty") else tr(lang, "自动 (${nodes.size})", "Auto (${nodes.size})")
}

private fun rulePolicyLabel(policy: String, lang: String): String = when (policy) {
    "bypass-cn" -> tr(lang, "绕过大陆", "Bypass CN")
    "blacklist" -> tr(lang, "黑名单", "Blacklist")
    else -> tr(lang, "全局", "Global")
}

private fun rulePolicySubtitle(policy: String, mode: String, subscription: Boolean, lang: String): String {
    val domainCapable = mode == "proxy" || subscription
    return when (policy) {
        "bypass-cn" -> if (domainCapable) tr(lang, "大陆域名与网段直连", "CN domains & IPs direct")
        else tr(lang, "大陆网段直连", "CN IPs direct")
        "blacklist" -> tr(lang, "仅规则匹配走隧道", "Matched rules only")
        else -> tr(lang, "全部流量走隧道", "All traffic via tunnel")
    }
}

private fun slotOf(nodes: List<VpnGateNode>, node: VpnGateNode): String {
    val sameClass = nodes
        .filter { it.cc.equals(node.cc, ignoreCase = true) && it.tier == node.tier }
        .sortedWith(
            compareBy(
                { if (it.hasMeasuredLatency) 0 else 1 },
                { it.latencyMs.takeIf { l -> l > 0 } ?: it.pingMs },
            )
        )
    val idx = sameClass.indexOfFirst { it.id == node.id }
    val num = if (idx >= 0) (idx + 1).toString().padStart(2, '0') else "??"
    return node.cc + classTagOf(node.tier) + num
}

private fun classKeyOf(tier: String): String = tier

private fun classTagOf(tier: String): String = com.xiaohe.vpn.tierLabel(tier)

const val LOG_TAIL = 40
