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

"""Prepare a factory overlay for an audited, offline Debian 12 ARM64 system."""
import argparse
import hashlib
from pathlib import Path

from package_customer import ROOT, collect, package, read


def overlay(bins, markers):
    prefix = "usr/local/share/aiyolo-factory/"
    items = {"app/" + key: data for key, data in collect(bins, markers).items()}
    items["firstboot.sh"] = read(ROOT, "deploy/customer/firstboot.sh")
    for name in ("mtbox-recover.service", "mtbox-access.socket", "mtbox-access@.service", "mtbox-sshd.service", "mtbox.conf", "mtbox-sudo.policy"):
        items[name] = read(ROOT, "deploy/customer/" + name)
    broker = read(bins, "mtbox-access")
    if broker[:6] != b"\x7fELF\x02\x01" or broker[18:20] != b"\xb7\0":
        raise ValueError("SSH manager must be ARM64 ELF")
    items["mtbox-access"] = broker
    items["SHA256SUMS"] = "".join(
        f"{hashlib.sha256(data).hexdigest()}  {name}\n"
        for name, data in sorted(items.items())
    ).encode()
    files = {prefix + key: data for key, data in items.items()}
    files["etc/systemd/system/aiyolo-firstboot.service"] = read(ROOT, "deploy/customer/aiyolo-firstboot.service")
    return files


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("bins", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--private-markers", type=Path, required=True)
    args = parser.parse_args()
    markers = [s.strip() for s in args.private_markers.read_bytes().splitlines() if s.strip()]
    if not markers:
        parser.error("missing local-only markers")
    package(overlay(args.bins, markers), args.output, markers)
