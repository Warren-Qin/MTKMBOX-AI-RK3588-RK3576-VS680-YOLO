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

"""Read-only rejection checks for an offline, never-booted Linux root tree."""
import argparse
import hashlib
import os
from pathlib import Path
import re


# These three checked Debian networking hooks contain no connection profiles.
# Reject extra files, links and modified hooks, even with an identical filename.
WPA_HOOKS = {
    "action_wpa.sh": "648e3f4a0af4eb4285e65d003ab36d71a966fae3c01f2ea810811a3ed276e0a5",
    "functions.sh": "b9071e73d244f9fa899b8bfb3ff61e5afe45a7bd34eac3a520fc58305e3d073b",
    "ifupdown.sh": "77dfc5b63e0276c8dafc26dae9b6d0ccb7bba645956dd98d43f648fcb1cbc65d",
}


def audit(root):
    root = Path(root).resolve(strict=True)
    if root == Path("/") or not (root / "etc").is_dir() or not (root / "var").is_dir():
        raise ValueError("expected an offline Linux system tree, never /")
    failures = set()

    def local(name):
        path = root / name
        if path.parent.resolve() != path.parent:
            raise ValueError("unexpected symlink in audit path: " + name)
        return path

    def text(name):
        path = local(name)
        if path.is_symlink():
            failures.add(name)
            return ""
        return path.read_text() if path.exists() else ""

    for name in ("etc/shadow", "etc/passwd", "etc/machine-id", "etc/hostname"):
        if not local(name).is_file():
            failures.add(name)
    if text("etc/machine-id").strip() not in ("", "uninitialized"):
        failures.add("machine identity")
    dbus = local("var/lib/dbus/machine-id")
    if dbus.is_symlink():
        if str(dbus.readlink()) not in ("/etc/machine-id", "../../../etc/machine-id"):
            failures.add("dbus identity")
    elif dbus.exists() and dbus.stat().st_size:
        failures.add("dbus identity")
    if text("etc/hostname").strip() != "mtbox":
        failures.add("hostname")
    for row in text("etc/shadow").splitlines():
        cols = row.split(":")
        if len(cols) < 2 or not re.fullmatch(r"[!*]+", cols[1]):
            failures.add("unlocked account or password hash")
    for row in text("etc/passwd").splitlines():
        cols = row.split(":")
        if len(cols) < 7 or cols[0] in ("orangepi", "mtagent") or 1000 <= int(cols[2]) < 65534:
            failures.add("non-factory account")
    for name in ("etc/sudoers", "etc/sudoers.d"):
        path = local(name)
        if path.is_symlink():
            failures.add(name)
            continue
        for f in path.iterdir() if path.is_dir() else [path]:
            if any("NOPASSWD" in line.split("#")[0] for line in text(f.relative_to(root)).splitlines()):
                failures.add("passwordless sudo")
    for unit in ("ssh.service", "ssh.socket"):
        link = local("etc/systemd/system/" + unit)
        if not link.is_symlink() or str(link.readlink()) != "/dev/null":
            failures.add("unmasked " + unit)
    for name in ("home", "root", "var/log", "var/backups", "var/lib/aiyolo", "var/lib/mtbox-ssh",
                 "etc/NetworkManager/system-connections", "var/lib/NetworkManager",
                 "var/lib/dhcp", "var/lib/iwd", "etc/netplan", "etc/wpa_supplicant",
                 "var/lib/systemd/network", "var/lib/cloud", "var/lib/bluetooth",
                 "var/lib/systemd/random-seed", "tmp", "var/tmp", "var/mail", "var/spool/mail"):
        path = local(name)
        if name == "var/spool/mail" and path.is_symlink() and str(path.readlink()) == "../mail":
            # Its target var/mail is checked separately, without following links.
            continue
        if name == "etc/wpa_supplicant" and not path.is_symlink() and path.is_dir():
            if all(f.name in WPA_HOOKS and not f.is_symlink() and f.is_file()
                   and f.stat().st_size < 65536 and hashlib.sha256(f.read_bytes()).hexdigest() == WPA_HOOKS[f.name]
                   for f in path.iterdir()):
                continue
        if path.is_symlink() or (path.exists() and (not path.is_dir() or any(path.rglob("*")))):
            failures.add(name)
    def fail(error):
        raise error

    for directory, dirs, files in os.walk(root, onerror=fail, followlinks=False):
        relative = Path(directory).relative_to(root)
        if relative.parts[:5] == ("usr", "local", "share", "aiyolo-factory", "app") or relative.parts[:2] == ("opt", "aiyolo"):
            if any(f.lower().endswith((".py", ".pyc", ".go", ".rs", ".h", ".hpp", ".c", ".cc", ".cpp",
                                       ".vue", ".ts", ".map", ".pt", ".onnx", ".rknn", ".zip", ".bundle"))
                   for f in files) or {"__pycache__", "node_modules", ".env"}.intersection(dirs + files):
                failures.add("application source, model or build artifacts")
        for entry in dirs + files:
            if entry in {".ssh", ".git", ".aiyolo-keys", "authorized_keys", "ota_priv.hex",
                          "admin.cred.json", "99-aiyolo-dev", "00-aiyolo-dev.conf"} or entry.lower().endswith("-handoff.zip") or entry.startswith("ssh_host_"):
                failures.add("development or host credentials")
    return sorted(failures)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("offline_root")
    args = parser.parse_args()
    problems = audit(args.offline_root)
    if problems:
        raise SystemExit("拒绝交付，需复查 " + ", ".join(map(str, problems)))
    print("已通过静态初筛，仍须核对基础镜像来源、启动分区和首次启动行为。")
