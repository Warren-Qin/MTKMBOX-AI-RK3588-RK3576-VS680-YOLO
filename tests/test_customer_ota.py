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

from contextlib import redirect_stdout
from io import StringIO
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch
from urllib.error import URLError
from scripts.board import ota_updater as ota


class CustomerOta(unittest.TestCase):
    def test_version_and_sources(self):
        versions = ['1.0.0-rc2', '1.0.0-rc10', '1.0.0', '1.0.1-rc1']
        self.assertEqual(versions, sorted(reversed(versions), key=ota.customer_version))
        for bad in ['../../file', '1.2', '1.00.1', '1.0.1-rc1/path']:
            with self.assertRaises(ValueError):
                ota.customer_version(bad)
        tail = "stable/update-manifest.json"
        with patch.object(ota, 'fetch_once', side_effect=[URLError("timeout"), (200, b"manifest", "abc")]) as get:
            self.assertEqual(ota.fetch_resource(ota.ORIGINS[0]+tail, "old")[1], b"manifest")
            get.assert_called_with(ota.ORIGINS[1]+tail, "", 20)
        with patch.object(ota, 'fetch_once', side_effect=ValueError("invalid")) as get:
            with self.assertRaises(ValueError):
                ota.fetch_resource(ota.ORIGINS[0]+tail)
            self.assertEqual(get.call_count, 1)
        for item in ["http://example.org/file", "file:///tmp/test", "../private", "//example.org/path"]:
            with self.assertRaises(ValueError):
                ota.resolve_asset_url(ota.ORIGINS[0]+tail, item)

    def test_signed_customer_upgrade(self):
        with TemporaryDirectory() as d, redirect_stdout(StringIO()):
            root = Path(d)
            old, new, src, snapshots = [root/name for name in ("old", "new", "src", "backups")]
            for directory in [old,new]:
                (directory/"bin").mkdir(parents=True)
                (directory/"bin/aiyolo-helper").write_bytes(b"helper")
                (directory/"web/dist").mkdir(parents=True)
                (directory/"web/dist/track.html").write_bytes(b"original")
            (old/"VERSION").write_text("1.0.0-rc2")
            (old/"config.json").write_bytes(b"preserve")
            (new/"web/dist/track.html").write_bytes(b"updated")
            (new/"web/dist/mt-logo.png").write_bytes(b"new image")
            ota.main(["keygen","--priv-out",str(root/"key"),"--pub-out",str(root/"pub")])
            ota.main(["publish","--new-dir",str(new),"--out-dir",str(src),"--version","1.0.0","--sign-key",str(root/"key")])
            url = str(src/"update-manifest.json")
            manifest = json.loads(Path(url).read_text())
            args = ["apply","--install-dir",str(old),"--manifest-url",url,"--pubkey",str(root/"pub"),"--backup-dir",str(snapshots)]
            self.assertNotEqual(ota.main(args+["--expected-manifest","0"*64]),0)
            for key, value in [("target","other"),("version","1.0.0-rc1"),("arch","noarch"),("files",manifest["files"]*2)]:
                with self.assertRaises(ValueError):
                    ota.build_update_plan(old, {**manifest,key:value}, url)
            replace = ota.os.replace
            def fail_once(path,dest):
                if str(path).endswith("track.html.ota_tmp"):
                    raise OSError("simulated failure")
                replace(path,dest)
            with patch.object(ota.os,"replace",side_effect=fail_once):
                self.assertNotEqual(ota.main(args),0)
            self.assertFalse((old/"web/dist/mt-logo.png").exists())
            self.assertEqual(ota.main(args),0)
            self.assertEqual((old/"web/dist/track.html").read_bytes(), b"updated")
            snap = next(snapshots.glob("*/snapshot.json")).parent
            (snapshots/".pending").write_text(snap.name)
            self.assertEqual(ota.restore_pending(old,snapshots),0)
            self.assertEqual(ota.read_installed_version(old),"1.0.0-rc2")
            self.assertEqual((old/"web/dist/track.html").read_bytes(), b"original")
            self.assertFalse((old/"web/dist/mt-logo.png").exists())
            self.assertEqual((old/"config.json").read_bytes(),b"preserve")
