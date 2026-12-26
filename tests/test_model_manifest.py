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

import copy
import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "scripts", "m0")))
import rknn_model_check as rmc  # noqa: E402

SAMPLE_MANIFEST = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "tools", "samples", "sample_manifest_yolov8n.json"))


class TestModelManifest(unittest.TestCase):
    def setUp(self) -> None:
        with open(SAMPLE_MANIFEST, "r", encoding="utf-8") as f:
            self.base = json.load(f)

    def test_valid_manifest(self) -> None:
        ok, errs = rmc.validate_manifest(self.base)
        self.assertTrue(ok, errs)

    def test_rejects_mismatched_layout_decoder(self) -> None:
        bad = copy.deepcopy(self.base)
        bad["decoder_version"] = "yolov8_v1"
        ok, errs = rmc.validate_manifest(bad)
        self.assertFalse(ok)
        self.assertTrue(any("yolov8_dfl_v1" in e for e in errs))

    def test_rejects_bad_sha256_against_real_file(self) -> None:
        with tempfile.NamedTemporaryFile(suffix=".rknn", delete=False) as tf:
            tf.write(b"dummy-not-real-rknn")
            tmp_path = tf.name
        try:
            ok, errs = rmc.validate_manifest(self.base, model_path=tmp_path)
            self.assertFalse(ok)
            self.assertTrue(any("SHA256" in e for e in errs))
        finally:
            os.remove(tmp_path)


if __name__ == "__main__":
    unittest.main()
