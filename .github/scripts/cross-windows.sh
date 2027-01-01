#!/usr/bin/env bash
# 手动试验专用。在 Mac 上复用已经构建的前端，Windows 仅解包和验证。
set -euo pipefail
test "$GITHUB_EVENT_NAME" = workflow_dispatch
test "$RUNNER_OS" = macOS
case "$(uname -m)" in
  arm64) arch=aarch64; sha=39f3dc5e79c22088ce878edc821dedb4ca5a1cd9f5ef915e9b3cc3053e8faefa ;;
  x86_64) arch=x86_64; sha=b0f8bdfb9035783db58dd6c19d7dea89892acc3814421853e5752fe4573e5f43 ;;
  *) exit 1 ;;
esac
tools=$(mktemp -d "$RUNNER_TEMP/zig.XXXXXXXX")
archive="$tools/zig.tar.xz"
curl -fsSL --retry 3 -o "$archive" "https://ziglang.org/download/0.14.1/zig-$arch-macos-0.14.1.tar.xz"
echo "$sha  $archive" | shasum -a 256 -c -
tar -xf "$archive" -C "$tools" --strip-components=1
export GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC="$tools/zig cc -target x86_64-windows-gnu"
node package.mjs
node package.mjs --test -c -o build/acceptance.test.exe ./acceptance
file build/ucm.exe | grep -E 'PE32\+.*GUI.*x86-64'
xcrun objdump -p build/ucm.exe | grep 'DLL Name'
cp LICENSE build/LICENSE.txt
zip -j -q build/ucm.zip build/ucm.exe build/LICENSE.txt build/libwebp.txt
digest=$(shasum -a 256 build/ucm.zip build/acceptance.test.exe | awk '{printf "%s",$1}')
echo "digest=$digest" >> "$GITHUB_OUTPUT"
