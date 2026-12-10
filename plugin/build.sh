#!/bin/sh
# Builds ViceNet.asi (a VISE plugin) with clang + lld-link: no Windows SDK, no C runtime.
# Import libraries are made from defs/*.def. Output: build/ViceNet.asi
set -e
cd "$(dirname "$0")"
OUT=build
mkdir -p "$OUT"
for d in kernel32 user32 ntdll; do llvm-dlltool -m i386:x86-64 -d defs/$d.def -l $OUT/$d.lib; done
clang++ --target=x86_64-pc-windows-msvc -std=c++17 -O2 -Wall -Wno-unused-function -Wno-unused-const-variable \
  -ffreestanding -fno-exceptions -fno-rtti -fno-stack-protector -mno-stack-arg-probe -fno-threadsafe-statics -fno-math-errno \
  -nostdinc++ -Ishim -Ithird_party -Ithird_party/vicehook \
  -c src/vicenet.cpp -o $OUT/vicenet.obj
lld-link /nologo /dll /nodefaultlib /entry:DllMain /machine:x64 /subsystem:windows \
  /dynamicbase /nxcompat /out:$OUT/ViceNet.asi \
  $OUT/vicenet.obj $OUT/kernel32.lib $OUT/user32.lib $OUT/ntdll.lib
echo "Built $OUT/ViceNet.asi"
