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

# 打包 Mt血手算力盒子系统 发布包（默认严格要求全部 3 个可执行文件与前端产物就绪并归集至 bin/；传 --source-only 仅打源码包）
set -euo pipefail

echo '注意：开发包包含项目源码。客户版请使用 deploy/scripts/package_customer.py。' >&2
SOURCE_ONLY=0
OUT_TGZ="mtbox-release.tar.gz"
for arg in "$@"; do
  if [[ "$arg" == "--source-only" ]]; then
    SOURCE_ONLY=1
  else
    OUT_TGZ="$arg"
  fi
done

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
cd "$REPO_ROOT"

STAGE_DIR="$(mktemp -d)"
trap 'rm -rf "$STAGE_DIR"' EXIT

# Only ship the committed snapshot. Never traverse the working copy for source.
if [[ ! -e .git ]] || ! git rev-parse --verify --quiet HEAD >/dev/null; then
  echo "请从有提交记录的独立项目仓库打包。若使用发布的源码 ZIP，可直接分发已核验的原包。" >&2
  exit 2
fi
if ! git diff --quiet HEAD --; then
  echo "已跟踪文件有未提交改动，请核对并提交后再打包。" >&2
  exit 2
fi
tree=$(git rev-parse --verify 'HEAD^{tree}')
if [[ "$SOURCE_ONLY" == 1 ]]; then
  git archive --format=tar "$tree" | gzip -n > "$STAGE_DIR/source.tar.gz"
  mv "$STAGE_DIR/source.tar.gz" "$OUT_TGZ"
  echo "已打包已提交源码，未加入本地构建产物。"
  exit 0
fi

mkdir -p "$STAGE_DIR/bin" "$STAGE_DIR/web"
git archive --format=tar "$tree" README.md LICENSE THIRD_PARTY.md TRADEMARKS.md AI-INSTALL.txt \
  schemas docs scripts services deploy tools/samples web | tar -xf - -C "$STAGE_DIR"

if [[ -f ota_pubkey.hex ]]; then
  cp -a ota_pubkey.hex "$STAGE_DIR/ota_pubkey.hex"
fi

if [[ -d web/dist && -f web/dist/index.html ]]; then
  cp -a web/dist "$STAGE_DIR/web/dist"
else
  echo "错误: 缺少 web/dist/index.html（请先执行 cd web && npm run build，或传 --source-only）" >&2
  exit 2
fi

stage_bin() {
  local name="$1"
  local alt="$2"
  if [[ -f "bin/$name" ]]; then
    install -m 0755 "bin/$name" "$STAGE_DIR/bin/$name"
  elif [[ -f "$alt" ]]; then
    install -m 0755 "$alt" "$STAGE_DIR/bin/$name"
  else
    echo "错误: 缺少已编译二进制 bin/$name（或 $alt）；请先在项目根目录完成构建，或传 --source-only" >&2
    exit 2
  fi
}

stage_bin aiyolo-vision build/vision/aiyolo-vision
stage_bin aiyolo-mtkmbox build/mtkmbox/aiyolo-mtkmbox
stage_bin aiyolo-ctl build/aiyolo-ctl

COPYFILE_DISABLE=1 tar -czf "$OUT_TGZ" -C "$STAGE_DIR" .
echo "已打包: $OUT_TGZ (source_only=$SOURCE_ONLY)"
if [[ "$SOURCE_ONLY" -eq 0 ]]; then
  echo "已归集可执行文件至发布包 bin/: aiyolo-vision, aiyolo-mtkmbox, aiyolo-ctl"
fi
echo "如需制作带 Ed25519 签名的省流增量 OTA 源，可执行："
echo "  python3 scripts/board/ota_updater.py publish --prev-dir <旧版/opt/aiyolo> --new-dir <新版/opt/aiyolo> --out-dir ./ota_repo --version <新版本> --sign-key <私钥.hex>"
