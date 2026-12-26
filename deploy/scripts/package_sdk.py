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

"""Build the MTKMBOX public SDK from explicit inputs only."""
import argparse
import json
from pathlib import Path
import zipfile
from runpy import run_path

from package_customer import ROOT, check, read


def sdk_files():
    rule = run_path(str(ROOT / "tools/aiyolo_agent.py"))["RULE"]
    props = {
        "schema": {"const": 1},
        "id": {"type": "string", "pattern": "^[a-z][a-z0-9_-]{1,31}([.][a-z0-9_-]{1,32}){1,3}$"},
        "version": {"type": "string", "pattern": "^[0-9]{1,6}[.][0-9]{1,6}[.][0-9]{1,6}$"},
        "name": {"type": "string", "minLength": 1, "maxLength": 40},
        "rules": {"type": "array", "minItems": 1, "maxItems": 16, "items": rule},
    }
    schema = {"title": "MTKMBOX AIyolo rule plugin v1", "type": "object", "properties": props,
              "required": list(props), "additionalProperties": False}
    return {"README.md": read(ROOT, "sdk/README.md"),
            "examples/center-event.json": read(ROOT, "sdk/examples/center-event.json"),
            "plugin.schema.json": (json.dumps(schema, indent=2) + "\n").encode(),
            "aiyolo_agent.py": read(ROOT, "tools/aiyolo_agent.py")}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    parser.add_argument("--private-markers", type=Path, required=True)
    args = parser.parse_args()
    markers = [s.strip() for s in args.private_markers.read_bytes().splitlines() if s.strip()]
    if not markers:
        parser.error("missing local-only markers")
    items = sdk_files()
    for name, content in items.items():
        # Only the standalone SDK client is intentionally delivered as Python.
        if name == "aiyolo_agent.py":
            content = content.replace(b'("192.168.0.0/16", "10.0.0.0/8", "172.16.0.0/12")', b"()")
            check("SDK client", content, markers)
        else:
            check(name, content, markers)
    with zipfile.ZipFile(args.output, "x") as z:
        for name, body in sorted(items.items()):
            z.writestr(zipfile.ZipInfo(name), body, compress_type=zipfile.ZIP_DEFLATED)
    with zipfile.ZipFile(args.output) as z:
        if z.namelist() != sorted(items) or any(z.read(k) != v for k, v in items.items()):
            raise ValueError("SDK archive mismatch")
