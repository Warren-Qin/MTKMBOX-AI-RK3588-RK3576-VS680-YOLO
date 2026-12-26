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
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type SnapshotInfo struct {
	Snapshot    string `json:"snapshot"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	CreatedAt   string `json:"created_at"`
}

type State struct {
	Simulated      bool           `json:"simulated"`
	CurrentVersion string         `json:"current_version"`
	Running        bool           `json:"running"`
	Status         string         `json:"status"` // idle | checking | updating | succeeded | failed
	Progress       int            `json:"progress"`
	Stage          string         `json:"stage"`
	Message        string         `json:"message"`
	LastCheckedAt  string         `json:"last_checked_at,omitempty"`
	ETag           string         `json:"etag,omitempty"`
	Plan           map[string]any `json:"plan,omitempty"`
	Snapshots      []SnapshotInfo `json:"snapshots"`
	Logs           []string       `json:"logs"`
}

type Manager struct {
	mu            sync.Mutex
	checkedURL    string
	checking      bool
	pythonBin     string
	scriptPath    string
	installDir    string
	backupDir     string
	pubKeyHex     string
	allowUnsigned bool
	requireHTTPS  bool
	state         State
	onLog         func(level, source, msg string)
}

func NewManager(pythonBin, scriptPath, installDir, backupDir, pubKeyHex string, onLog func(level, source, msg string)) *Manager {
	if pythonBin == "" {
		pythonBin = "python3"
	}
	pk := strings.TrimSpace(pubKeyHex)
	initMsg := "待手动点击检查更新（默认不后台轮询以节省服务器流量）"
	if pk == "" {
		initMsg = "未配置受信 Ed25519 公钥（/etc/aiyolo/ota_pubkey.hex），远程在线安装已默认禁用"
	}
	m := &Manager{
		pythonBin:     pythonBin,
		scriptPath:    scriptPath,
		installDir:    installDir,
		backupDir:     backupDir,
		pubKeyHex:     pk,
		allowUnsigned: false,
		requireHTTPS:  true,
		onLog:         onLog,
		state: State{
			Simulated:      false,
			CurrentVersion: readVersion(installDir),
			Status:         "idle",
			Stage:          "idle",
			Message:        initMsg,
			Snapshots:      listSnapshots(backupDir),
			Logs:           []string{},
		},
	}
	return m
}

func readVersion(installDir string) string {
	raw, err := os.ReadFile(filepath.Join(installDir, "VERSION"))
	if err != nil {
		return "1.0.0"
	}
	v := strings.TrimSpace(string(raw))
	if v == "" {
		return "1.0.0"
	}
	return v
}

func listSnapshots(backupDir string) []SnapshotInfo {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return []SnapshotInfo{}
	}
	out := make([]SnapshotInfo, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "ota_") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(backupDir, e.Name(), "snapshot.json"))
		if err != nil {
			continue
		}
		var info SnapshotInfo
		if json.Unmarshal(raw, &info) == nil && info.Snapshot != "" {
			out = append(out, info)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Snapshot > out[j].Snapshot })
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func (m *Manager) Status() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.CurrentVersion = readVersion(m.installDir)
	m.state.Snapshots = listSnapshots(m.backupDir)
	cp := m.state
	cp.Logs = append([]string(nil), m.state.Logs...)
	cp.Snapshots = append([]SnapshotInfo(nil), m.state.Snapshots...)
	return cp
}

func (m *Manager) Check(manifestURL string) (State, int, error) {
	urlStr := strings.TrimSpace(manifestURL)
	if urlStr == "" {
		return m.Status(), http.StatusBadRequest, errors.New("请先配置增量更新清单地址 (manifest_url)")
	}
	if m.requireHTTPS && !strings.HasPrefix(strings.ToLower(urlStr), "https://") {
		return m.Status(), http.StatusForbidden, errors.New("生产模式强制要求可信 HTTPS 更新源 (https://)")
	}
	if !m.allowUnsigned && m.pubKeyHex == "" {
		return m.Status(), http.StatusForbidden, errors.New("未配置受信 Ed25519 公钥（/etc/aiyolo/ota_pubkey.hex），已禁止远程检查与安装")
	}
	m.mu.Lock()
	if m.state.Running || m.checking {
		m.mu.Unlock()
		return m.Status(), http.StatusConflict, errors.New("已有增量更新任务正在执行，请稍候")
	}
	m.checking = true
	etag := ""
	previous := m.state.Plan
	if m.checkedURL == urlStr && previous != nil && previous["current_version"] == readVersion(m.installDir) {
		etag = m.state.ETag
	}
	m.checkedURL, m.state.ETag, m.state.Plan = "", "", nil
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.checking = false; m.mu.Unlock() }()

	args := []string{m.scriptPath, "check", "--install-dir", m.installDir, "--manifest-url", urlStr}
	if etag != "" {
		args = append(args, "--etag", etag)
	}
	if m.pubKeyHex != "" {
		args = append(args, "--pubkey", m.pubKeyHex)
	}
	if m.requireHTTPS {
		args = append(args, "--require-https")
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(m.pythonBin, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return m.Status(), http.StatusBadGateway, fmt.Errorf("检查更新失败: %s", msg)
	}

	var plan map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &plan); err != nil {
		return m.Status(), http.StatusInternalServerError, fmt.Errorf("解析更新清单失败: %w", err)
	}

	m.mu.Lock()
	m.checkedURL = urlStr
	m.state.LastCheckedAt = time.Now().UTC().Format(time.RFC3339)
	if newETag, ok := plan["etag"].(string); ok && newETag != "" {
		m.state.ETag = newETag
	}
	if notMod, _ := plan["not_modified"].(bool); notMod {
		if etag != "" {
			m.state.Plan = previous
		}
		m.state.Message = "更新清单没有变化（HTTP 304）"
	} else {
		m.state.Plan = plan
		if hasUpd, _ := plan["has_update"].(bool); hasUpd {
			m.state.Message = fmt.Sprintf("发现新版本 %v（较全量节省 %v%% 流量）", plan["target_version"], plan["saved_pct"])
		} else {
			m.state.Message = fmt.Sprintf("当前已是最新版本 %s", readVersion(m.installDir))
		}
	}
	msg := m.state.Message
	m.mu.Unlock()
	if m.onLog != nil {
		m.onLog("info", "ota", msg)
	}
	return m.Status(), http.StatusOK, nil
}

func (m *Manager) Apply(manifestURL string) (State, int, error) {
	urlStr := strings.TrimSpace(manifestURL)
	if urlStr == "" {
		return m.Status(), http.StatusBadRequest, errors.New("请先配置增量更新清单地址 (manifest_url)")
	}
	if m.requireHTTPS && !strings.HasPrefix(strings.ToLower(urlStr), "https://") {
		return m.Status(), http.StatusForbidden, errors.New("生产模式强制要求可信 HTTPS 更新源 (https://)")
	}
	if !m.allowUnsigned && m.pubKeyHex == "" {
		return m.Status(), http.StatusForbidden, errors.New("未配置受信 Ed25519 公钥（/etc/aiyolo/ota_pubkey.hex），已禁止远程在线安装")
	}
	m.mu.Lock()
	if m.state.Running || m.checking {
		m.mu.Unlock()
		return m.Status(), http.StatusConflict, errors.New("已有增量更新任务正在执行，请勿重复提交")
	}
	expected, _ := m.state.Plan["manifest_sha256"].(string)
	if m.checkedURL != urlStr || len(expected) != 64 || m.state.Plan["has_update"] != true || m.state.Plan["current_version"] != readVersion(m.installDir) {
		m.mu.Unlock()
		return m.Status(), http.StatusConflict, errors.New("请先检查并确认当前更新源的新版本")
	}
	m.state.Running = true
	m.state.Status = "updating"
	m.state.Progress = 2
	m.state.Stage = "starting"
	m.state.Message = "开始执行省流增量更新..."
	m.state.Logs = []string{"开始执行省流增量更新"}
	m.mu.Unlock()

	applyArgs := []string{
		m.scriptPath, "apply",
		"--install-dir", m.installDir,
		"--manifest-url", urlStr,
		"--backup-dir", m.backupDir,
		"--expected-manifest", expected,
		"--restart-services",
	}
	if m.pubKeyHex != "" {
		applyArgs = append(applyArgs, "--pubkey", m.pubKeyHex)
	}
	if m.requireHTTPS {
		applyArgs = append(applyArgs, "--require-https")
	}
	go m.runSubprocess(applyArgs, "增量更新")

	return m.Status(), http.StatusAccepted, nil
}

func (m *Manager) Rollback(snapshotName string) (State, int, error) {
	snaps := listSnapshots(m.backupDir)
	if len(snaps) == 0 {
		return m.Status(), http.StatusBadRequest, errors.New("暂无可回滚的增量更新快照")
	}
	target := strings.TrimSpace(snapshotName)
	if target == "" {
		target = snaps[0].Snapshot
	}
	if strings.Contains(target, "/") || strings.Contains(target, "\\") || strings.Contains(target, "..") {
		return m.Status(), http.StatusBadRequest, errors.New("非法快照名称")
	}
	if target != snaps[0].Snapshot || snaps[0].ToVersion != readVersion(m.installDir) {
		return m.Status(), http.StatusConflict, errors.New("只能逐次回滚本机最近一次更新")
	}
	snapDir := filepath.Join(m.backupDir, target)

	m.mu.Lock()
	if m.state.Running || m.checking {
		m.mu.Unlock()
		return m.Status(), http.StatusConflict, errors.New("已有更新任务正在执行")
	}
	m.state.Running = true
	m.state.Status = "updating"
	m.state.Progress = 10
	m.state.Stage = "rollback"
	m.state.Message = fmt.Sprintf("正在回滚至快照 %s...", target)
	m.state.Logs = []string{m.state.Message}
	m.mu.Unlock()

	go m.runSubprocess([]string{
		m.scriptPath, "rollback",
		"--install-dir", m.installDir,
		"--snapshot-dir", snapDir,
		"--restart-services",
	}, "版本回滚")

	return m.Status(), http.StatusAccepted, nil
}

func (m *Manager) runSubprocess(args []string, label string) {
	defer func() {
		m.mu.Lock()
		m.state.Running = false
		m.state.CurrentVersion = readVersion(m.installDir)
		m.state.Snapshots = listSnapshots(m.backupDir)
		m.mu.Unlock()
	}()

	cmd := exec.Command(m.pythonBin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.setFailed(fmt.Sprintf("%s 启动失败: %v", label, err))
		return
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		m.setFailed(fmt.Sprintf("%s 启动失败: %v", label, err))
		return
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Progress *int   `json:"progress"`
			Stage    string `json:"stage"`
			Message  string `json:"message"`
		}
		m.mu.Lock()
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Message != "" {
			if ev.Progress != nil {
				m.state.Progress = *ev.Progress
			}
			if ev.Stage != "" {
				m.state.Stage = ev.Stage
			}
			m.state.Message = ev.Message
			m.state.Logs = append(m.state.Logs, ev.Message)
		} else {
			m.state.Logs = append(m.state.Logs, line)
		}
		if len(m.state.Logs) > 80 {
			m.state.Logs = m.state.Logs[len(m.state.Logs)-80:]
		}
		m.mu.Unlock()
	}

	if err := cmd.Wait(); err != nil {
		m.mu.Lock()
		msg := m.state.Message
		m.mu.Unlock()
		if msg == "" || !strings.Contains(msg, "失败") && !strings.Contains(msg, "请") {
			msg = label + "失败，请检查网络、空间和执行日志"
		}
		m.setFailed(msg)
		return
	}

	m.mu.Lock()
	m.state.Status = "succeeded"
	m.state.Progress = 100
	m.state.Stage = "done"
	m.state.Plan = nil
	m.state.ETag = ""
	msg := m.state.Message
	m.mu.Unlock()
	if m.onLog != nil {
		m.onLog("info", "ota", msg)
	}
}

func (m *Manager) setFailed(msg string) {
	m.mu.Lock()
	m.state.Status = "failed"
	m.state.Stage = "error"
	m.state.Message = msg
	m.mu.Unlock()
	if m.onLog != nil {
		m.onLog("warn", "ota", msg)
	}
}
