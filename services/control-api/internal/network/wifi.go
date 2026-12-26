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

package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

type WifiManager struct {
	pythonBin  string
	scriptPath string
}

func NewWifiManager(pythonBin, scriptPath string) *WifiManager {
	if pythonBin == "" {
		pythonBin = "python3"
	}
	return &WifiManager{pythonBin: pythonBin, scriptPath: scriptPath}
}

func (w *WifiManager) runJSON(stdinText string, args ...string) (map[string]any, error) {
	fullArgs := append([]string{w.scriptPath}, args...)
	cmd := exec.Command(w.pythonBin, fullArgs...)
	if stdinText != "" {
		cmd.Stdin = strings.NewReader(stdinText)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()

	var payload map[string]any
	if json.Unmarshal(stdout.Bytes(), &payload) == nil && payload != nil {
		if err != nil {
			if msg, ok := payload["error"].(string); ok && msg != "" {
				return payload, errors.New(msg)
			}
			return payload, fmt.Errorf("network script failed: %w", err)
		}
		return payload, nil
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return nil, errors.New("empty response from network_manager.py")
}

func (w *WifiManager) Status(hostname, ethIface, fallbackIP string) (map[string]any, error) {
	if hostname == "" {
		hostname = "mtbox"
	}
	if ethIface == "" {
		ethIface = "auto"
	}
	if fallbackIP == "" {
		fallbackIP = "192.168.168.50/24"
	} else if !strings.Contains(fallbackIP, "/") {
		fallbackIP += "/24"
	}
	return w.runJSON("", "status", "--hostname", hostname, "--eth-iface", ethIface, "--fallback-ip", fallbackIP)
}

func (w *WifiManager) Scan() (map[string]any, error) {
	return w.runJSON("", "wifi-scan")
}

func (w *WifiManager) Connect(ssid, password string, hidden bool) (map[string]any, error) {
	s := strings.TrimSpace(ssid)
	if s == "" || len(s) > 64 {
		return nil, errors.New("Wi-Fi 名称 (SSID) 不能为空且不超过 64 字符")
	}
	args := []string{"wifi-connect", "--ssid", s}
	stdinText := ""
	if password != "" {
		args = append(args, "--password", "-")
		stdinText = password + "\n"
	}
	if hidden {
		args = append(args, "--hidden")
	}
	return w.runJSON(stdinText, args...)
}

func (w *WifiManager) Forget(name string) (map[string]any, error) {
	n := strings.TrimSpace(name)
	if n == "" {
		return nil, errors.New("请指定要移除的 Wi-Fi 名称")
	}
	return w.runJSON("", "wifi-forget", "--name", n)
}

// WiredTarget pins the active NetworkManager profile across the rollback window.
type WiredTarget struct {
	Interface string
	UUID      string
}

func (w *WifiManager) ApplyEthernet(iface, mode, staticIP string, prefix int, gateway string, dns []string, hostname, expectedUUID string) (map[string]any, error) {
	if iface == "" {
		iface = "auto"
	}
	if mode == "" {
		mode = "dhcp"
	}
	args := []string{"apply-eth", "--eth-iface", iface, "--mode", mode}
	if expectedUUID != "" {
		args = append(args, "--expected-uuid", expectedUUID)
	}
	if strings.TrimSpace(hostname) != "" {
		args = append(args, "--hostname", strings.TrimSpace(hostname))
	}
	if mode == "static" {
		if strings.TrimSpace(staticIP) == "" {
			return nil, errors.New("静态 IP 模式必须填写 static_ip")
		}
		if prefix < 8 || prefix > 30 {
			prefix = 24
		}
		args = append(args, "--static-ip", fmt.Sprintf("%s/%d", strings.TrimSpace(staticIP), prefix))
		if strings.TrimSpace(gateway) != "" {
			args = append(args, "--gateway", strings.TrimSpace(gateway))
		}
		if len(dns) > 0 {
			args = append(args, "--dns", strings.Join(dns, ","))
		}
	}
	return w.runJSON("", args...)
}
