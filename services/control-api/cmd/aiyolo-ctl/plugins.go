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

package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// Plugins are data only. No HTML, remote resources, file paths or code.
type pluginMeta struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}
type pluginBundle struct {
	pluginMeta
	Schema int    `json:"schema"`
	Rules  []rule `json:"rules"`
}

var pluginID = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}([.][a-z0-9_-]{1,32}){1,3}$`)
var pluginVersion = regexp.MustCompile(`^[0-9]{1,6}[.][0-9]{1,6}[.][0-9]{1,6}$`)

func (m pluginMeta) valid() bool {
	return pluginID.MatchString(m.ID) && pluginVersion.MatchString(m.Version) && len([]rune(m.Name)) <= 40 && strings.TrimSpace(m.Name) != "" && !strings.ContainsAny(m.Name, "\r\n")
}
func addPlugin(rs []rule, p pluginBundle) ([]rule, error) {
	if p.Schema != 1 || !p.valid() || len(p.Rules) == 0 || len(p.Rules) > 16 {
		return nil, errors.New("插件格式、版本或规则数量无效")
	}
	next := append([]rule{}, rs...)
	for _, r := range rs {
		if r.Plugin != nil && r.Plugin.ID == p.ID {
			return nil, errors.New("同名插件已安装，请先卸载旧版")
		}
	}
	for _, r := range p.Rules {
		if r.Plugin != nil {
			return nil, errors.New("不允许嵌套插件")
		}
		r.Plugin = &p.pluginMeta
		r.Enabled = false
		next = append(next, r)
	}
	return next, validateRules(next)
}
func (s *Server) handlePlugins(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	if s.auto == nil {
		fail(503, "服务尚未启动")
		return
	}
	if r.Method == http.MethodGet {
		s.auto.mu.Lock()
		defer s.auto.mu.Unlock()
		plugins := map[string]pluginBundle{}
		for _, rule := range s.auto.rules {
			if rule.Plugin == nil {
				continue
			}
			m := *rule.Plugin
			item := plugins[m.ID]
			item.Schema = 1
			item.pluginMeta = m
			rule.Plugin = nil
			item.Rules = append(item.Rules, rule)
			plugins[m.ID] = item
		}
		writeJSON(w, 200, map[string]any{"plugins": plugins, "revision": s.auto.revision})
		return
	}
	if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fail(400, "需要 JSON 请求")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host {
		fail(403, "拒绝跨站写入")
		return
	}
	var req struct {
		Op       string       `json:"op"`
		Revision *uint64      `json:"revision"`
		Plugin   pluginBundle `json:"plugin"`
		ID       string       `json:"id"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24576))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF {
		fail(400, "插件存在未知字段或格式错误")
		return
	}
	a := s.auto
	a.mu.Lock()
	defer a.mu.Unlock()
	if req.Revision == nil || *req.Revision != a.revision {
		fail(409, "规则已变化，请刷新")
		return
	}
	next := []rule{}
	switch req.Op {
	case "inspect", "install":
		var err error
		next, err = addPlugin(a.rules, req.Plugin)
		if err != nil {
			fail(400, err.Error())
			return
		}
		if req.Op == "inspect" {
			writeJSON(w, 200, map[string]any{"rules": next[len(a.rules):]})
			return
		}
	case "uninstall":
		for _, rule := range a.rules {
			if rule.Plugin == nil || rule.Plugin.ID != req.ID {
				next = append(next, rule)
			}
		}
		if len(next) == len(a.rules) {
			fail(404, "插件不存在")
			return
		}
	default:
		fail(400, "不支持的插件操作")
		return
	}
	if err := a.commit(s, next); err != nil {
		fail(409, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "revision": a.revision})
}

func sdkCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	writeJSON(w, 200, map[string]any{"brand": "MT血手 · MTKMBOX", "api_version": 1, "plugin_schema": 1,
		"plugin_type": "rules", "max_plugin_rules": 16, "max_rules": 32, "agent_scopes": []string{"validate", "propose", "events"},
		"actions": []string{"event", "start_detection", "stop_detection", "circle_test", "follow_target"}, "conditions": []string{"present", "absent", "button"},
		"stop_px":             map[string]int{"default": slowTolerance, "min": 0, "max": 32},
		"slowdown_power":      map[string]float64{"default": 1, "min": 0.5, "max": 2},
		"reverse_damping_pct": map[string]int{"default": 50, "min": 0, "max": 100},
		"slowdown_px":         map[string]int{"default": 0, "min": slowTolerance + 1, "max": 8192, "tolerance": slowTolerance},
		"lead_ms":             map[string]int{"default": 0, "min": 0, "max": 40},
		"anti_overshoot":      map[string]bool{"default": false}, "max_radius_px": 32, "move_scale": map[string]float64{"min": minMoveScale, "max": maxMoveScale, "default": 1}, "requires_review": true, "executes_uploaded_code": false})
}
