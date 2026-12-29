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

# Run in an isolated copy of services/ on the target architecture.
set -euo pipefail
[[ $(uname -m) == aarch64 && ! -e customer-bin ]] || exit 2
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
for unit in vision mtkmbox-serial; do
  flags=()
  if [[ $unit == vision ]]; then flags=(-DAIYOLO_WITH_RKNN=ON -DAIYOLO_WITH_RGA=ON -DAIYOLO_WITH_HDMI_LOOPOUT=ON); fi
  cmake -S "services/$unit" -B "$tmp/$unit" -DCMAKE_BUILD_TYPE=Release \
    "-DCMAKE_CXX_FLAGS=-ffile-prefix-map=$PWD=. -ffile-prefix-map=$tmp=." \
    -DAIYOLO_BUILD_TESTS=OFF "${flags[@]}"
  cmake --build "$tmp/$unit" -j2
  cmake --install "$tmp/$unit" --prefix "$tmp" --strip
done
(cd services/control-api && GOPROXY=off go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$tmp/bin/aiyolo-ctl" ./cmd/aiyolo-ctl
 CGO_ENABLED=0 GOPROXY=off go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$tmp/bin/mtbox-access" ./cmd/mtbox-access)
mv "$tmp/bin" customer-bin
