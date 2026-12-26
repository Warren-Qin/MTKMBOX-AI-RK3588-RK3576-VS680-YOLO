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

package debugcap

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
)

var (
	reSessionID = regexp.MustCompile(`^cap-[a-f0-9]{12}$`)
	reFrameFile = regexp.MustCompile(`^(?:raw|overlay)_\d{3}\.jpg$`)
)

type Manager struct {
	mu          sync.Mutex
	rootDir     string
	recording   bool
	activeMode  string
	elapsedSec  float64
	durationSec float64
}

func NewManager(rootDir string) (*Manager, error) {
	if err := os.MkdirAll(rootDir, 0o750); err != nil {
		return nil, err
	}
	return &Manager{rootDir: rootDir}, nil
}

func (m *Manager) Status() map[string]any {
	m.mu.Lock()
	rec := m.recording
	mode := m.activeMode
	el := m.elapsedSec
	dur := m.durationSec
	m.mu.Unlock()

	sessions := m.listSavedSessions()
	return map[string]any{
		"simulated":      false,
		"recording":      rec,
		"mode":           mode,
		"elapsed_sec":    el,
		"duration_sec":   dur,
		"max_keyframes":  16,
		"image_mode":     "raw_and_overlay",
		"sessions":       sessions,
		"vision_pending": "待连接 aiyolo-vision Unix Socket 后可抓取实时 HDMI 帧双图；历史已落盘会话可直接预览与下载",
	}
}

func (m *Manager) listSavedSessions() []map[string]any {
	entries, err := os.ReadDir(m.rootDir)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || !reSessionID.MatchString(e.Name()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(m.rootDir, e.Name(), "summary.json"))
		if err != nil {
			continue
		}
		var obj map[string]any
		if json.Unmarshal(raw, &obj) == nil && obj != nil {
			out = append(out, obj)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ti, _ := out[i]["created_at"].(string)
		tj, _ := out[j]["created_at"].(string)
		return ti > tj
	})
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

func (m *Manager) ResolveFramePath(sessionID, filename string) (string, error) {
	if !reSessionID.MatchString(sessionID) || !reFrameFile.MatchString(filename) {
		return "", errors.New("非法的会话 ID 或帧文件名")
	}
	p := filepath.Join(m.rootDir, sessionID, "frames", filename)
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errors.New("找不到指定诊断帧图像")
	}
	return p, nil
}

func (m *Manager) ResolveZipPath(sessionID string) (string, error) {
	if !reSessionID.MatchString(sessionID) {
		return "", errors.New("非法的会话 ID")
	}
	p := filepath.Join(m.rootDir, sessionID, "aiyolo-debug-"+sessionID+".zip")
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errors.New("找不到指定诊断压缩包")
	}
	return p, nil
}

func (m *Manager) DeleteSession(sessionID string) error {
	if !reSessionID.MatchString(sessionID) {
		return errors.New("非法的会话 ID")
	}
	target := filepath.Join(m.rootDir, sessionID)
	if _, err := os.Stat(target); err != nil {
		return errors.New("会话不存在")
	}
	return os.RemoveAll(target)
}
