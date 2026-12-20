#!/bin/bash
# Build app/libs/engine.aar on Linux (incl. aarch64 hosts with the clang wrapper NDK, see NOTES.md)
set -euo pipefail
. /tmp/tools/env.sh
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT/engine"
TARGET=${TARGET:-android/arm64,android/arm}
rm -f "$ROOT/app/libs/engine.aar"
TMPDIR=${LTMP:-$TMPDIR} GOTMPDIR=${LTMP:-$GOTMPDIR} GOGC=30 GOMEMLIMIT=2600MiB gomobile bind -javapkg=com.xiaohe -target="$TARGET" -androidapi=24 -ldflags='-w -s' \
  -tags=cmfa,with_gvisor -o "$ROOT/app/libs/engine.aar" ./
cd "$ROOT/app/libs"; rm -rf /tmp/aarchk; mkdir /tmp/aarchk; unzip -q engine.aar -d /tmp/aarchk
unzip -q -o /tmp/aarchk/classes.jar -d /tmp/aarchk/cls
SIG=$(javap -classpath /tmp/aarchk/cls com.xiaohe.engine.Engine_)
for m in connect disconnect statusJSON setTunFD versionString logs setLogSink; do
  echo "$SIG" | grep -q " $m(" || { echo "MISSING method $m"; exit 2; }
done
ls -la /tmp/aarchk/jni/*/
echo ENGINE_OK
