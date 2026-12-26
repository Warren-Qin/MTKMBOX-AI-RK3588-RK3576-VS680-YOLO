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

"""Generate private C build inputs. Never ship this directory or generated C."""
import argparse
import ast
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
MODULES = ("convert_model", "ota_updater", "network_manager", "edid_cloner",
           "feedback_sanitizer", "rknn_model_check")


def client_source(name):
    folder = "m0" if name == "rknn_model_check" else "board"
    code = (ROOT / "scripts" / folder / (name + ".py")).read_text()
    if name == "convert_model":
        # The validation module is compiled into the same executable.
        code = code[:code.index("SCRIPT_DIR =")] + code[code.index("# Signed, application-local"):]
    if name == "ota_updater":
        # Leave all packaging, key generation and signing functions on the Mac.
        code = code[:code.index("    p_kg =")] + code[code.index("    p_chk ="):]
        code = code[:code.index('    if args.cmd == "keygen"')] + code[code.index('    if args.cmd == "check"'):]
        tree = ast.parse(code)
        omit = {"cmd_keygen", "cmd_publish", "ed25519_sign", "ed25519_public_key",
                "create_chunk_delta", "split_cdc_chunks", "check_publish_tree"}
        tree.body = [node for node in tree.body if not isinstance(node, ast.FunctionDef) or node.name not in omit]
        code = ast.unparse(tree)
    return code


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    dest = parser.parse_args().output.resolve()
    dest.mkdir(mode=0o700, exist_ok=True)
    with tempfile.TemporaryDirectory() as d:
        for name in MODULES:
            Path(d, name + ".py").write_text(client_source(name))
            subprocess.run([sys.executable, "-m", "cython", "-3", "--no-docstrings",
                            "-X", "annotation_typing=False,emit_code_comments=False",
                            "-o", str(dest / (name + ".c")), name + ".py"], cwd=d, check=True)
    (dest / "helper_main.c").write_bytes((ROOT / "deploy/customer/helper_main.c").read_bytes())
