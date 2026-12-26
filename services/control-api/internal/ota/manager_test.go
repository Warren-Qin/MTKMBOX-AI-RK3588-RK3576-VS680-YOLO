// SPDX-License-Identifier: CPAL-1.0
// The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
// “License”); you may not use this file except in compliance with the License. You may obtain a copy
// of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
// Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
// computer network and provide for limited attribution for the Original Developer. In addition,
// Exhibit A has been modified to be consistent with Exhibit B.
// Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
// KIND, either express or implied. See the License for the specific language governing rights and
// limitations under the License.
// The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
// The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
// Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

package ota

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test helper never connects to a host or invokes a service manager.
func TestCustomerCheckAndInstall(t *testing.T) {
	root := t.TempDir()
	version := filepath.Join(root, "VERSION")
	if err := os.WriteFile(version, []byte("1.0.0-rc2"), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(root, "helper")
	code := `#!/bin/sh
set -eu
cd "$(dirname "$0")"
echo "$*" >>calls
case "$1" in
check)
  case "$*" in
  *unavailable*) exit 1;;
  *--etag*) echo '{"not_modified":true,"etag":"cache"}';;
  *) echo '{"current_version":"1.0.0-rc2","has_update":true,"manifest_sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","etag":"cache"}';;
  esac;;
apply) echo '{"message":"ok","stage":"done","progress":100}';;
*) exit 1;;
esac
`
	if err := os.WriteFile(fixture, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	m := NewManager("/bin/sh", fixture, root, root, "test-only", nil)
	a, b := "https://a.invalid/manifest", "https://b.invalid/manifest"
	if _, status, _ := m.Apply(a); status != http.StatusConflict {
		t.Fatal("unchecked install accepted")
	}
	for _, url := range []string{a, a, b} {
		state, status, err := m.Check(url)
		if err != nil || status != 200 || state.Plan["has_update"] != true {
			t.Fatal("check lost plan", err, state.Plan)
		}
	}
	if _, status, _ := m.Apply(a); status != http.StatusConflict {
		t.Fatal("changed source accepted")
	}
	if _, _, err := m.Check("https://unavailable.invalid/manifest"); err == nil {
		t.Fatal("expected check failure")
	}
	if _, status, _ := m.Apply(b); status != http.StatusConflict {
		t.Fatal("stale plan accepted")
	}
	if _, _, err := m.Check(b); err != nil {
		t.Fatal(err)
	}
	if _, status, err := m.Apply(b); err != nil || status != 202 {
		t.Fatal(status, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for m.Status().Running && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	state := m.Status()
	if state.Status != "succeeded" || state.Plan != nil || state.ETag != "" {
		t.Fatal(state)
	}
	raw, err := os.ReadFile(filepath.Join(root, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	calls := string(raw)
	if strings.Count(calls, "--etag cache") != 1 || !strings.Contains(calls, "--expected-manifest "+strings.Repeat("0123456789abcdef", 4)) || strings.Count(calls, "--require-https") != 6 || strings.Count(calls, "--pubkey test-only") != 6 {
		t.Fatal(calls)
	}
}
