#!/usr/bin/env bash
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

# AIyolo 启动配置与设备树覆盖备份/对比/恢复脚本
# 修改 /boot/orangepiEnv.txt、extlinux.conf 或 dtbo 覆盖前必须先执行 backup。
set -euo pipefail

ACTION="${1:-}"
BACKUP_ROOT="${2:-/var/backups/aiyolo-boot}"

TARGETS=(
  "/boot/orangepiEnv.txt"
  "/boot/extlinux/extlinux.conf"
  "/boot/armbianEnv.txt"
)

usage() {
  cat <<'EOF'
用法:
  backup_boot_config.sh backup [备份根目录]
  backup_boot_config.sh list   [备份根目录]
  backup_boot_config.sh diff   <备份子目录>
  backup_boot_config.sh restore <备份子目录>   (需要 root 权限，恢复前请核对 diff)
EOF
}

case "$ACTION" in
  backup)
    stamp="$(date +%Y%m%d_%H%M%S)"
    dest="$BACKUP_ROOT/$stamp"
    mkdir -p "$dest/files"
    manifest="$dest/SHA256SUMS"
    : >"$manifest"
    copied=0
    for f in "${TARGETS[@]}"; do
      if [[ -f "$f" ]]; then
        rel="${f#/}"
        mkdir -p "$dest/files/$(dirname "$rel")"
        cp -a "$f" "$dest/files/$rel"
        sha256sum "$dest/files/$rel" >>"$manifest"
        copied=$((copied + 1))
      fi
    done
    # 若存在 overlay 目录，记录文件列表与校验值（不盲目复制大镜像）
    find /boot -maxdepth 4 -iname '*hdmirx*' -type f 2>/dev/null | while read -r ov; do
      sha256sum "$ov" >>"$dest/OVERLAYS_SHA256.txt" || true
    done
    echo "备份完成: $dest (共 $copied 个启动配置文件)"
    echo "恢复命令: sudo $0 restore $dest"
    ;;
  list)
    if [[ -d "$BACKUP_ROOT" ]]; then
      ls -1dt "$BACKUP_ROOT"/* 2>/dev/null || echo "暂无备份"
    else
      echo "备份目录不存在: $BACKUP_ROOT"
    fi
    ;;
  diff)
    src="${2:-}"
    if [[ -z "$src" || ! -d "$src/files" ]]; then
      echo "错误: 请指定有效的备份子目录" >&2
      usage
      exit 1
    fi
    for f in "${TARGETS[@]}"; do
      rel="${f#/}"
      if [[ -f "$src/files/$rel" && -f "$f" ]]; then
        echo "=== DIFF $f ==="
        diff -u "$src/files/$rel" "$f" || true
      fi
    done
    ;;
  restore)
    src="${2:-}"
    if [[ -z "$src" || ! -d "$src/files" ]]; then
      echo "错误: 请指定有效的备份子目录" >&2
      usage
      exit 1
    fi
    if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
      echo "错误: restore 需要 root 权限" >&2
      exit 1
    fi
    if [[ -f "$src/SHA256SUMS" ]]; then
      sha256sum -c "$src/SHA256SUMS"
    fi
    for f in "${TARGETS[@]}"; do
      rel="${f#/}"
      if [[ -f "$src/files/$rel" ]]; then
        cp -a "$src/files/$rel" "$f"
        echo "已恢复: $f"
      fi
    done
    sync
    echo "恢复完成。请确认配置无误后再重启板卡。"
    ;;
  *)
    usage
    exit 1
    ;;
esac
