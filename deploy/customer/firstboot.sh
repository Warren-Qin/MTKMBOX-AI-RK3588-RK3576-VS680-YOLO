#!/bin/bash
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

# Only the offline customer image contains this payload and manifest.
set -euo pipefail
cd /usr/local/share/aiyolo-factory
[[ $EUID == 0 && $(uname -m) == aarch64 && ! -e /var/lib/aiyolo-factory/complete ]]
sha256sum --quiet -c SHA256SUMS
[[ ! -e /etc/sudoers.d/99-aiyolo-dev && ! -e /var/lib/aiyolo/admin.cred.json ]]
for service in ssh.service ssh.socket; do
    [[ $(systemctl is-enabled "$service" || true) == masked ]]
done
for cmd in nmcli avahi-daemon python3 v4l2-ctl udevadm pkaction; do
    command -v "$cmd" >/dev/null
done
systemctl enable --now NetworkManager.service avahi-daemon.service
systemctl is-active --quiet NetworkManager.service
systemctl is-active --quiet avahi-daemon.service
grep -Fq -- '-require-auth=true -physical-setup=true' app/deploy/systemd/aiyolo-control.service
# Keep the management binary and account outside the application-writable tree.
test -x /usr/sbin/sshd && test -x /usr/bin/ssh-keygen
if ! getent passwd mtagent >/dev/null; then
    useradd -m -U -p '*' -s /bin/sh mtagent
fi
[[ $(id -nG mtagent) == mtagent && $(id -u mtagent) -ge 1000 ]]
install -d -m 0755 -o root -g root /var/lib/mtbox-ssh /usr/local/libexec
if [[ ! -f /var/lib/mtbox-ssh/host ]]; then
    ssh-keygen -q -t ed25519 -N '' -C mtbox -f /var/lib/mtbox-ssh/host
fi
ssh-keygen -y -f /var/lib/mtbox-ssh/host >/var/lib/mtbox-ssh/host.pub
# Only root may create the ephemeral rule during a paired SSH session.
test -x /usr/bin/sudo && test -x /usr/sbin/visudo
test "$(stat -c '%u:%g:%a' mtbox-sudo.policy)" = 0:0:644
/usr/sbin/visudo -cqf "$PWD/mtbox-sudo.policy"
install -d -m 0755 -o root -g root /etc/sudoers.d
printf '%s\n' '@includedir /run/mtbox-sudo' > /etc/sudoers.d/mtbox-paired
chmod 0440 /etc/sudoers.d/mtbox-paired
/usr/sbin/visudo -cq
install -m 0755 mtbox-access /usr/local/libexec/
install -m 0644 mtbox.conf /etc/ssh/
install -m 0755 app/bin/aiyolo-helper /usr/local/libexec/mtbox-recover
install -m 0644 mtbox-recover.service mtbox-sshd.service mtbox-access.socket mtbox-access@.service /etc/systemd/system/
AIYOLO_AUTO_APT=0 bash app/deploy/scripts/install_board.sh "$PWD/app"
systemctl enable mtbox-recover.service mtbox-sshd.service
systemctl enable --now mtbox-access.socket
systemctl is-active --quiet mtbox-access.socket
python3 - <<'PY'
import http.client
import json
conn = http.client.HTTPConnection('127.0.0.1', timeout=4)
conn.request('GET', '/api/v1/auth/status')
res = conn.getresponse()
status = json.load(res)
if res.status != 200 or not all(status.get(k) is True for k in ('auth_required', 'protect_writes', 'physical_setup')):
    raise SystemExit('customer authentication missing')
conn.request('GET', '/api/v1/config')
if conn.getresponse().status != 401:
    raise SystemExit('configuration exposed before login')
PY
install -d -m 700 /var/lib/aiyolo-factory
touch /var/lib/aiyolo-factory/complete
