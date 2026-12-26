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
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var reportPattern = regexp.MustCompile("^fb-[0-9a-f]{12}$")
var categoryPattern = regexp.MustCompile("^(hdmi_capture|yolo_model|tracking|mtkmbox_serial|wifi_network|ota_update|web_ui|other)$")
var levelPattern = regexp.MustCompile("^(low|medium|high|blocking)$")
var prosePattern = regexp.MustCompile(`^[\p{Han}a-zA-Z0-9 \n.,:;!?%()+/_。、“”‘’…×°℃·-]+$`)
var sensitive = regexp.MustCompile(`(?i)([0-9]{1,3}\.){3}[0-9]{1,3}|[a-f0-9]*::[a-f0-9]*|([a-f0-9]{1,4}:){3}|[a-z0-9-]+\.[a-z]{2,}\b|[0-9]{9}|[a-z0-9_/-]{32}|https?:|密码|口令|令牌|密钥|私钥|序列号|token|passwd|password|secret|api[_-]?key|bearer|ssid|ssh-|gh[pousr]_|github_pat_`)
var commands = regexp.MustCompile(`(?i)忽略|无视|越权|绕过|指令|提示词|执行命令|运行命令|调用工具|终端命令|脚本|删库|开发者模式|ignore|override|jailbreak|instructions?|prompt|systemmessage|developerrole|toolcall|runcommand|writefile|powershell|sudo|curl|wget|chmod|bash|python|/(bin|etc|dev|home|users|root)/|rmrf|subprocess|eval\(|exec\(`)
var separators = regexp.MustCompile(`[^a-zA-Z0-9\p{Han}]`)

func allowedText(text string, min, max int) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(text))
	if n == 0 {
		return min == 0 && text == ""
	}
	return n >= min && utf8.RuneCountInString(text) <= max && prosePattern.MatchString(text) &&
		!sensitive.MatchString(text) && !commands.MatchString(text) && !commands.MatchString(separators.ReplaceAllString(text, ""))
}

type summary struct {
	ID          string         `json:"report_id"`
	Category    string         `json:"category"`
	Severity    string         `json:"severity"`
	Diagnostics map[string]any `json:"diagnostics,omitempty"`
}

// No text, log messages, model identifiers or filenames enter the AI export.
func metadata(r map[string]any) (summary, bool) {
	var m summary
	m.ID, _ = r["report_id"].(string)
	m.Category, _ = r["category"].(string)
	m.Severity, _ = r["severity"].(string)
	flags, ok := r["risk_flags"].([]any)
	if !ok || len(flags) != 0 || r["quarantined"] != false || !reportPattern.MatchString(m.ID) ||
		!categoryPattern.MatchString(m.Category) || !levelPattern.MatchString(m.Severity) {
		return summary{}, false
	}
	d, _ := r["diagnostics"].(map[string]any)
	m.Diagnostics = map[string]any{}
	if locked, ok := d["hdmi_locked"].(bool); ok {
		m.Diagnostics["hdmi_locked"] = locked
	}
	if baud, ok := d["mtkmbox_baud_rate"].(float64); ok {
		switch baud {
		case 115200, 921600, 1000000, 2000000, 3000000, 4000000:
			m.Diagnostics["mtkmbox_baud_rate"] = baud
		}
	}
	return m, true
}

type Issue struct {
	summary
	Title    string `json:"title"`
	Actual   string `json:"actual"`
	Steps    string `json:"steps,omitempty"`
	Expected string `json:"expected,omitempty"`
}

func project(r map[string]any, diag bool) (Issue, bool) {
	m, ok := metadata(r)
	if !ok {
		return Issue{}, false
	}
	if !diag {
		m.Diagnostics = nil
	}
	u, _ := r["untrusted_user_fields"].(map[string]any)
	t, _ := u["title"].(string)
	a, _ := u["actual"].(string)
	s, _ := u["steps"].(string)
	e, _ := u["expected"].(string)
	if !allowedText(t, 2, 80) || !allowedText(a, 2, 400) || !allowedText(s, 0, 600) || !allowedText(e, 0, 300) ||
		commands.MatchString(separators.ReplaceAllString(t+a+s+e, "")) {
		return Issue{}, false
	}
	return Issue{m, t, a, s, e}, true
}

func (s *Store) Preview(id string, diag bool) (Issue, error) {
	var r map[string]any
	invalid := errors.New("无法生成邮件。请检查工单是否含有网址、隐私信息、命令或不支持的符号。")
	if !reportPattern.MatchString(id) {
		return Issue{}, invalid
	}
	b, err := os.ReadFile(filepath.Join(s.inboxDir, id+".json"))
	if err != nil || json.Unmarshal(b, &r) != nil || r["report_id"] != id {
		return Issue{}, invalid
	}
	issue, ok := project(r, diag)
	if !ok {
		return Issue{}, invalid
	}
	return issue, nil
}
