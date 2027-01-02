#!/bin/sh
# Builds ViceNet: the plugin (clang + lld-link, no Windows SDK), the companion (Go, cross-compiled),
# runs the tests and makes ViceNet-<version>-vise.zip.
set -e
cd "$(dirname "$0")"
VER=2.5.16
sh plugin/build.sh
# (2.3.9) the walking and boat rules (plugin/src/pathing.h), tested on this machine
if command -v clang++ >/dev/null 2>&1; then
  clang++ -std=c++17 -O1 -o plugin/build/pathing_test plugin/tests/pathing_test.cpp && ./plugin/build/pathing_test | tail -1 | grep -q '^ok' || { echo "pathing tests FAILED"; exit 1; }
  clang++ -std=c++17 -O1 -o plugin/build/wb_test plugin/tests/workplace_bounds_test.cpp && ./plugin/build/wb_test | tail -1 | grep -q '^ok' || { echo "workplace bounds tests FAILED"; exit 1; }
  clang++ -std=c++17 -O1 -o plugin/build/fn_test plugin/tests/focusname_test.cpp && ./plugin/build/fn_test | tail -1 | grep -q "all passed" || { echo "focus name tests FAILED"; exit 1; }
  clang++ -std=c++17 -O1 -pthread -o plugin/build/nsr_test plugin/tests/native_speech_test.cpp && ./plugin/build/nsr_test | tail -1 | grep -q '^ok' || { echo "native speech tests FAILED"; exit 1; }
fi
cp companion/web/API.md docs/API.md   # docs/ACTIONS.md and docs/TRIGGERS.md are written by the Go tests (VN_DOCS)
(cd companion && VN_DOCS=../docs go test ./... && GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H=windowsgui -s -w" -o ../build/ViceNet.exe .)
(cd companion && go build -o ../build/vicenet-linux .)
python3 tests/integration.py build/vicenet-linux
D=build/ViceNet-$VER-vise
P="$D/bin/plugins"
rm -rf "$D" && mkdir -p "$P/ViceNet/gamedata" "$D/licenses"
cp plugin/build/ViceNet.asi "$P/"
cp build/ViceNet.exe package/locations.txt "$P/ViceNet/"
mkdir -p "$D/bin/scripts/lib" && cp plugin/scripts/vicenet_phone_screen.luau "$D/bin/scripts/lib/"
cp -r gamedata/runtime "$P/ViceNet/gamedata/"
mkdir -p "$P/ViceNet/voices" && cp -r package/voices/bundled "$P/ViceNet/voices/"
cp package/install.bat package/INSTALL.txt companion/web/API.md docs/SYSTEM_PREFIXES.md "$D/" # (2.2.61) uninstalling and Whisper are on the dashboard
cp package/licenses/* "$D/licenses/" && cp LICENSE "$D/licenses/ViceNet-LICENSE.txt"
sed -i "s/\r*$/\r/" "$D/install.bat" "$D/INSTALL.txt"
(cd build && rm -f ViceNet-$VER-vise.zip && python3 -c "
import zipfile,os
with zipfile.ZipFile('ViceNet-$VER-vise.zip','w',zipfile.ZIP_DEFLATED) as z:
    for r,_,fs in os.walk('ViceNet-$VER-vise'):
        for f in fs: z.write(os.path.join(r,f))
")
echo "Built build/ViceNet-$VER-vise.zip"
