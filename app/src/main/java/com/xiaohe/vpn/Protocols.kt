package com.xiaohe.vpn

/**
 * 协议清单。id 与电脑版 `flags.go` 里的常量**逐字一致**（wg / awg / masque /
 * masque-h2 / wwarp / masque-x2），顺序也与电脑版首页那一排磁贴相同。
 *
 * 六种现在引擎侧都有实现（分派入口 warp/session.go 的 Dial）：WG / AWG 是最基本的
 * 两条，MASQUE 系走 CONNECT-IP（HTTP/3 或 HTTP/2），wwarp 是 WARP 套 WARP，
 * masque-x2 是 MASQUE(HTTP/3) 套 MASQUE(HTTP/3)（外层用独立登记的第二套设备）。
 * 全部可选；连不上时引擎会把具体原因写进运行日志，而不是静默失败。
 */
data class ProtoOption(
    val id: String,
    val label: String,
    val ready: Boolean,
    /** 中文名（L：界面默认中文）。 */
    val zh: String = label,
    /** 一句话用法提示。 */
    val hint: String = "",
)

val PROTOCOLS: List<ProtoOption> = listOf(
    ProtoOption("wg", "WireGuard", true, "WireGuard（日常首选）", "速度最快、最省电；日常上网先用它"),
    ProtoOption("awg", "AmneziaWG", true, "AWG 混淆 WireGuard", "WG 被干扰/连不上时换它（带握手混淆）"),
    ProtoOption("masque", "MASQUE", true, "MASQUE（HTTP/3）", "AWG 也不行时用：伪装成 HTTP/3 流量"),
    ProtoOption("masque-h2", "MASQUE (HTTP/2)", true, "MASQUE HTTP/2", "UDP 被封时用：走 TCP/443"),
    ProtoOption("masque-x2", "MASQUE X2", true, "MASQUE 双层（X2）", "MASQUE 套 MASQUE，换出口 IP 用；较慢"),
    ProtoOption("wwarp", "WARP-in-WARP", true, "WARP 套 WARP（GOOL）", "两层 WARP，出口 IP 与普通 WARP 不同；较慢"),
)

/** 最终出口（最后一跳）的说明。 */
data class EgressOption(val id: String, val zh: String, val hint: String)

val EGRESS_OPTIONS: List<EgressOption> = listOf(
    EgressOption("direct", "WARP 直出", "前置隧道直接上网（Cloudflare IP）"),
    EgressOption("psiphon", "Psiphon", "叠加赛风，可选国家；AI 服务常用"),
    EgressOption("openvpn", "OpenVPN（VPN Gate）", "叠加 VPN Gate 节点，国家锁定；家宽/注册用"),
    EgressOption("ovpn-import", "导入的 .ovpn", "用你自己导入的 OpenVPN 配置作出口"),
)

/** 快速指南（首页协议面板底部）。 */
const val QUICK_GUIDE_ZH = "日常 → WireGuard；WG 不通 → AWG → MASQUE；" +
    "AI 服务 → WG/AWG + Psiphon；注册账号 / 要家宽 IP → WG/AWG/MASQUE + OpenVPN（或导入的 .ovpn）。"

fun protoLabel(id: String): String =
    PROTOCOLS.firstOrNull { it.id == id }?.label ?: id.uppercase()
