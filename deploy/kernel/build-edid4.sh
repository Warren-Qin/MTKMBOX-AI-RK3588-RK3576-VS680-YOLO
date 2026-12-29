#!/bin/bash
# SPDX-License-Identifier: CPAL-1.0
# The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
# “License”); you may not use this file except in compliance with the License. You may obtain a copy
# of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
# Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
# computer network and provide for limited attribution for the Original Developer. In addition,
# Exhibit A has been modified to be consistent with Exhibit B.
# Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
# KIND, either express or implied. See the License for the specific language governing rights and
# limitations under the License.
# The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
# The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
# Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

# 构建 Orange Pi 5 Plus 的 EDID4 测试内核。只读输入，只写一个全新目录。
set -euo pipefail
umask 022
export PATH="/usr/sbin:/sbin:$PATH" LANG=C LC_ALL=C
if [[ $# != 3 || "$(uname -s)/$(uname -m)" != Linux/aarch64 || $EUID == 0 ]]; then
    echo '用法：在 ARM64 Linux 上以普通用户运行 build-edid4.sh 内核源码.tar.gz RC9内核配置 新目录' >&2
    exit 2
fi
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
tarball=$(realpath -e -- "$1")
config=$(realpath -e -- "$2")
target=$(realpath -m -- "$3")
patchfile="$here/0001-rk3588-hdmirx-edid-4-blocks.patch"
test ! -e "$3" && test ! -L "$3" || { echo '输出目录已存在，请换一个新路径。' >&2;exit 2; }
[[ ! "$target" =~ [[:space:]] ]] || { echo '内核构建路径不能含空白字符。' >&2;exit 2; }
jobs=${JOBS:-4}
[[ "$jobs" =~ ^[1-9][0-9]*$ ]] || exit 2
for tool in patch tar rsync git sha256sum python3 gcc-11 g++-11 make bc flex bison depmod modinfo pahole; do
    command -v "$tool" >/dev/null
done
check() {
    local got
    got=$(sha256sum < "$2")
    [[ "${got%% *}" == "$1" ]] || { echo "输入摘要不匹配，已停止。$2" >&2;exit 3; }
}
check c733dc2ac454cfd19e8918ed059242c094ab587541b10fe2b0067e4e7e168191 "$tarball"
check b35c17ee9af1cb2a43f29080490215a16937d928057918c232f7e4e36e96eaf8 "$config"
mkdir -m 700 -- "$target"
cd "$target"
mkdir src build out
tar -xzf "$tarball" --no-same-owner --strip-components=1 -C src
driver=drivers/media/platform/rockchip/hdmirx/rk_hdmirx.c
check 3481ad3bf1d225d7203397a70e5eec9dfcc63a9f91f7be0eea096b68ca9f4e76 "src/$driver"
patch --batch --forward --fuzz=0 -d src -p1 < "$patchfile"
check 0bf7d8b2e980eb8b26c3e09ba119bb32d28265318b7956312ca4baf4d86e2410 "src/$driver"
cp -- "$config" build/.config
# The BSP uses O= relative paths for the Mali binary and some WLAN headers.
mkdir -p build/drivers/gpu/arm/bifrost
cp src/drivers/gpu/arm/bifrost/mali_csffw.bin build/drivers/gpu/arm/bifrost/
while IFS= read -r -d '' header; do
    path=$(dirname "$(dirname "${header#src/}")")
    [[ "$path" == drivers/* ]]
    mkdir -p "build/$path"
    rsync --ignore-existing -am --include='*/' --include='*.h' --include='*.mk' --include='*.inc' --exclude='*' "src/$path/" "build/$path/"
done < <(find src/drivers -name drv_types.h -print0)
export KBUILD_BUILD_USER=mtkmbox KBUILD_BUILD_HOST=builder KBUILD_BUILD_TIMESTAMP="Tue Dec 29 00:00:00 UTC 2026" KBUILD_BUILD_VERSION=1
export KCFLAGS="-ffile-prefix-map=$PWD/src=. -ffile-prefix-map=$PWD/build=."
# Do not let an enclosing checkout change release names.
export GIT_CEILING_DIRECTORIES="$PWD"
k=(make -s -C src ARCH=arm64 CC=gcc-11 HOSTCC=gcc-11 HOSTCXX=g++-11 O="$PWD/build" LOCALVERSION=-rockchip-rk3588)
"${k[@]}" olddefconfig
rel=$("${k[@]}" kernelrelease)
[[ "$rel" == "6.1.99-rockchip-rk3588" ]] || exit 4
grep -qx 'CONFIG_VIDEO_ROCKCHIP_HDMIRX=y' build/.config
# Toolchain revision differences are expected. Any functional option drift stops the build.
python3 - "$config" build/.config <<'PY'
from pathlib import Path
import sys
def settings(f):
    return dict(l.split('=',1) for l in Path(f).read_text().splitlines() if l.startswith('CONFIG_') and '=' in l)
a,b=map(settings,sys.argv[1:])
versions=set('CC_VERSION_TEXT GCC_VERSION AS_VERSION LD_VERSION PAHOLE_VERSION'.split())
changed=[x for x in a.keys()|b.keys() if a.get(x)!=b.get(x) and x[7:] not in versions]
if changed: raise SystemExit('Unexpected kernel configuration changes: '+', '.join(sorted(changed)))
PY
echo "Building $rel with $jobs jobs"
"${k[@]}" -j"$jobs" Image modules
"${k[@]}" INSTALL_MOD_PATH="$PWD/staged" INSTALL_MOD_STRIP=1 modules_install
mods="out/lib/modules/$rel"
mkdir -p "$mods" out/boot
cp -a "staged/lib/modules/$rel/kernel" "staged/lib/modules/$rel"/modules.* "$mods/"
depmod -b "$PWD/out" -e -F "$PWD/build/System.map" "$rel" 2>depmod-check.log
[[ ! -s depmod-check.log ]] || { cat depmod-check.log >&2;exit 5; }
[[ "$(find "$mods/kernel" -name '*.ko' |wc -l)" == 778 ]]
find "$mods/kernel" -name '*.ko' -print0 | xargs -0 -n 1 modinfo -F vermagic | sort -u >vermagic.txt
[[ $(wc -l < vermagic.txt) == 1 ]]
grep -q "^$rel " vermagic.txt
cp build/arch/arm64/boot/Image "out/boot/vmlinuz-$rel"
cp build/System.map "out/boot/System.map-$rel"
cp build/.config "out/boot/config-$rel"
src/scripts/extract-ikconfig "out/boot/vmlinuz-$rel" >embedded.config
cmp build/.config embedded.config
grep -aqF edid_max_blocks "out/boot/vmlinuz-$rel"
(cd out; find boot lib -type f -print0 |sort -z |xargs -0 sha256sum >SHA256SUMS;sha256sum --quiet -c SHA256SUMS)
echo "已构建内核和 778 个模块。还需配套更新启动内存盘和应用，不能只替换 Image。"
