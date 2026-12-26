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

import os
import shutil
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path
from deploy.scripts.check_customer_root import audit
from deploy.scripts.package_customer import check, read, customer_control_service


class CustomerPrivacy(unittest.TestCase):
    def test_private(self):
        for value in (b"/home/test/app", b"192.168.41.17", b"01:02:03:04:05:06",
                      b"ssh-ed25519 AAAA", b"custom-network", b"NOPASSWD: ALL"):
            with self.assertRaises(ValueError):
                check("asset", value, [b"custom-network"])

    def test_paired_sudo_template(self):
        name = "usr/local/share/aiyolo-factory/mtbox-sudo.policy"
        rule = b"mtagent ALL=(ALL:ALL) NOPASSWD: ALL\n"
        check(name, rule, [])
        for path, data in [(name, rule + rule), (name, rule.replace(b"mtagent", b"ALL")),
                           ("etc/sudoers.d/mtagent", rule)]:
            with self.assertRaises(ValueError):
                check(path, data, [])

    def test_offline(self):
        with self.assertRaises(ValueError):
            audit("/")
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            (root / "etc/systemd/system").mkdir(parents=True)
            (root / "var").mkdir()
            for unit in ("ssh.service", "ssh.socket"):
                (root / "etc/systemd/system" / unit).symlink_to("/dev/null")
            for name, body in {"hostname": "mtbox", "machine-id": "", "shadow": "root:!:0::::::",
                               "passwd": "root:x:0:0:root:/root:/bin/bash"}.items():
                (root / "etc" / name).write_text(body)
            self.assertEqual(audit(root), [])
            app = root / "usr/local/share/aiyolo-factory/app"
            app.mkdir(parents=True)
            for name in ("helper.py", "source.cpp", "client.js.map", "model.rknn", "private.bundle"):
                (app / name).write_text("content")
                self.assertIn("application source, model or build artifacts", audit(root))
                (app / name).unlink()
            self.assertEqual(audit(root), [])
            ssh = root / "var/lib/mtbox-ssh"
            ssh.mkdir(parents=True)
            (ssh / "host").write_text("fixture")
            self.assertIn("var/lib/mtbox-ssh", audit(root))
            (ssh / "host").unlink()
            (root / "var/mail").mkdir()
            (root / "var/spool").mkdir()
            (root / "var/spool/mail").symlink_to("../mail")
            self.assertEqual(audit(root), [])
            (root / "var/mail/test").write_text("private mail")
            self.assertIn("var/mail", audit(root))
            (root / "var/spool/mail").unlink()
            (root / "var/spool/mail").symlink_to("/var/mail")
            self.assertIn("var/spool/mail", audit(root))
            wpa = root / "etc/wpa_supplicant"
            wpa.mkdir()
            for name in ("wifi.conf", "functions.sh"):
                (wpa / name).write_text("private network")
                self.assertIn("etc/wpa_supplicant", audit(root))
                (wpa / name).unlink()
            (root / "etc/shadow").write_text("root:password:0::::::")
            (root / "etc/machine-id").write_text("device")
            (root / "etc/sudoers").write_text("test ALL=(ALL) NOPASSWD: ALL")
            (root / "home").mkdir()
            (root / "home/authorized_keys").write_text("test")
            self.assertGreaterEqual(len(audit(root)), 5)
            (root / "alias").symlink_to(root / "etc/shadow")
            with self.assertRaises(ValueError):
                read(root, "alias")

    def test_control_authentication(self):
        service = Path(__file__).resolve().parents[1] / "deploy/systemd/aiyolo-control.service"
        raw = service.read_bytes()
        packaged = customer_control_service(raw)
        for template in (raw, packaged):
            commands = [line for line in template.splitlines() if line.startswith(b"ExecStart=")]
            self.assertEqual(len(commands), 1)
            for key in (b"-protect-writes", b"-require-auth", b"-physical-setup"):
                self.assertIn(key + b"=true", commands[0].split())
                self.assertEqual(commands[0].count(key), 1)
                with self.assertRaises(ValueError):
                    customer_control_service(raw.replace(key + b"=true", key + b"=false"))
        self.assertIn(b"-python /opt/aiyolo/bin/aiyolo-helper", packaged)
        with self.assertRaises(ValueError):
            customer_control_service(raw + b"ExecStart=/bin/false\n")
        with self.assertRaises(ValueError):
            customer_control_service(raw.replace(b" -listen ", b" -require-auth=false -listen "))

    @unittest.skipUnless(os.name == "posix" and shutil.which("git"), "requires Git and Bash")
    def test_source_archive_uses_only_committed_tree(self):
        source = Path(__file__).resolve().parents[1]
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = {k:v for k,v in os.environ.items() if not k.startswith("GIT_")}
            env.update(HOME=tmp, GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
            def run(*argv, check=True):
                return subprocess.run(argv, cwd=root, check=check, env=env, capture_output=True)

            script = "deploy/scripts/package_release.sh"
            allowed = [script, ".gitignore", "LICENSE", "README.md", "AI-INSTALL.txt",
                       "TRADEMARKS.md", "THIRD_PARTY.md"]
            (root / "deploy/scripts").mkdir(parents=True)
            for name in allowed:
                shutil.copyfile(source / name, root / name)
            run("git", "init", "--template=", "-q")
            run("git", "add", "--", *allowed)
            run("git", "-c", "user.name=Test", "-c", "user.email=test@example.org",
                "commit", "-qm", "fixture")
            for name in ("deploy/config/secret.local.json", "scripts/board/__pycache__/sample.pyc",
                         "web/dist/index.html", "bin/aiyolo-ctl", ".git-credentials", "untracked"):
                target = root / name
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text("fixture")
            run("bash", script, "--source-only", "out.tgz")
            with tarfile.open(root / "out.tgz") as archive:
                self.assertEqual(sorted(m.name for m in archive if m.isfile()), sorted(allowed))
            (root / "README.md").write_text("uncommitted")
            self.assertNotEqual(run("bash", script, "--source-only", "dirty.tgz", check=False).returncode, 0)
            self.assertFalse((root / "dirty.tgz").exists())
