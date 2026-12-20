# L for Android — build notes

Fork of hezhanleiok/xehn branch `xehn-android` (upstream 0.2.114, versionCode 117), personal use.

## Toolchain (aarch64 Debian host, rebuilt 2026-12-20)
- JDK: apt `openjdk-21-jdk-headless` (/usr/lib/jvm/java-21-openjdk-arm64). AGP 8.7.3 OK with JDK 21.
- aapt2: apt `aapt` → `/usr/bin/aapt2` (2.19-debian), set in `~/.gradle/gradle.properties`
  `android.aapt2FromMavenOverride=/usr/bin/aapt2`; proxy creds also there (systemProp.http(s).proxy*).
- Android SDK: /tmp/tools/sdk -> /workspace/work/.ltools/sdk (platform-35 r02 zip, build-tools 34 zip
  renamed to 34.0.0; sdkmanager can't fetch through the auth proxy, so zips via curl).
- Go 1.26.3 linux-arm64 at /tmp/tools/go. GOPATH/GOMODCACHE=/workspace/work/.ltools/gopath.
- gomobile: x/mobile v0.0.0-20260908204917-8b95e45f8d3e, patched `cmd/gomobile/env.go archNDK()`
  to map linux/arm64 -> "linux-x86_64" (NDK has no arm64 host build).
- NDK: r27c, only sysroot + lib/clang/18 (builtins, libunwind, headers) extracted; `bin/clang`, `bin/clang++`
  are wrapper scripts calling Debian clang-19 with `-resource-dir`, `--sysroot`, `-fuse-ld=lld --rtlib=compiler-rt
  --unwindlib=libunwind`. llvm-* symlinked to Debian's *-19.
- env: `. /tmp/tools/env.sh`. /tmp and / overlay are RAM-backed (~8 GB shared with other jobs):
  gobind needs ~3 GB → GOGC=30 GOMEMLIMIT=2600MiB in tools/build-engine.sh.

## Build
1. `tools/build-engine.sh` → app/libs/engine.aar (arm64 + arm)
2. `./gradlew :app:assembleRelease` → signed with keystore/ (see below)

- / and /tmp are a ~6.3 GB RAM-backed overlay shared with other jobs: TMPDIR/GOTMPDIR/GOCACHE live on
  /workspace/work/.ltools (slow JuiceFS but no ENOSPC); only GOMODCACHE stays in /tmp/gomod (go list on
  JuiceFS took >6 min).

## Signing
- keystore: keystore/l-release.p12 (PKCS12), alias `l`, store/key password: see keystore/keystore.properties (not in repo)
  (also in keystore/keystore.properties, read by app/build.gradle.kts).
- cert SHA-256: A4:C4:9D:15:15:A9:15:27:AC:DD:CD:24:9E:12:8D:51:A2:89:D5:BF:D9:E6:B2:98:2C:B6:F6:60:3C:41:6A:8F

## Engine changes (tools/l_engine_patch.py + engine/l_ext.go)
- SetImportedOVPN(json), VPNGateNodeConfig falls back to imported (imp-*) configs; inline <auth-user-pass>.
- SetProbeTuning(refresh=24, quality=16); TestOpenVPNNodesEx(ids, subMode, withSpeed): batch = handshake only.
- nativeEgressAltCount 2→4 and raceNativeOpenVPNEgress: 5 relays warmed up in parallel, first wins.

## App changes
- applicationId com.l.vpn, label L, versionName 1.0.0 (code 1), arm64-v8a + armeabi-v7a, release signing.
- Icon: white bg + blue bold L (adaptive vector + legacy PNG), header "L" in primary blue.
- About: removed upstream repo/issue links and Update page; Privacy link removed; bundled
  assets/licenses/{THIRD_PARTY_NOTICES.txt,GPL-3.0.txt} viewable offline.
- Node sheet: 一键测速 / 测选中 / 翻批, long-press = single-node download test, tap = switch + reconnect.
- Strict tiers 确认家宽/疑似家宽/非家宽 (EngineBridge.residentialTier).
- Imported .ovpn (ImportedOvpn.kt, SAF multi-select), egress option 「导入」.
- Port preference (default 443,1194) after UDP-first; race group 3→5.
- Logs: on/off switch, cap 512 KB→8 MB, UI ring 250→1000 lines.
- WARP account reset button; IP check page (IpCheck.kt / IpCheckScreen.kt).

## Build quirks found 2026-12-20
- Linking on JuiceFS is pathological (Go linker mmaps go.o/a.out → stuck in folio_wait for 10+ min).
  tools/build-engine.sh now honours `LTMP=/tmp/ltmp` for TMPDIR/GOTMPDIR of the bind only (~600 MB on /tmp
  for both ABIs); GOCACHE stays on JuiceFS. Use: `LTMP=/tmp/ltmp tools/build-engine.sh`, then `rm -rf /tmp/ltmp/*`.
  Full bind with warm GOCACHE: ~6 min, both ABIs in parallel, no OOM.
- Debian aapt2 2.19 can't read android-35 android.jar ("RES_TABLE_TYPE_TYPE entry offsets overlap" – API 35
  compact res tables) → compileSdk lowered to 34 (platform-34-ext7_r03 added to the SDK via curl).
  targetSdk stays 35; all deps (core 1.13.1, activity 1.9.3, lifecycle 2.8.7, compose BOM 2024.10.01) accept 34.
  With a newer aapt2 (x86_64 host / maven aapt2) compileSdk can go back to 35.
- `chmod +x gradlew` was needed. Gradle run: `/workspace/work/.ltools/rungradle.sh` (no daemon, 2 workers,
  in-process Kotlin) → log /tmp/tools/gradle.log; ~8 min cold, peaks ~7.4 GB used system-wide during R8.
- Removed stray empty top-level EngineBridge.kt (0 bytes; real one is app/src/main/java/com/xiaohe/vpn/).

## Runtime gaps (not build errors)
- assets/psiphon/client.config is NOT present (gitignored credential, see docs/credentials/README.md) → APK has
  only the Psiphon seed datastore; Psiphon egress will log "缺少 assets/psiphon/client.config" until it's added.
- assets/account.json not bundled → WARP registers on first connect.

## Progress
- [x] toolchain
- [x] engine.aar built 2026-12-20 (arm64-v8a + armeabi-v7a, no Go errors; all EngineBridge methods exported)
- [x] :app:assembleRelease OK — Kotlin compiled with no errors, nothing stubbed (2 deprecation warnings: allNetworks)
- [x] dist/L-android.apk (v2-signed, cert SHA-256 matches above), dist/L-android-src.zip
- [ ] device testing (not possible on this host)

## Changelog 2026-12-20 (home screen additions, arm64-only)
- ui/HomeScreen.kt `LogBottomSheet`: third action 「清空」/Clear (DeleteOutline) after 分享 → confirm dialog
  (same strings as Settings → 日志 → 清空日志) → `EngineBridge.clearLogs()`; also clears the home screen's frozen
  log snapshot when auto-scroll is off. Settings' 清空日志 unchanged.
- ui/HomeScreen.kt: new `IpCheckEntryBar` row card (GroupedCard, Icons.Filled.Policy, 「IP 检测」, chevron, no count)
  under `LogSummaryBar` with a 12.dp spacer; `HomeScreen(onOpenIpCheck)` param, wired in MainActivity to
  `onNavigate(Page.IpCheck)`. Menu entry unchanged.
- app/build.gradle.kts: ndk abiFilters = arm64-v8a only (target device Redmi K20 Pro). engine.aar still holds
  armeabi-v7a; the armv7 .so is dropped at packaging. APK ~170 MB → ~94 MB.
- Host was reset: reinstalled via apt openjdk-21-jdk-headless, aapt, apksigner; /tmp/tools/env.sh recreated
  (JAVA_HOME, ANDROID_HOME=/tmp/tools/sdk → .ltools/sdk symlink, GRADLE_USER_HOME=.ltools/gradle). Go not reinstalled.

## Changelog 2026-12-20 (core log noise filter)
- engine/subout/logfilter.go (new) `coreLogFilter`: Allow(level, msg) + 10 s failure aggregator (Flush/summary).
  Default (verbose off): mihomo DEBUG/INFO per-connection chatter dropped ([DNS]/[DNS Server]/[Rule]/[TCP]/[UDP]/
  [ICMP]/[Process]/[Metadata*]/[Sniffer]/ShadowTLS/XTLS/REALITY …); DEBUG only keeps handshake/[TUN]/listening/
  stop/shutdown/error/fail lines; per-connection dial failures (`[TCP]/[UDP] dial … error:`, bare `dial tcp …`
  continuation lines, per-packet UDP/ICMP/Metadata warnings) are counted by reason and emitted as one line per
  10 s while failures occur: `[内核] 10 秒内 N 个连接失败：connection refused ×a、timeout ×b（例：host:443）`.
  ERROR/FATAL and other WARNINGs always pass. Verbose on = old behaviour. Tests: logfilter_test.go.
- engine/subout/mihomo.go: package `coreFilter`, `SetVerboseLog(bool)`; startLogPump calls coreFilter.Allow
  before forwarding. Checked consumers first: nothing in Go or Kotlin parses `[mihomo]` lines (only
  [psiphon]/[probe]/[vpngate] in SettingsScreen, Psiphon's own notice handler, error-string checks on Go errors),
  so filtering in the pump is safe for engine.go 948/996/1037 and egress_native_warp_openvpn.go:199.
- engine/l_ext.go: `(*Engine).SetVerboseCoreLog(bool)` (gomobile → Engine_.setVerboseCoreLog).
- AppSettings.kt `verboseCoreLog` (pref "verboseCoreLog", default false); EngineBridge.applyLSettings pushes it
  (startup + every settings change); SettingsScreen 日志 section: switch 「内核详细日志」/"Verbose core log",
  hint 「关闭时合并内核连接日志，排障时再打开」, directly under 记录运行日志.
- Build quirks (host reset again): JuiceFS hides directories named `*.git` → gitlab.com/yawning/bsaes.git
  extracted empty → "does not contain package ct64". /tmp/tools/env.sh now sets GOMODCACHE=/tmp/gomod (~800 MB
  RAM), GOPROXY=file://…/.ltools/gopath/pkg/mod/cache/download,https://proxy.golang.org,direct, GOFLAGS=-modcacherw.
  NDK clang wrapper needs `/usr/bin/clang`, `ld.lld` (apt clang-19 lld-19 llvm-19 + symlinks) and
  `/tmp/tools/android-ndk-r27c` → .ltools symlink. engine.aar now arm64-only (TARGET=android/arm64).
