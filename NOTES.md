# L (Windows) — fork notes

Fork of hezhanleiok/xehn main @ 4991a5b (1.1.66). Personal-use build.
Toolchain: Go 1.26.3 linux/arm64 at /tmp/tools/go (sandbox is aarch64), cross-compiled GOOS=windows GOARCH=amd64 CGO_ENABLED=0.
Baseline upstream build compiled cleanly (33 MB) before any change.

## Findings before changes (already present upstream)
- Window is already resizable (adaptive layout; min 880x560 logical, WM_GETMINMAXINFO clamp). Task brief's "fixed 1080x700" is out of date.
- Light theme already default (defaultSettings Theme=themeLight).
- All six first-hop modes exist: wg, awg, masque (H3), masque-h2, masque-mm (X2), wwarp (GOOL).
- Exits: Psiphon, OpenVPN (VPN Gate) exist. Imported .ovpn did not.
- Self-update is click-only already (upd:check / upd:install buttons); nothing checks at startup.
- DNS leak protection: settings.normalize forces DNSLeak=true; TUN DNS guard; see ENGINEERING-NOTES §2.
- Remote control: control.go fetched raw.githubusercontent.com/hezhanleiok/xehn/main/control.json at startup + every 15 min, keyed on MachineGuid-derived code; blocked connect when listed.

## Change log (this fork)
(see bottom; appended as work proceeds)

### 2026-12-20 — home clear-log / IP check request: no code change
- Home page (gui_page_home_windows.go `paintHome`) has no run-log area: the run log lives only on the 日志 page,
  which already has 「清空日志」 (`logclear`, gui_page_logs_windows.go `paintLogActions`).
- Home already has an 「IP检测」 chip on the exit-IP tile (`paintInfoCard`, spot `ipcheck` → `runIPCheck`,
  gui_lfork_windows.go), shown whenever an IP is known.
- Adding either would mean re-laying out the home page, which the user ruled out → L.exe / zips not rebuilt.

### 2026-12-20 — core log noise filter (「内核详细日志」)
- corelogfilter.go (new, no build tag; same logic as Android engine/subout/logfilter.go, helpers prefixed `cl`):
  `coreLogFilter.Allow(level, msg)` + 10 s dial-failure aggregator. Off (default): mihomo DEBUG/INFO
  per-connection chatter dropped ([DNS]/[Rule]/[TCP]/[UDP] success lines, DNS exchange …); per-connection dial
  failures (`[TCP]/[UDP] dial … error:`, bare `dial tcp …` continuation lines with no level=, per-packet UDP/ICMP/
  Metadata warnings) folded into at most one line per 10 s:
  `[内核] 10 秒内 N 个连接失败：connection refused ×a、timeout ×b（例：host:443）` (lv=warning). ERROR/FATAL and
  other warnings pass. On = everything forwarded. Tests: corelogfilter_test.go (package doesn't build on linux,
  so they were run on a copy of the two files; `GOOS=windows go test -c` compiles).
- gui_native_windows.go connect tee: filter applied after parseCoreLine, i.e. only to the panel copy. coreTap
  (TUN-failure detection), core.log (full per-session copy) and the xehn.log [core] error mirror still see every
  raw line. Sets verbose from settings and points `coreLogEmit` at the panel at each connect.
- gui_lfork_windows.go: `logverbose` action (toggles, saves without setDirty since it applies live, logs a
  one-line note) + `coreLogEmit` / `coreLogFilterUI` globals.
- settings.go: `VerboseCoreLog bool json:"verbose_core_log,omitempty"` (default false).
- gui_page_logs_windows.go paintLogActions: new toggle button 「内核详细日志：关/开」 right after 「记录：开/关」
  (same button style, primary when on). On a window too narrow for the row next to the tabs it falls back to
  「详细：关/开」. gui_i18n_windows.go: EN strings.
- gofmt -w on the touched files also normalised pre-existing whitespace in gui_i18n/gui_lfork/gui_native/settings.
- Build (aarch64 host): `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui
  -X main.version=1.0.0 -X main.windowsGUIBuild=1 -X main.buildStamp=20261220103423"` with the existing
  rsrc_windows_amd64.syso; GOMODCACHE=/tmp/gomod (see /tmp/tools/env.sh). dist/L/L.exe replaced, portable zip
  re-zipped with the identical entry list.
