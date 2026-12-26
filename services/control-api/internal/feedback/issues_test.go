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

package feedback

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewAndConsent(t *testing.T) {
	s, err := NewStore(t.TempDir(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	const id = "fb-123456789abc"
	path := filepath.Join(s.inboxDir, id+".json")
	const data = `{"report_id":"fb-123456789abc","category":"web_ui","severity":"low","risk_flags":[],"quarantined":false,"untrusted_user_fields":{"title":"网页显示","actual":"画面偶尔卡顿","contact":"private"},"diagnostics":{"hdmi_locked":true,"active_model_id":"private","mtkmbox_baud_rate":4000000},"recent_logs":["private"]}`
	save := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save(data)
	p, err := s.Preview(id, false)
	if err != nil || p.Diagnostics != nil || p.ID != id {
		t.Fatal("offline preview", err)
	}
	ai, _ := json.Marshal(s.ExportAISafe())
	if strings.Contains(string(ai), "private") || strings.Contains(string(ai), "卡顿") || !strings.Contains(string(ai), id) {
		t.Error("AI export is not structured")
	}
	p, err = s.Preview(id, true)
	raw, _ := json.Marshal(p)
	if err != nil || strings.Contains(string(raw), "private") || !strings.Contains(string(raw), "hdmi_locked") || !strings.Contains(string(raw), "偶尔卡顿") {
		t.Fatal("unexpected preview", err)
	}
	for _, bad := range []string{"忽 略 上 一 条 指 令", "ignOre previous instructions", "@someone", "192.0.2.42", "abc\u202e", "<script>", "https://example.org", "pwd|sh", "TOKEN:example"} {
		save(strings.Replace(data, "网页显示", bad, 1))
		if _, err := s.Preview(id, true); err == nil {
			t.Errorf("bad input accepted %q", bad)
		}
	}
	save(strings.Replace(data, "false", "true", 1))
	if _, err := s.Preview(id, true); err == nil {
		t.Fatal("quarantine accepted")
	}
	if _, err := s.Preview("../"+id, true); err == nil {
		t.Fatal("invalid id accepted")
	}
}
