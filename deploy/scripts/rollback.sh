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

# Mt血手算力盒子系统 板端回滚脚本（支持整包回滚与 OTA 增量快照提示）
set -euo pipefail

if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
  echo "错误: 请使用 sudo 运行此脚本" >&2
  exit 1
fi

BACKUP_SRC="${1:-}"
if [[ -z "$BACKUP_SRC" || ! -d "$BACKUP_SRC/opt_aiyolo" ]]; then
  echo "用法: sudo $0 /var/backups/aiyolo-releases/<时间戳>" >&2
  echo "可用整包备份:" >&2
  ls -1dt /var/backups/aiyolo-releases/20* 2>/dev/null || echo "  (无)" >&2
  echo "可用 OTA 增量快照（亦可在网页「网络与系统」中一键回滚）:" >&2
  ls -1dt /var/backups/aiyolo-releases/ota_* 2>/dev/null || echo "  (无)" >&2
  exit 1
fi

systemctl stop aiyolo-control aiyolo-vision || true
# 尽量最后处理串口监听，避免不必要中断外接 mtkmbox 监听
rm -rf /opt/aiyolo.rollback_tmp
if [[ -d /opt/aiyolo ]]; then
  mv /opt/aiyolo /opt/aiyolo.rollback_tmp
fi
cp -a "$BACKUP_SRC/opt_aiyolo" /opt/aiyolo
chown -R aiyolo:aiyolo /opt/aiyolo
rm -rf /opt/aiyolo.rollback_tmp

systemctl restart aiyolo-vision aiyolo-mtkmbox aiyolo-control || true
echo "[rollback] 已回滚 /opt/aiyolo 至 $BACKUP_SRC 并重启核心服务。"
