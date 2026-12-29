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

package hardware

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var reConnector = regexp.MustCompile(`^card[0-9]+-HDMI-A-[0-9]+$`)

// EdidManager 封装板端 scripts/board/edid_cloner.py 的只读操作（status / capture）：
// 控制服务保持 PrivateDevices=true，所有写入/首绑/恢复 HDMI IN 的硬件操作必须唯一经由 aiyolo-vision IPC 串行执行（E06）。
type EdidManager struct {
	pythonBin  string
	scriptPath string
	stateDir   string
}

func NewEdidManager(pythonBin, scriptPath, stateDir string) (*EdidManager, error) {
	if strings.TrimSpace(pythonBin) == "" {
		pythonBin = "python3"
	}
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		return nil, err
	}
	return &EdidManager{
		pythonBin:  pythonBin,
		scriptPath: scriptPath,
		stateDir:   stateDir,
	}, nil
}

func (m *EdidManager) runJSON(args ...string) (map[string]any, int, error) {
	full := append([]string{m.scriptPath}, args...)
	cmd := exec.Command(m.pythonBin, full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()

	var parsed map[string]any
	if out := bytes.TrimSpace(stdout.Bytes()); len(out) > 0 {
		_ = json.Unmarshal(out, &parsed)
	}
	if err != nil {
		if parsed != nil {
			if msg, ok := parsed["error"].(string); ok && msg != "" {
				return parsed, http.StatusBadRequest, errors.New(msg)
			}
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return parsed, http.StatusInternalServerError, fmt.Errorf("edid helper failed: %s", msg)
	}
	if parsed == nil {
		return map[string]any{"ok": true}, http.StatusOK, nil
	}
	return parsed, http.StatusOK, nil
}

func (m *EdidManager) Status() (map[string]any, error) {
	res, _, err := m.runJSON("status", "--state-dir", m.stateDir)
	return res, err
}

func (m *EdidManager) Capture(connector, mode, profile string, blocks int) (map[string]any, int, error) {
	if mode == "" {
		mode = "exact"
	}
	if mode != "exact" && mode != "safe_clamp" {
		return nil, http.StatusBadRequest, errors.New("mode 仅支持 exact（1:1逐字节一致）或 safe_clamp（兼容裁剪）")
	}
	// Exact capture always follows the complete source. A client-supplied
	// block count is neither a crop request nor proof of hardware capacity.
	args := []string{"capture", "--state-dir", m.stateDir, "--mode", mode}
	if mode == "safe_clamp" {
		if profile == "" {
			profile = "1080p60"
		}
		if profile != "1080p60" && profile != "1080p120" {
			return nil, http.StatusBadRequest, errors.New("profile 仅支持 1080p60 或 1080p120")
		}
		if blocks == 0 {
			blocks = 2
		}
		if blocks != 1 && blocks != 2 {
			return nil, http.StatusBadRequest, errors.New("兼容裁剪仅支持 1 或 2 块")
		}
		args = append(args, "--profile", profile, "--blocks", strconv.Itoa(blocks))
	}
	if strings.TrimSpace(connector) != "" {
		if !reConnector.MatchString(connector) {
			return nil, http.StatusBadRequest, errors.New("非法 HDMI OUT 连接器名称")
		}
		args = append(args, "--connector", connector)
	}
	return m.runJSON(args...)
}

// ValidateConnector 校验 HDMI OUT DRM 连接器名格式，供首绑与只读采集共用。
func ValidateConnector(connector string) bool {
	return reConnector.MatchString(connector)
}

func (m *EdidManager) Apply(_ bool) (map[string]any, int, error) {
	return nil, http.StatusForbidden, errors.New("aiyolo-ctl 在 PrivateDevices=true 下禁止直接写入 HDMI IN EDID，必须经由 aiyolo-vision 串行执行")
}

func (m *EdidManager) Restore() (map[string]any, int, error) {
	return nil, http.StatusForbidden, errors.New("aiyolo-ctl 在 PrivateDevices=true 下禁止直接恢复 HDMI IN EDID，必须经由 aiyolo-vision 串行执行")
}
