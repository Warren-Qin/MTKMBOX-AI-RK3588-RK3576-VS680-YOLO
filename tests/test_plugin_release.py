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

import json
import os
from pathlib import Path
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from scripts.board import ota_updater as ota
from tools import aiyolo_agent as sdk


class ReleaseTests(unittest.TestCase):
    def test_release_filter(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "__pycache__").mkdir()
            (root / "__pycache__/test.pyc").write_bytes(b"test")
            with self.assertRaises(SystemExit):
                ota.check_publish_tree(root)
            (root / "web").mkdir()
            entry = root / "web/index.html"
            entry.write_bytes(b"html")
            self.assertEqual(ota.check_publish_tree(root), [entry])
            for name in ("scripts.py", "web/file.js.map", "web/file.vue", ".env"):
                (root / name).write_bytes(b"private")
                with self.assertRaises(SystemExit):
                    ota.check_publish_tree(root)
                (root / name).unlink()
            (root / "web/a.js").symlink_to(entry)
            with self.assertRaises(SystemExit):
                ota.check_publish_tree(root)
            (root / "web/a.js").unlink()
            entry.write_bytes(b"//# sourceMappingURL=data:foo")
            with self.assertRaises(SystemExit):
                ota.check_publish_tree(root)

    def test_legacy_and_dirty_output_rejected(self):
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "bin").mkdir()
            (root / "bin/aiyolo-helper").write_bytes(b"helper")
            for paths in (["bin/aiyolo-ctl"], ["bin/aiyolo-helper", "scripts/board/ota_updater.py"]):
                with self.assertRaisesRegex(ValueError, "客户版拒绝"):
                    ota.build_update_plan(root, {"files": [{"path": p} for p in paths]}, "")
            with TemporaryDirectory() as out, self.assertRaisesRegex(SystemExit, "空目录"):
                (Path(out) / "old.gz").write_bytes(b"old")
                ota.cmd_publish(SimpleNamespace(new_dir=root, out_dir=out, prev_dir=None))

    def test_sdk_capabilities_without_secret(self):
        with patch.dict(os.environ, {"AIYOLO_HOST": "10.0.0.1"}, clear=True), patch.object(sdk.http.client, "HTTPConnection") as connection:
            client = connection.return_value
            client.getresponse.return_value.status = 200
            client.getresponse.return_value.read.return_value = b'{"api_version":1}'
            self.assertEqual(sdk.request("capabilities"), {"api_version": 1})
            client.request.assert_called_once_with("GET", "/api/v1/sdk/capabilities", None,
                                                   {"Content-Type": "application/json"})
            os.environ["AIYOLO_TOKEN"] = "mock"
            sdk.request("validate", [sdk.EXAMPLE])
            method, path, body, headers = client.request.call_args.args
            self.assertEqual((method, path, headers["Authorization"]), ("POST", sdk.PATH, "Bearer mock"))
            self.assertEqual(json.loads(body)["rules"], [sdk.EXAMPLE])

    def test_sdk_tools(self):
        tools = sdk.dispatch("tools/list", {})["tools"]
        self.assertEqual({t["name"] for t in tools}, {"capabilities", "validate", "propose", "events"})
        self.assertTrue(sdk.dispatch("tools/call", {"name": "install"})["isError"])
