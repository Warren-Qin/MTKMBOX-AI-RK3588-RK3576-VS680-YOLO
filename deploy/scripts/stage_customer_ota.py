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

"""Prepare only the private OTA input tree. No signing, publishing or network I/O."""
import argparse
from pathlib import Path

from package_customer import collect


def stage(bins, markers, output):
    if not markers:
        raise ValueError("missing local-only markers")
    items = collect(bins, markers)
    output.mkdir(mode=0o700, exist_ok=False)
    for name, content in items.items():
        if not name.startswith(("bin/", "web/dist/")):
            continue
        dest = output / name
        dest.parent.mkdir(exist_ok=True, parents=True)
        with dest.open("xb") as fp:
            fp.write(content)
        dest.chmod(0o755 if name.startswith("bin/") else 0o644)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bins", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--private-markers", type=Path, required=True)
    args = parser.parse_args()
    markers = [s.strip() for s in args.private_markers.read_bytes().splitlines() if s.strip()]
    stage(args.bins, markers, args.output)
