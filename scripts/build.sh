#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

ASSET_X86="ffmpeg-n9.1-latest-linux64-lgpl-9.1.tar.xz"
ASSET_ARM="ffmpeg-n9.1-latest-linuxarm64-lgpl-9.1.tar.xz"
VERSION="$(awk -F= '/^version[[:space:]]*=/ {gsub(/[[:space:]]/, "", $2); print $2; exit}' package/manifest)"

for tool in go node npm fnpack sha256sum tar; do
  command -v "$tool" >/dev/null || { echo "缺少构建工具: $tool" >&2; exit 1; }
done

echo "==> 校验 FFmpeg 压缩包 SHA256"
mkdir -p build/cache build/tmp build/output
(cd build/cache && sha256sum -c ../ffmpeg.sha256)

for asset in "$ASSET_X86" "$ASSET_ARM"; do
  dir="build/tmp/${asset%.tar.xz}"
  if [ ! -x "$dir/bin/ffmpeg" ] || [ ! -x "$dir/bin/ffprobe" ]; then
    echo "==> 解压 $asset"
    tar -xJf "build/cache/$asset" -C build/tmp
  fi
done

echo "==> 构建前端"
if [ ! -x frontend/node_modules/.bin/vite ]; then
  echo "==> 首次安装前端依赖"
  npm --prefix frontend install
fi
npm --prefix frontend ci
npm --prefix frontend run build

build_arch() {
  local arch="$1"
  local goarch="$2"
  local asset="$3"
  local src_dir="build/tmp/${asset%.tar.xz}"
  local stage="build/dist/$arch/package"
  local manifest="$stage/manifest"

  echo "==> 准备 $arch 打包目录"
  rm -rf "$stage"
  mkdir -p "$stage/app/ui/public" "$stage/app/ui/images" "$stage/cmd" "$stage/config" "$stage/wizard"

  cp -r package/cmd/. "$stage/cmd/"
  cp -r package/config/. "$stage/config/"
  cp -r package/wizard/. "$stage/wizard/"
  cp -p LICENSE THIRD_PARTY_NOTICES.md "$stage/"
  cp -p package/ICON.PNG package/ICON_256.PNG "$stage/"
  cp -p package/app/ui/config "$stage/app/ui/config"
  cp -rp package/app/ui/images/. "$stage/app/ui/images/"
  cp -r frontend/dist/. "$stage/app/ui/public/"

  sed -E "s/^platform[[:space:]]*=.*/platform = $arch/" package/manifest > "$manifest"

  cp -p "$src_dir/bin/ffmpeg" "$stage/app/ffmpeg"
  cp -p "$src_dir/bin/ffprobe" "$stage/app/ffprobe"
  cp -p "$src_dir/LICENSE.txt" "$stage/app/LICENSE.FFmpeg"
  sha256sum "$stage/app/ffmpeg" "$stage/app/ffprobe" > "build/dist/$arch/ffmpeg-binaries.sha256"

  echo "==> 交叉编译 $arch 后端"
  (cd backend && CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" \
    go build -trimpath -ldflags="-s -w -X fn-trackout/internal/trackout.Version=$VERSION" \
    -o "../$stage/app/trackout" ./cmd/trackout)

  echo "==> 打包 $arch FPK"
  if [ "${TRACKOUT_RELEASE:-0}" = "1" ]; then
    (cd "$stage" && fnpack build)
  else
    (cd "$stage" && fnpack build --nosign)
  fi
  mv "$stage/trackout.fpk" "build/output/trackout_${VERSION}_${arch}.fpk"
  sha256sum "build/output/trackout_${VERSION}_${arch}.fpk" > "build/output/trackout_${VERSION}_${arch}.fpk.sha256"
}

build_arch x86 amd64 "$ASSET_X86"
build_arch arm arm64 "$ASSET_ARM"

echo "==> 完成"
ls -lh build/output/trackout_${VERSION}_x86.fpk build/output/trackout_${VERSION}_arm.fpk
