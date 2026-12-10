#!/bin/sh
# Builds HelloMenu.asi with clang + lld-link, without the Windows SDK or a C runtime.
# The .asi imports only from ViceHook.dll. Output: build-larp/HelloMenu.asi
set -e
cd "$(dirname "$0")/.."
OUT=build-larp
mkdir -p "$OUT"

cat > "$OUT/ViceHook.def" <<'EOF'
LIBRARY ViceHook.dll
EXPORTS
  scriptRegister
  scriptUnregister
  scriptWait
  keyboardHandlerRegister
  keyboardHandlerUnregister
  drawRect
  drawText
  showNotification
EOF
llvm-dlltool -m i386:x86-64 -d "$OUT/ViceHook.def" -l "$OUT/ViceHook.lib"

clang++ --target=x86_64-pc-windows-msvc -std=c++17 -O2 \
  -ffreestanding -fno-exceptions -fno-rtti -fno-stack-protector -mno-stack-arg-probe \
  -DHELLOMENU_NO_WINSDK -Itools \
  -c src/main.cpp -o "$OUT/main.obj"

printf 'int _fltused = 0;\n' > "$OUT/fltused.c"
clang --target=x86_64-pc-windows-msvc -ffreestanding -c "$OUT/fltused.c" -o "$OUT/fltused.obj"

lld-link /nologo /dll /nodefaultlib /entry:DllMain /machine:x64 /subsystem:windows \
  /dynamicbase /nxcompat /out:"$OUT/HelloMenu.asi" \
  "$OUT/main.obj" "$OUT/fltused.obj" "$OUT/ViceHook.lib"

echo "Built $OUT/HelloMenu.asi"
