#!/usr/bin/env python3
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

"""Compile actual RK HDMI RX EDID functions against a small host-side register model."""
import argparse
import os
from pathlib import Path
import re
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent


def extract(source):
    def one(pattern):
        matches = list(re.finditer(pattern, source, re.M | re.S))
        if len(matches) != 1:
            raise ValueError(f"Expected exactly one match for {pattern!r}, got {len(matches)}")
        return matches[0].group()

    constants = [one(r"^#define " + name + r"[ \t]+[^\n]+") for name in
                 ("EDID_BLOCK_SIZE", "EDID_NUM_BLOCKS_MAX")]
    constants.append(one(r"^enum hdmirx_edid_version \{.*?^\};"))
    members = [one(r"^\s*"+kind+r"[ \t]+"+name+r";") for kind, name in
               [("u64", "edid_hpd_ready_ns"), ("u32", "edid_blocks_written"), ("u8", r"edid\[[^\n;]+\]")]]
    members.append(one(r"^[ \t]*bool[ \t]+edid_ram_valid;"))
    arrays = [one(r"^static (?:const )?u8 edid_init_data_" + rate + r"\[\] = \{.*?^\};")
              for rate in ("340M", "600M")]
    functions = {}
    for match in re.finditer(r"^static (?:inline )?(?:void|int|bool|u32) "
                             r"(\w*edid\w*|hdmirx_hpd_ctrl)\([^;{}]*\)\s*\{.*?^\}", source, re.M | re.S):
        functions[match[1]] = match.group()
    required = ["hdmirx_" + name for name in
                ("hpd_ctrl", "check_edid", "write_edid", "get_edid_locked", "get_edid", "set_edid", "edid_init_config")]
    selected = set(required)
    for name in required:
        for called in re.findall(r"\b(\w*edid\w*)\s*\(", functions[name]):
            if called in functions and called not in selected:
                selected.add(called)
                required.append(called)
    bodies = [body for name, body in functions.items() if name in selected]
    declarations = [body.split("{", 1)[0].strip() + ";" for body in bodies]
    return "\n".join(constants), "\n".join(members), "\n\n".join(arrays + declarations + bodies)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="path to patched rk_hdmirx.c")
    parser.add_argument("--no-sanitize", action="store_true", help="for hosts without ASan/UBSan")
    args = parser.parse_args()
    fragments = extract(args.source.read_text())
    with tempfile.TemporaryDirectory() as tmp:
        for name, data in zip(["constants.h", "cache.h", "extracted.h"], fragments):
            (Path(tmp) / name).write_text(data + "\n")
        exe = Path(tmp) / "edid_test"
        flags = [] if args.no_sanitize else ["-fsanitize=address,undefined", "-fno-sanitize-recover=all"]
        env = dict(os.environ, TMPDIR=tmp, CLANG_MODULE_CACHE_PATH=tmp)
        subprocess.run(["cc", "-std=gnu11", "-O1", "-g", "-fno-omit-frame-pointer",
                        "-Wall", "-Wextra", "-Werror", "-Wno-unused-parameter",
                        *flags, "-I", tmp, str(ROOT / "test.c"), "-o", str(exe)],
                       check=True, env=env)
        subprocess.run([str(exe)], check=True, env=env)


if __name__ == "__main__":
    main()
