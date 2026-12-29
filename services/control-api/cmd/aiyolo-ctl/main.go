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
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"aiyolo/control-api/internal/auth"
	"aiyolo/control-api/internal/config"
	"aiyolo/control-api/internal/debugcap"
	"aiyolo/control-api/internal/feedback"
	"aiyolo/control-api/internal/hardware"
	"aiyolo/control-api/internal/ipc"
	"aiyolo/control-api/internal/logs"
	"aiyolo/control-api/internal/models"
	"aiyolo/control-api/internal/network"
	"aiyolo/control-api/internal/ota"
	"aiyolo/control-api/internal/sysinfo"
)

var (
	reCalLabel = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,48}$`)
	reCandID   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{3,79}$`)
	reSHA256   = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
)

type ModelSwitchState struct {
	Status                  string `json:"status"`
	OpID                    string `json:"op_id,omitempty"`
	TargetModelID           string `json:"target_model_id,omitempty"`
	TargetSHA256            string `json:"target_sha256,omitempty"`
	TargetManifestSHA       string `json:"target_manifest_sha256,omitempty"`
	ExpectedModelID         string `json:"expected_model_id,omitempty"`
	ExpectedSHA256          string `json:"expected_sha256,omitempty"`
	ExpectedManifest        string `json:"expected_manifest_sha256,omitempty"`
	InitialVisionInstanceID string `json:"initial_vision_instance_id,omitempty"`
	LateSuccessCaught       bool   `json:"late_success_caught"`
	RuntimeRollbackOK       bool   `json:"runtime_rollback_ok"`
	ReconcilerActive        bool   `json:"reconciler_active"`
	ReconcilePhase          string `json:"reconcile_phase,omitempty"`
	StartupProbeOnly        bool   `json:"startup_probe_only,omitempty"`
	LastError               string `json:"last_error,omitempty"`
	UpdatedAt               string `json:"updated_at,omitempty"`
}

type Server struct {
	auto            *automation
	physicalSetup   bool
	pair            customerPair
	ssh             sshEnrollment
	cfgStore        *config.Store
	authMgr         *auth.Manager
	modelStore      *models.Store
	converter       *models.Converter
	otaMgr          *ota.Manager
	netGuard        *network.RollbackGuard
	wifiMgr         *network.WifiManager
	fbStore         *feedback.Store
	debugCapMgr     *debugcap.Manager
	edidMgr         *hardware.EdidManager
	logBuf          *logs.RingBuffer
	staticDir       string
	visionSock      string
	mtkmboxSock     string
	buttonFeed      buttonFeed
	calibrationDir  string
	otaPubKeyHex    string
	requireAuth     bool
	protectWrites   bool
	startTime       time.Time
	switchMu        sync.Mutex
	switchStateMu   sync.Mutex
	switchState     ModelSwitchState
	switchSeq       uint64
	switchBootID    string
	reconcilePollMs int
	reconcileSlowMs int
	stopCh          chan struct{}
	closeOnce       sync.Once
	netMu           sync.Mutex
	// Protected by netMu, replaced only when a new network transaction starts.
	rollbackTarget network.WiredTarget
	switchTimeout  time.Duration
	applyEthFn     func(config.NetworkConfig) error
}

func (s *Server) ensureStopCh() chan struct{} {
	s.switchStateMu.Lock()
	defer s.switchStateMu.Unlock()
	if s.stopCh == nil {
		s.stopCh = make(chan struct{})
	}
	return s.stopCh
}

func (s *Server) Close() {
	s.closeOnce.Do(func() {
		s.switchStateMu.Lock()
		if s.stopCh == nil {
			s.stopCh = make(chan struct{})
		}
		close(s.stopCh)
		s.switchStateMu.Unlock()
	})
}

func (s *Server) isClosed() bool {
	s.switchStateMu.Lock()
	ch := s.stopCh
	s.switchStateMu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func strictBoolField(m map[string]any, key string) (bool, bool) {
	if m == nil {
		return false, false
	}
	v, ok := m[key].(bool)
	return v, ok
}

func strictStringField(m map[string]any, key string) (string, bool) {
	if m == nil {
		return "", false
	}
	v, ok := m[key].(string)
	return v, ok
}

func (s *Server) pendingSwitchPath() string {
	return filepath.Join(s.modelStore.Dir(), "pending_model_switch.json")
}

func (s *Server) persistPendingSwitchLocked(st ModelSwitchState) {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	dst := s.pendingSwitchPath()
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return
	}
	_, wErr := f.Write(raw)
	sErr := f.Sync()
	cErr := f.Close()
	if wErr != nil || sErr != nil || cErr != nil {
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
	}
}

func (s *Server) clearPendingSwitchLocked() {
	_ = os.Remove(s.pendingSwitchPath())
}

func (s *Server) loadPendingSwitch() (ModelSwitchState, bool) {
	raw, err := os.ReadFile(s.pendingSwitchPath())
	if err != nil {
		return ModelSwitchState{}, false
	}
	var st ModelSwitchState
	if err := json.Unmarshal(raw, &st); err != nil {
		return ModelSwitchState{}, false
	}
	if st.Status != "unconfirmed_reconciling" && st.Status != "drift_detected" {
		return ModelSwitchState{}, false
	}
	return st, true
}

// resolveConfirmedActiveManifest 严格从已确认版本（revisions/<msha> / confirmed_manifest.json）读取当前生效模型元数据（G01）。
// 当 config 已固定摘要时绝不退回未确认候选索引，防止候选 B 污染测试图、诊断包与前端类别表。
func (s *Server) resolveConfirmedActiveManifest(cfg config.Config) (models.Manifest, bool) {
	id := strings.TrimSpace(cfg.Detection.ActiveModelID)
	if id == "" {
		return models.Manifest{}, false
	}
	sha := strings.ToLower(strings.TrimSpace(cfg.Detection.ActiveModelSHA256))
	msha := strings.ToLower(strings.TrimSpace(cfg.Detection.ActiveModelManifestSHA256))
	if cm, _, err := s.modelStore.VerifyConfirmedRevision(id, sha, msha); err == nil {
		return cm, true
	}
	if sha == "" && msha == "" {
		if cm, _, err := s.modelStore.VerifyConfirmedActive(id); err == nil {
			return cm, true
		}
		if m, ok := s.modelStore.Find(id); ok {
			m.ManifestSHA256 = models.CanonicalManifestSHA256(m)
			return m, true
		}
	}
	return models.Manifest{}, false
}

// validateSwitchSuccessReceipt 严格校验视觉端 SWITCH_MODEL 成功回执的全部必需字段与类型（G04）。
// 仅当 ok===true、model_loaded===true、op_id===wantOpID 且 (id, sha256, manifest_sha256) 三元组完整精确匹配时放行。
func validateSwitchSuccessReceipt(resp map[string]any, wantID, wantSHA, wantMSHA, wantOpID string) (bool, string) {
	okFlag, hasOK := strictBoolField(resp, "ok")
	if !hasOK || !okFlag {
		return false, ""
	}
	loaded, hasLoaded := strictBoolField(resp, "model_loaded")
	if !hasLoaded || !loaded {
		return false, "视觉端返回 ok=true 但缺少或声明 model_loaded!=true，拒绝确认生效"
	}
	gotOp, hasOp := strictStringField(resp, "op_id")
	if !hasOp || strings.TrimSpace(gotOp) == "" || gotOp != wantOpID {
		return false, fmt.Sprintf("视觉端回复缺少或错配 op_id（期望 %s，实际 %q）", wantOpID, gotOp)
	}
	gotID, hasID := strictStringField(resp, "active_model_id")
	if !hasID || gotID != wantID {
		return false, fmt.Sprintf("视觉端回复缺少或错配 active_model_id（期望 %s，实际 %q）", wantID, gotID)
	}
	gotSHA, hasSHA := strictStringField(resp, "active_model_sha256")
	if !hasSHA || !reSHA256.MatchString(gotSHA) || !strings.EqualFold(gotSHA, wantSHA) {
		return false, fmt.Sprintf("视觉端回复缺少或错配完整 active_model_sha256（期望 %s，实际 %q）", wantSHA, gotSHA)
	}
	gotMSHA, hasMSHA := strictStringField(resp, "active_model_manifest_sha256")
	if !hasMSHA || !reSHA256.MatchString(gotMSHA) || !strings.EqualFold(gotMSHA, wantMSHA) {
		return false, fmt.Sprintf("视觉端回复缺少或错配完整 active_model_manifest_sha256（期望 %s，实际 %q）", wantMSHA, gotMSHA)
	}
	return true, ""
}

func (s *Server) modelSwitchTimeout() time.Duration {
	if s.switchTimeout > 0 {
		return s.switchTimeout
	}
	return 15 * time.Second
}

func (s *Server) newSwitchOpID() string {
	s.switchStateMu.Lock()
	defer s.switchStateMu.Unlock()
	if s.switchBootID == "" {
		var b [6]byte
		if _, err := rand.Read(b[:]); err == nil {
			s.switchBootID = hex.EncodeToString(b[:])
		} else {
			s.switchBootID = fmt.Sprintf("%x", time.Now().UnixNano())
		}
	}
	s.switchSeq++
	return fmt.Sprintf("sw-%s-%d", s.switchBootID, s.switchSeq)
}

func (s *Server) getModelSwitchState() ModelSwitchState {
	s.switchStateMu.Lock()
	defer s.switchStateMu.Unlock()
	st := s.switchState
	if st.Status == "" {
		st.Status = "idle"
		st.RuntimeRollbackOK = true
	}
	return st
}

func (s *Server) setModelSwitchState(st ModelSwitchState) {
	s.switchStateMu.Lock()
	defer s.switchStateMu.Unlock()
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	s.switchState = st
}

func isIpcDialError(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

func visionMatchesExpected(visSt map[string]any, expID, expSHA, expMSHA string) bool {
	if visSt == nil {
		return false
	}
	gotID, _ := strictStringField(visSt, "active_model_id")
	gotSHA, _ := strictStringField(visSt, "active_model_sha256")
	gotMSHA, _ := strictStringField(visSt, "active_model_manifest_sha256")
	loaded, hasLoaded := strictBoolField(visSt, "model_loaded")
	if expID == "" {
		if !hasLoaded {
			return false
		}
		return !loaded && strings.TrimSpace(gotID) == ""
	}
	if !hasLoaded || !loaded {
		return false
	}
	if gotID != expID {
		return false
	}
	if expSHA != "" && !strings.EqualFold(gotSHA, expSHA) {
		return false
	}
	if expMSHA != "" && !strings.EqualFold(gotMSHA, expMSHA) {
		return false
	}
	return true
}

func (s *Server) rollbackVisionToExpected(expID, expSHA, expMSHA, rbOpID string) (bool, string) {
	if expID == "" {
		cmd := "UNLOAD_MODEL"
		if rbOpID != "" {
			cmd = "UNLOAD_MODEL " + rbOpID
		}
		rbResp, rbErr := ipc.QueryJSON(s.visionSock, cmd, s.modelSwitchTimeout())
		if rbErr != nil {
			return false, "首次激活失败后卸载视觉端模型失败: " + rbErr.Error()
		}
		rbOK, hasOK := strictBoolField(rbResp, "ok")
		gotOp, hasOp := strictStringField(rbResp, "op_id")
		if !hasOK || !rbOK || (rbOpID != "" && (!hasOp || gotOp != rbOpID)) || !visionMatchesExpected(rbResp, "", "", "") {
			return false, fmt.Sprintf("视觉端未能确认匹配 op_id=%s 卸载回到空闲状态 (resp=%v)", rbOpID, rbResp)
		}
		return true, ""
	}
	if !reSHA256.MatchString(expSHA) {
		return false, "缺少旧模型有效 SHA256，无法执行运行态补偿回退"
	}
	mshaTok := expMSHA
	if mshaTok == "" {
		mshaTok = "-"
	}
	cmd := fmt.Sprintf("SWITCH_MODEL %s %s %s %s", expID, expSHA, mshaTok, rbOpID)
	rbResp, rbErr := ipc.QueryJSON(s.visionSock, cmd, s.modelSwitchTimeout())
	if rbErr != nil {
		return false, "视觉端补偿回退通讯失败: " + rbErr.Error()
	}
	rbOK, hasOK := strictBoolField(rbResp, "ok")
	gotOp, hasOp := strictStringField(rbResp, "op_id")
	if !hasOK || !rbOK || (rbOpID != "" && (!hasOp || gotOp != rbOpID)) || !visionMatchesExpected(rbResp, expID, expSHA, expMSHA) {
		rbID, _ := strictStringField(rbResp, "active_model_id")
		rbSHA, _ := strictStringField(rbResp, "active_model_sha256")
		rbMSHA, _ := strictStringField(rbResp, "active_model_manifest_sha256")
		return false, fmt.Sprintf("视觉端补偿回退未确认匹配旧版本或 op_id 错配 (want_op=%s got_op=%q id=%s sha=%s msha=%s)", rbOpID, gotOp, rbID, rbSHA, rbMSHA)
	}
	return true, ""
}

// finishPostTrialFailureLocked 统一收口试跑后的所有失败退出路径（G02/G03）：
// 绝不遗留 switchState="switching"，且绝不在未启动后台对账器时宣称 unconfirmed_reconciling。
func (s *Server) finishPostTrialFailureLocked(
	opID, targetID, targetSHA, targetMSHA, expID, expSHA, expMSHA, initVisInst string,
	lateCaught, rtOK bool,
	rbErr string,
) string {
	if rtOK {
		st := ModelSwitchState{
			Status:                  "reconciled_rolled_back",
			OpID:                    opID,
			TargetModelID:           targetID,
			TargetSHA256:            targetSHA,
			TargetManifestSHA:       targetMSHA,
			ExpectedModelID:         expID,
			ExpectedSHA256:          expSHA,
			ExpectedManifest:        expMSHA,
			InitialVisionInstanceID: initVisInst,
			LateSuccessCaught:       lateCaught,
			RuntimeRollbackOK:       true,
			ReconcilerActive:        false,
			ReconcilePhase:          "resolved",
			LastError:               "",
		}
		s.setModelSwitchState(st)
		s.clearPendingSwitchLocked()
		return "rolled_back"
	}
	st := ModelSwitchState{
		Status:                  "unconfirmed_reconciling",
		OpID:                    opID,
		TargetModelID:           targetID,
		TargetSHA256:            targetSHA,
		TargetManifestSHA:       targetMSHA,
		ExpectedModelID:         expID,
		ExpectedSHA256:          expSHA,
		ExpectedManifest:        expMSHA,
		InitialVisionInstanceID: initVisInst,
		LateSuccessCaught:       lateCaught,
		RuntimeRollbackOK:       false,
		ReconcilerActive:        true,
		ReconcilePhase:          "fast",
		LastError:               rbErr,
	}
	s.setModelSwitchState(st)
	s.persistPendingSwitchLocked(st)
	go s.startSwitchReconciler(opID)
	return "unconfirmed_reconciling"
}

// reconcileModelRuntimeLocked 核对视觉端运行版本与 config.json 已确认版本（F04/G03）：
// 仅在发现漂移并成功补偿、或取得视觉端真实终态证据（同实例 op 终态失败 / 新实例重启后对齐）时收敛，严禁盲目按时间窗提前退出！
func (s *Server) reconcileModelRuntimeLocked() (reconciled bool, lateCaught bool) {
	st := s.getModelSwitchState()
	if st.Status != "unconfirmed_reconciling" && st.Status != "drift_detected" {
		return true, st.LateSuccessCaught
	}
	cfg := s.cfgStore.Get()
	expID := cfg.Detection.ActiveModelID
	expSHA := cfg.Detection.ActiveModelSHA256
	expMSHA := cfg.Detection.ActiveModelManifestSHA256
	visSt, visOk := s.queryVisionStatus(cfg)
	if s.isClosed() {
		return true, st.LateSuccessCaught
	}
	if !visOk || visSt == nil {
		// 串行 IPC 在慢速试跑期间可能阻塞 STATUS 超时：视作瞬态不可达，持续留守对账
		return false, st.LateSuccessCaught
	}
	visInProg, _ := strictBoolField(visSt, "switch_in_progress")
	visLastOp, _ := strictStringField(visSt, "last_switch_op_id")
	visLastOutcome, _ := strictStringField(visSt, "last_switch_outcome")
	visInstID, _ := strictStringField(visSt, "vision_instance_id")

	if !visionMatchesExpected(visSt, expID, expSHA, expMSHA) {
		gotID, _ := strictStringField(visSt, "active_model_id")
		gotSHA, _ := strictStringField(visSt, "active_model_sha256")
		gotMSHA, _ := strictStringField(visSt, "active_model_manifest_sha256")
		if st.TargetModelID != "" && gotID == st.TargetModelID &&
			(st.TargetSHA256 == "" || strings.EqualFold(gotSHA, st.TargetSHA256)) &&
			(st.TargetManifestSHA == "" || gotMSHA == "" || strings.EqualFold(gotMSHA, st.TargetManifestSHA)) {
			st.LateSuccessCaught = true
		}
		rbOp := s.newSwitchOpID()
		rtOK, rbErr := s.rollbackVisionToExpected(expID, expSHA, expMSHA, rbOp)
		if rtOK {
			st.Status = "reconciled_rolled_back"
			st.RuntimeRollbackOK = true
			st.ReconcilerActive = false
			st.ReconcilePhase = "resolved"
			st.StartupProbeOnly = false
			st.LastError = ""
			s.setModelSwitchState(st)
			s.clearPendingSwitchLocked()
			s.logBuf.Add("warn", "models", fmt.Sprintf("后台对账发现视觉端运行态漂移 (op=%s, late=%v)，已强制补偿回退至已确认版本 %q", st.OpID, st.LateSuccessCaught, expID))
			return true, st.LateSuccessCaught
		}
		st.Status = "unconfirmed_reconciling"
		st.RuntimeRollbackOK = false
		st.ReconcilerActive = true
		st.StartupProbeOnly = false
		st.LastError = rbErr
		s.setModelSwitchState(st)
		s.persistPendingSwitchLocked(st)
		return false, st.LateSuccessCaught
	}
	// H02: 仅针对无历史待处理记录且本次启动复查尚未向视觉端下发任何切换命令的场景：
	// 若同一视觉实例复查时已自然准确加载完整已确认版本 A 且当前未在切换中，直接收敛回 idle（避免等待从未发出的本地 opID）。
	if st.StartupProbeOnly && !visInProg && visLastOutcome != "running" {
		st.Status = "idle"
		st.RuntimeRollbackOK = true
		st.ReconcilerActive = false
		st.ReconcilePhase = "resolved"
		st.StartupProbeOnly = false
		st.LastError = ""
		s.setModelSwitchState(st)
		s.clearPendingSwitchLocked()
		s.logBuf.Add("info", "models", fmt.Sprintf("启动复查确认视觉端已自然加载已确认版本 %q，结束核对", expID))
		return true, st.LateSuccessCaught
	}
	// 终态证据 1：视觉进程已重启（vision_instance_id 变化）且新进程未在切换中并已处于已确认版本 A
	if st.InitialVisionInstanceID != "" && visInstID != "" && visInstID != st.InitialVisionInstanceID && !visInProg {
		st.Status = "reconciled_rolled_back"
		st.RuntimeRollbackOK = true
		st.ReconcilerActive = false
		st.ReconcilePhase = "resolved"
		st.LastError = ""
		s.setModelSwitchState(st)
		s.clearPendingSwitchLocked()
		s.logBuf.Add("info", "models", fmt.Sprintf("后台对账检测到视觉实例已重启 (%s -> %s) 且已对齐已确认版本 %q，对账收敛", st.InitialVisionInstanceID, visInstID, expID))
		return true, st.LateSuccessCaught
	}
	// 终态证据 2：同实例明确回报该笔 opID 已退出且非 succeeded/running，同时运行态与已确认版本一致
	if !visInProg && st.OpID != "" && visLastOp == st.OpID &&
		visLastOutcome != "running" && visLastOutcome != "succeeded" {
		st.Status = "reconciled_rolled_back"
		st.RuntimeRollbackOK = true
		st.ReconcilerActive = false
		st.ReconcilePhase = "resolved"
		st.LastError = ""
		s.setModelSwitchState(st)
		s.clearPendingSwitchLocked()
		return true, st.LateSuccessCaught
	}
	return false, st.LateSuccessCaught
}

// startSwitchReconciler 两阶段持久对账器（G03）：
// 阶段 1 高频轮询（fast）；超时后切入阶段 2 低频持久轮询（low_freq），永不放弃直至取得真实终态证据、被新 op 取代或服务关闭！
func (s *Server) startSwitchReconciler(opID string) {
	stopCh := s.ensureStopCh()
	fastPoll := 50 * time.Millisecond
	if s.reconcilePollMs > 0 {
		fastPoll = time.Duration(s.reconcilePollMs) * time.Millisecond
	}
	slowPoll := 1000 * time.Millisecond
	if s.reconcileSlowMs > 0 {
		slowPoll = time.Duration(s.reconcileSlowMs) * time.Millisecond
	}
	fastWindow := 15 * s.modelSwitchTimeout()
	if fastWindow < 3*time.Second {
		fastWindow = 3 * time.Second
	}
	if fastWindow > 45*time.Second {
		fastWindow = 45 * time.Second
	}
	started := time.Now()
	inSlowPhase := false
	ticker := time.NewTicker(fastPoll)
	defer ticker.Stop()

	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
		}
		if !inSlowPhase && time.Since(started) >= fastWindow {
			inSlowPhase = true
			ticker.Reset(slowPoll)
			s.switchMu.Lock()
			cur := s.getModelSwitchState()
			if cur.OpID == opID && (cur.Status == "unconfirmed_reconciling" || cur.Status == "drift_detected") {
				cur.ReconcilePhase = "low_freq"
				cur.ReconcilerActive = true
				s.setModelSwitchState(cur)
				s.persistPendingSwitchLocked(cur)
			}
			s.switchMu.Unlock()
		}
		s.switchMu.Lock()
		cur := s.getModelSwitchState()
		if cur.OpID != opID || (cur.Status != "unconfirmed_reconciling" && cur.Status != "drift_detected") {
			s.switchMu.Unlock()
			return
		}
		done, _ := s.reconcileModelRuntimeLocked()
		s.switchMu.Unlock()
		if done {
			return
		}
	}
}

// reconcileActiveModelOnStartup 启动时校验旧版配置迁移、崩溃中断修复与重启后未决切换持续对账（F05/G03）：
// 1. 旧配置只有 active_model_id、缺摘要与 confirmed_manifest 时，先核验磁盘清单与权重，再原子固定至 revisions/<msha> + config.json。
// 2. 若上次同 ID 切换在写 confirmed_manifest.json / manifest.json 之后、更新 config.json 之前崩溃，依据 config.json 里的最后完整提交版本从不可变 revisions/<msha> 恢复。
// 3. 若重启前存在未决模型切换记录 pending_model_switch.json 或视觉端运行态与 config.json 漂移，立即对账并在未收敛时启动持久后台对账器。
func (s *Server) reconcileActiveModelOnStartup() error {
	s.switchMu.Lock()
	defer s.switchMu.Unlock()
	cfg := s.cfgStore.Get()
	id := strings.TrimSpace(cfg.Detection.ActiveModelID)
	var diskErr error
	if id != "" {
		sha := strings.ToLower(strings.TrimSpace(cfg.Detection.ActiveModelSHA256))
		msha := strings.ToLower(strings.TrimSpace(cfg.Detection.ActiveModelManifestSHA256))
		if sha == "" || msha == "" {
			_, gotSHA, gotMSHA, err := s.modelStore.MigrateLegacyActiveModel(id)
			if err != nil {
				s.logBuf.Add("warn", "models", fmt.Sprintf("旧版生效模型 %s 迁移核验未通过（保持原配置等待人工确认）: %v", id, err))
				diskErr = err
			} else if sha != "" && !strings.EqualFold(sha, gotSHA) {
				err := fmt.Errorf("旧版配置摘要 (%s) 与磁盘清单权重摘要 (%s) 不一致，拒绝自动迁移", sha, gotSHA)
				s.logBuf.Add("warn", "models", err.Error())
				diskErr = err
			} else {
				if _, err := s.cfgStore.UpdateActiveModel(id, gotSHA, gotMSHA); err != nil {
					s.logBuf.Add("error", "models", fmt.Sprintf("持久化迁移后的模型版本摘要失败: %v", err))
					diskErr = err
				} else {
					s.logBuf.Add("info", "models", fmt.Sprintf("已验证并固定旧版生效模型 %s (sha=%s, manifest=%s)", id, gotSHA[:12], gotMSHA[:12]))
				}
			}
		} else {
			cm, _, err := s.modelStore.VerifyConfirmedRevision(id, sha, msha)
			if err != nil {
				s.logBuf.Add("warn", "models", fmt.Sprintf("启动核对已确认模型 %s 版本失败: %v", id, err))
				diskErr = err
			} else if curConf, _, cerr := s.modelStore.VerifyConfirmedActive(id); cerr != nil || curConf.ManifestSHA256 != cm.ManifestSHA256 {
				if rerr := s.modelStore.CommitConfirmedManifest(cm); rerr != nil {
					s.logBuf.Add("error", "models", fmt.Sprintf("修复中断提交的 confirmed_manifest.json 失败: %v", rerr))
					diskErr = rerr
				} else {
					s.logBuf.Add("warn", "models", fmt.Sprintf("检测到上次模型 %s 提交中断，已按 config.json 最后完整提交恢复版本 %s", id, msha[:12]))
				}
			}
		}
	}

	// G03: 恢复重启前遗留的未决模型切换对账记录，或检测重启瞬间视觉运行态漂移
	latestCfg := s.cfgStore.Get()
	if pending, ok := s.loadPendingSwitch(); ok {
		if pending.OpID == "" {
			pending.OpID = s.newSwitchOpID()
		}
		pending.ExpectedModelID = latestCfg.Detection.ActiveModelID
		pending.ExpectedSHA256 = latestCfg.Detection.ActiveModelSHA256
		pending.ExpectedManifest = latestCfg.Detection.ActiveModelManifestSHA256
		pending.ReconcilerActive = true
		pending.ReconcilePhase = "fast"
		s.setModelSwitchState(pending)
		if done, _ := s.reconcileModelRuntimeLocked(); !done {
			s.persistPendingSwitchLocked(s.getModelSwitchState())
			go s.startSwitchReconciler(pending.OpID)
		}
	} else if visSt, visOk := s.queryVisionStatus(latestCfg); visOk && visSt != nil {
		visRunning, hasRunning := strictBoolField(visSt, "running")
		_, hasLoaded := strictBoolField(visSt, "model_loaded")
		if hasRunning && visRunning && hasLoaded &&
			!visionMatchesExpected(visSt, latestCfg.Detection.ActiveModelID, latestCfg.Detection.ActiveModelSHA256, latestCfg.Detection.ActiveModelManifestSHA256) {
			opID := s.newSwitchOpID()
			gotInst, _ := strictStringField(visSt, "vision_instance_id")
			gotID, _ := strictStringField(visSt, "active_model_id")
			gotSHA, _ := strictStringField(visSt, "active_model_sha256")
			gotMSHA, _ := strictStringField(visSt, "active_model_manifest_sha256")
			st := ModelSwitchState{
				Status:                  "unconfirmed_reconciling",
				OpID:                    opID,
				TargetModelID:           gotID,
				TargetSHA256:            gotSHA,
				TargetManifestSHA:       gotMSHA,
				ExpectedModelID:         latestCfg.Detection.ActiveModelID,
				ExpectedSHA256:          latestCfg.Detection.ActiveModelSHA256,
				ExpectedManifest:        latestCfg.Detection.ActiveModelManifestSHA256,
				InitialVisionInstanceID: gotInst,
				RuntimeRollbackOK:       false,
				ReconcilerActive:        true,
				ReconcilePhase:          "fast",
				StartupProbeOnly:        true,
				LastError:               "重启后检测到视觉运行态与 config.json 已确认版本不一致，正在自动补偿回退",
			}
			s.setModelSwitchState(st)
			if done, _ := s.reconcileModelRuntimeLocked(); !done {
				s.persistPendingSwitchLocked(s.getModelSwitchState())
				go s.startSwitchReconciler(opID)
			}
		}
	}
	return diskErr
}

func (s *Server) applyEthernet(n config.NetworkConfig, target network.WiredTarget) (network.WiredTarget, error) {
	if s.applyEthFn != nil {
		return target, s.applyEthFn(n)
	}
	if target.Interface != "" {
		n.Interface = target.Interface
	}
	result, err := s.wifiMgr.ApplyEthernet(
		n.Interface,
		n.Mode,
		n.StaticIP,
		n.NetmaskPrefix,
		n.Gateway,
		n.DNS,
		n.Hostname,
		target.UUID,
	)
	if err != nil {
		return target, err
	}
	iface, _ := result["eth_iface"].(string)
	uuid, _ := result["connection"].(string)
	return network.WiredTarget{Interface: iface, UUID: uuid}, nil
}

func (s *Server) runNetworkRollbackTx(txID string) {
	s.netMu.Lock()
	defer s.netMu.Unlock()
	if !s.netGuard.IsLatestExpiredTx(txID) {
		return
	}
	prev, rerr := s.cfgStore.RollbackNetworkOnly()
	if rerr != nil {
		s.netGuard.RecordRollbackResultForTx(txID, false, false, "回滚配置文件失败: "+rerr.Error())
		s.logBuf.Add("error", "network", fmt.Sprintf("网络超时自动回滚配置文件失败 (tx=%s): %v", txID, rerr))
		return
	}
	if _, nicErr := s.applyEthernet(prev.Network, s.rollbackTarget); nicErr != nil {
		s.netGuard.RecordRollbackResultForTx(txID, true, false, "配置文件已回滚，但下发网卡恢复失败: "+nicErr.Error())
		s.logBuf.Add("error", "network", fmt.Sprintf("网络超时自动回滚 (tx=%s)：配置已恢复，但下发网卡失败: %v", txID, nicErr))
		return
	}
	s.netGuard.RecordRollbackResultForTx(txID, true, true, "")
	s.logBuf.Add("warn", "network", fmt.Sprintf("网络变更 (tx=%s) 超时未确认，已回滚网络配置与有线网卡至已确认基线（保留其他非网络参数）", txID))
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func extractToken(r *http.Request) string {
	hdr := r.Header.Get("Authorization")
	if strings.HasPrefix(hdr, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	}
	if c, err := r.Cookie("aiyolo_session"); err == nil {
		return c.Value
	}
	return ""
}

func (s *Server) requireAuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(extractToken(r), "mtagent_") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Agent 令牌只适用于专用接口"})
			return
		}
		needAuth := s.requireAuth
		if !needAuth && s.protectWrites && r.Method != http.MethodGet && r.Method != http.MethodHead {
			needAuth = true
		}
		if !needAuth {
			next(w, r)
			return
		}
		if !s.authMgr.IsInitialized() {
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"error":   "admin_setup_required",
				"message": "管理修改操作受保护，请先初始化管理员密码并登录",
			})
			return
		}
		if !s.authMgr.ValidateToken(extractToken(r)) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"error":   "unauthorized",
				"message": "此管理操作需要管理员登录认证",
			})
			return
		}
		next(w, r)
	}
}

func (s *Server) notifyHotReload(modelID string) {
	go func() {
		if modelID != "" {
			_ = ipc.SendCommand(s.visionSock, "SWITCH_MODEL "+modelID, 400*time.Millisecond)
		} else {
			_ = ipc.SendCommand(s.visionSock, "RELOAD_CONFIG", 400*time.Millisecond)
		}
		_ = ipc.SendCommand(s.mtkmboxSock, "RELOAD_CONFIG", 400*time.Millisecond)
	}()
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":    s.authMgr.IsInitialized(),
		"physical_setup": s.physicalSetup,
		"auth_required":  s.requireAuth,
		"protect_writes": s.protectWrites,
		"authenticated":  s.authMgr.ValidateToken(extractToken(r)),
	})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Ticket   string `json:"ticket"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if s.physicalSetup {
		if s.authMgr.IsInitialized() || len(body.Password) < 8 || !s.pair.claim(body.Ticket, time.Now()) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "请从首次配对页面重新开始"})
			return
		}
		defer s.pair.release()
		if !s.waitForGesture(r.Context()) {
			writeJSON(w, http.StatusRequestTimeout, map[string]string{"error": "未收到实体按键确认，请松开鼠标后重试"})
			return
		}
	}
	if err := s.authMgr.SetupPassword(body.Password); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.logBuf.Add("info", "auth", "管理员密码已初始化")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	tok, err := s.authMgr.Login(body.Password)
	if err != nil {
		s.logBuf.Add("warn", "auth", "管理员登录失败")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid password"})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "aiyolo_session",
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]string{"token": tok})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := s.authMgr.ChangePassword(body.OldPassword, body.NewPassword); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "aiyolo_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	s.logBuf.Add("info", "auth", "管理员密码已更新，全部旧会话已失效")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.authMgr.RevokeToken(extractToken(r))
	http.SetCookie(w, &http.Cookie{Name: "aiyolo_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func unavailableLoopout(enabled bool, state, reason string) map[string]any {
	if !enabled {
		state, reason = "off", ""
	}
	return map[string]any{
		"enabled": enabled, "supported": false, "state": state, "last_error": reason,
		"connector": "", "mode": "", "path": "", "fps": 0, "displayed_frames": 0, "dropped_frames": 0,
	}
}

func (s *Server) queryVisionStatus(cfg config.Config) (map[string]any, bool) {
	if live, err := ipc.QueryJSON(s.visionSock, "STATUS", 350*time.Millisecond); err == nil && live != nil {
		if _, ok := live["hdmi_loopout"].(map[string]any); !ok {
			live["hdmi_loopout"] = unavailableLoopout(bool(cfg.Vision.HDMILoopout), "unsupported", "当前视觉服务未提供 HDMI 环出状态")
		}
		return live, true
	}
	return map[string]any{
		"running":                      false,
		"vision_instance_id":           "",
		"hdmi_loopout":                 unavailableLoopout(bool(cfg.Vision.HDMILoopout), "error", "尚未连接 aiyolo-vision"),
		"signal_locked":                false,
		"detection_enabled":            cfg.Detection.Enabled,
		"signal_generation":            0,
		"input_timing":                 "未连接 aiyolo-vision",
		"pixel_format":                 "未探测",
		"capture_fps":                  0.0,
		"infer_fps":                    0.0,
		"preview_fps":                  0.0,
		"driver_dropped_frames":        0,
		"infer_skipped_frames":         0,
		"preview_dropped_frames":       0,
		"preprocess_path":              "unverified",
		"inference_mode":               cfg.Vision.InferenceMode,
		"worker_threads":               cfg.Vision.WorkerThreads,
		"npu_core_mask":                cfg.Vision.NpuCoreMask,
		"out_of_order_policy":          cfg.Vision.OutOfOrderPolicy,
		"active_model_id":              cfg.Detection.ActiveModelID,
		"active_model_sha256":          cfg.Detection.ActiveModelSHA256,
		"active_model_manifest_sha256": cfg.Detection.ActiveModelManifestSHA256,
		"model_loaded":                 false,
		"last_error":                   "尚未连接 aiyolo-vision Unix Socket",
	}, false
}

func (s *Server) queryMtkmboxStatus(cfg config.Config) (map[string]any, bool) {
	if live, err := ipc.QueryJSON(s.mtkmboxSock, "STATUS", 350*time.Millisecond); err == nil && live != nil {
		return live, true
	}
	return map[string]any{
		"running":           false,
		"connected":         false,
		"port_path":         cfg.Mtkmbox.PortPath,
		"baud_rate":         cfg.Mtkmbox.BaudRate,
		"protocol":          cfg.Mtkmbox.Protocol,
		"detected_protocol": "待连接 CH343 串口",
		"buttons": map[string]bool{
			"left": false, "right": false, "middle": false, "side1": false, "side2": false,
		},
		"last_trigger": "无",
		"last_error":   "尚未连接 aiyolo-mtkmbox 独立串口监听服务",
	}, false
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	cfg := s.cfgStore.Get()
	visSt, visOk := s.queryVisionStatus(cfg)
	mtkSt, mtkOk := s.queryMtkmboxStatus(cfg)
	dataSource := "control_api_no_ipc_attached"
	if visOk || mtkOk {
		dataSource = "board_ipc_live"
	}
	mjpegReason := ""
	if !visOk {
		mjpegReason = "aiyolo-vision 服务离线，暂不可获取 HDMI 实时预览帧"
	} else if !cfg.Preview.Enabled {
		mjpegReason = "局域网预览已在配置中关闭"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data_source":    dataSource,
		"simulated":      false,
		"uptime_sec":     int(time.Since(s.startTime).Seconds()),
		"config_version": cfg.ConfigVersion,
		"network_guard":  s.netGuard.Status(),
		"model_switch":   s.getModelSwitchState(),
		"capabilities": map[string]any{
			"mjpeg_preview":               visOk && cfg.Preview.Enabled,
			"mjpeg_preview_reason":        mjpegReason,
			"static_test_image_inference": false,
			"static_test_image_reason":    "板端尚未接入单张静态图离线 RKNN 推理通道（当前接口仅核对图片尺寸、色序与模型元数据）",
			"debug_capture":               false,
			"debug_capture_reason":        "板端实时双图诊断抓拍通道尚未接入，仅支持查看和下载已落盘的历史诊断包",
		},
		"vision":  visSt,
		"mtkmbox": mtkSt,
		"mouse_bridge": map[string]any{
			"running":       false,
			"mode":          "deprecated_by_mtkmbox",
			"device_label":  "已切换为外接 mtkmbox（CH343 串口）",
			"compat_status": "不再需要（外部盒子透传）",
			"udc_state":     "已停用",
			"last_error":    "",
		},
		"resources": sysinfo.Sample(),
	})
}

func (s *Server) handleDetectionsLatest(w http.ResponseWriter, _ *http.Request) {
	frame, err := ipc.QueryJSON(s.visionSock, "LATEST_FRAME", 350*time.Millisecond)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"frame_id":              0,
			"signal_generation":     0,
			"monotonic_ts_ns":       0,
			"simulated":             false,
			"vision_instance_id":    "",
			"source_width":          0,
			"source_height":         0,
			"model_id":              "",
			"model_sha256":          "",
			"model_manifest_sha256": "",
			"preprocess_path":       "unverified",
			"roi_px":                map[string]int{"x": 0, "y": 0, "width": 0, "height": 0},
			"letterbox":             map[string]any{"input_width": 0, "input_height": 0, "scale": 0.0, "pad_x": 0, "pad_y": 0},
			"boxes":                 []any{},
			"timings_ms":            map[string]float64{"capture_wait_ms": 0, "queue_wait_ms": 0, "preprocess_ms": 0, "infer_ms": 0, "postprocess_ms": 0, "board_total_ms": 0},
		})
		return
	}
	writeJSON(w, http.StatusOK, frame)
}

func (s *Server) handleDetectionsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			frame, err := ipc.QueryJSON(s.visionSock, "LATEST_FRAME", 250*time.Millisecond)
			if err != nil {
				continue
			}
			raw, err := json.Marshal(frame)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func jsonFloat(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return 0
	}
}

func jsonInt(m map[string]any, key string) int {
	return int(jsonFloat(m, key))
}

func strictInt64Field(m map[string]any, key string) (int64, bool) {
	if m == nil {
		return 0, false
	}
	raw, exists := m[key]
	if !exists || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, false
		}
		return int64(v), true
	case int:
		return int64(v), true
	case int64:
		return v, true
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

func strictIntField(m map[string]any, key string) (int, bool) {
	n, ok := strictInt64Field(m, key)
	if !ok {
		return 0, false
	}
	return int(n), true
}

func validEdidByteLen(n int) bool {
	return n >= 128 && n <= 512 && n%128 == 0
}

// A remembered four-block readback is not proof that the current receiver
// still has that capacity. Match the node that supplied the live proof.
func edidFitsCurrentDriver(status map[string]any, node string, size int) bool {
	if !validEdidByteLen(size) {
		return false
	}
	current, _ := status["hdmirx_node"].(string)
	if current != "" && node != "" && current != node {
		return false
	}
	if size <= 256 {
		return true
	}
	blocks, ok := strictIntField(status, "max_driver_blocks")
	reported, _ := status["driver_capacity_reported"].(bool)
	return reported && ok && blocks == 4 && current != "" && node == current
}

func drawRectOutline(img *image.RGBA, x1, y1, x2, y2, thickness int, c color.RGBA, dashed bool) {
	b := img.Bounds()
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	if x1 < b.Min.X {
		x1 = b.Min.X
	}
	if y1 < b.Min.Y {
		y1 = b.Min.Y
	}
	if x2 >= b.Max.X {
		x2 = b.Max.X - 1
	}
	if y2 >= b.Max.Y {
		y2 = b.Max.Y - 1
	}
	if x2 <= x1 || y2 <= y1 {
		return
	}
	if thickness < 1 {
		thickness = 1
	}
	for t := 0; t < thickness; t++ {
		for x := x1; x <= x2; x++ {
			if dashed && ((x/6)%2 == 1) {
				continue
			}
			if y1+t < b.Max.Y {
				img.SetRGBA(x, y1+t, c)
			}
			if y2-t >= b.Min.Y {
				img.SetRGBA(x, y2-t, c)
			}
		}
		for y := y1; y <= y2; y++ {
			if dashed && ((y/6)%2 == 1) {
				continue
			}
			if x1+t < b.Max.X {
				img.SetRGBA(x1+t, y, c)
			}
			if x2-t >= b.Min.X {
				img.SetRGBA(x2-t, y, c)
			}
		}
	}
}

func encodeNoSignalJpeg(width, height, quality int) ([]byte, error) {
	if width < 320 || width > 1920 {
		width = 640
	}
	if height < 180 || height > 1080 {
		height = 360
	}
	if quality < 30 || quality > 95 {
		quality = 75
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{13, 18, 28, 255}}, image.Point{}, draw.Src)
	// 绘制简洁暗色网格与中心“无信号”十字标识，断线后立刻清空旧画面（R03）
	gridCol := color.RGBA{28, 38, 56, 255}
	for x := 0; x < width; x += 40 {
		for y := 0; y < height; y++ {
			img.SetRGBA(x, y, gridCol)
		}
	}
	for y := 0; y < height; y += 40 {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, gridCol)
		}
	}
	cx, cy := width/2, height/2
	drawRectOutline(img, cx-90, cy-45, cx+90, cy+45, 2, color.RGBA{245, 158, 11, 255}, false)
	for d := -24; d <= 24; d++ {
		if cx+d >= 0 && cx+d < width && cy+d >= 0 && cy+d < height {
			img.SetRGBA(cx+d, cy+d, color.RGBA{239, 68, 68, 255})
		}
		if cx+d >= 0 && cx+d < width && cy-d >= 0 && cy-d < height {
			img.SetRGBA(cx+d, cy-d, color.RGBA{239, 68, 68, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// encodeBoundPreviewJpeg 将 aiyolo-vision 绑定好的同帧像素、ROI 与检出框编码为实时 JPEG（R03）。
func encodeBoundPreviewJpeg(snap map[string]any, fallbackW, fallbackH, quality int) ([]byte, error) {
	if quality < 30 || quality > 95 {
		quality = 75
	}
	locked, _ := snap["locked"].(bool)
	hasFrame, _ := snap["has_frame"].(bool)
	if !locked || !hasFrame {
		return encodeNoSignalJpeg(fallbackW, fallbackH, quality)
	}
	w := jsonInt(snap, "width")
	h := jsonInt(snap, "height")
	b64, _ := snap["rgb24_b64"].(string)
	if w <= 0 || h <= 0 || b64 == "" {
		return encodeNoSignalJpeg(fallbackW, fallbackH, quality)
	}
	rgb, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(rgb) < w*h*3 {
		return encodeNoSignalJpeg(fallbackW, fallbackH, quality)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, p := 0, 0; i < w*h; i, p = i+1, p+3 {
		dst := i * 4
		img.Pix[dst] = rgb[p]
		img.Pix[dst+1] = rgb[p+1]
		img.Pix[dst+2] = rgb[p+2]
		img.Pix[dst+3] = 255
	}

	srcW := jsonFloat(snap, "source_width")
	srcH := jsonFloat(snap, "source_height")
	if srcW <= 0 {
		srcW = float64(w)
	}
	if srcH <= 0 {
		srcH = float64(h)
	}
	previewCropped, _ := snap["preview_cropped"].(bool)
	originX := 0.0
	originY := 0.0
	viewW := srcW
	viewH := srcH
	if roi, ok := snap["roi_px"].(map[string]any); ok {
		roiW := jsonFloat(roi, "width")
		roiH := jsonFloat(roi, "height")
		if previewCropped && roiW > 0 && roiH > 0 {
			originX = jsonFloat(roi, "x")
			originY = jsonFloat(roi, "y")
			viewW = roiW
			viewH = roiH
			drawRectOutline(img, 0, 0, w-1, h-1, 2, color.RGBA{34, 211, 238, 255}, false)
		} else if roiW > 0 && roiH > 0 {
			sxFull := float64(w) / srcW
			syFull := float64(h) / srcH
			rx := int(jsonFloat(roi, "x") * sxFull)
			ry := int(jsonFloat(roi, "y") * syFull)
			rw := int(roiW * sxFull)
			rh := int(roiH * syFull)
			drawRectOutline(img, rx, ry, rx+rw, ry+rh, 2, color.RGBA{34, 211, 238, 255}, false)
		}
	}
	sx := float64(w) / viewW
	sy := float64(h) / viewH

	if boxes, ok := snap["boxes"].([]any); ok {
		for _, item := range boxes {
			bm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			x1 := int((jsonFloat(bm, "x1") - originX) * sx)
			y1 := int((jsonFloat(bm, "y1") - originY) * sy)
			x2 := int((jsonFloat(bm, "x2") - originX) * sx)
			y2 := int((jsonFloat(bm, "y2") - originY) * sy)
			isLocked, _ := bm["is_locked_target"].(bool)
			isPred, _ := bm["is_predicted"].(bool)
			col := color.RGBA{34, 197, 94, 255}
			thick := 2
			if isLocked {
				col = color.RGBA{249, 115, 22, 255}
				thick = 3
			} else if isPred {
				col = color.RGBA{234, 179, 8, 255}
			}
			drawRectOutline(img, x1, y1, x2, y2, thick, col, isPred)
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) handlePreviewMjpeg(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgStore.Get()
	if !cfg.Preview.Enabled {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "局域网预览已在配置中关闭（preview.enabled=false）",
		})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}

	maxFPS := cfg.Preview.MaxFPS
	if maxFPS < 1 {
		maxFPS = 1
	}
	if maxFPS > 120 {
		maxFPS = 120
	}
	quality := cfg.Preview.JpegQuality
	if quality < 30 || quality > 95 {
		quality = 75
	}

	// 优先走 C++ libturbojpeg 零软编快路径（PREVIEW_JPEG），显著降低 CPU 与 IPC 负载；若对端不支持则回退 PREVIEW_SNAPSHOT
	useTurboJpeg := true
	var lastFrameID uint64
	queryFrame := func() (jpg []byte, unchanged bool, disabled bool, err error) {
		if useTurboJpeg {
			cmd := fmt.Sprintf("PREVIEW_JPEG %d %d", quality, lastFrameID)
			resp, qerr := ipc.QueryJSON(s.visionSock, cmd, 500*time.Millisecond)
			if qerr != nil {
				return nil, false, false, qerr
			}
			if dis, _ := resp["preview_disabled"].(bool); dis {
				return nil, false, true, nil
			}
			if unsup, _ := resp["unsupported"].(bool); unsup || resp["error"] != nil {
				useTurboJpeg = false
			} else {
				if unch, _ := resp["unchanged"].(bool); unch {
					return nil, true, false, nil
				}
				if fid, ok := resp["frame_id"].(float64); ok && fid > 0 {
					lastFrameID = uint64(fid)
				}
				if has, _ := resp["has_frame"].(bool); has {
					if b64, _ := resp["jpeg_b64"].(string); b64 != "" {
						raw, derr := base64.StdEncoding.DecodeString(b64)
						if derr == nil && len(raw) > 2 {
							return raw, false, false, nil
						}
					}
				}
				j, eerr := encodeNoSignalJpeg(cfg.Preview.Width, cfg.Preview.Height, quality)
				return j, false, false, eerr
			}
		}
		snap, qerr := ipc.QueryJSON(s.visionSock, "PREVIEW_SNAPSHOT", 600*time.Millisecond)
		if qerr != nil {
			return nil, false, false, qerr
		}
		if dis, _ := snap["preview_disabled"].(bool); dis {
			return nil, false, true, nil
		}
		j, eerr := encodeBoundPreviewJpeg(snap, cfg.Preview.Width, cfg.Preview.Height, quality)
		return j, false, false, eerr
	}

	firstJpg, _, firstDisabled, err := queryFrame()
	if firstDisabled {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "局域网预览已在配置中关闭（preview.enabled=false）",
		})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "aiyolo-vision 离线或尚未就绪，暂无法输出实时 MJPEG 流: " + err.Error(),
		})
		return
	}

	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=aiyoloframe")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusOK)

	writePart := func(jpg []byte) bool {
		if _, err := fmt.Fprintf(w, "--aiyoloframe\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(jpg)); err != nil {
			return false
		}
		if _, err := w.Write(jpg); err != nil {
			return false
		}
		if _, err := w.Write([]byte("\r\n")); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if len(firstJpg) > 0 {
		if !writePart(firstJpg) {
			return
		}
	}

	interval := time.Second / time.Duration(maxFPS)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			curCfg := s.cfgStore.Get()
			if !curCfg.Preview.Enabled {
				return
			}
			jpg, unchanged, disabled, qerr := queryFrame()
			if disabled {
				return
			}
			if unchanged {
				continue
			}
			if qerr != nil {
				jpg, qerr = encodeNoSignalJpeg(curCfg.Preview.Width, curCfg.Preview.Height, quality)
				if qerr != nil {
					continue
				}
			}
			if len(jpg) == 0 {
				continue
			}
			if !writePart(jpg) {
				return
			}
		}
	}
}

func (s *Server) handleServiceControl(unit string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var body struct {
			Action string `json:"action"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		act := strings.ToLower(strings.TrimSpace(body.Action))
		if act != "start" && act != "stop" && act != "restart" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "action must be start/stop/restart"})
			return
		}
		cmd := exec.Command("systemctl", act, unit)
		if out, err := cmd.CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			s.logBuf.Add("warn", "service", fmt.Sprintf("systemctl %s %s 失败: %s", act, unit, msg))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": msg})
			return
		}
		running := act != "stop"
		s.logBuf.Add("info", "service", fmt.Sprintf("已执行 %s %s", act, unit))
		key := "vision_running"
		if unit == "aiyolo-mtkmbox" {
			key = "mtkmbox_running"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, key: running})
	}
}

func (s *Server) handleTrackerLock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		TrackID int64 `json:"track_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	resp, err := ipc.QueryJSON(s.visionSock, fmt.Sprintf("LOCK_TRACK %d", body.TrackID), 400*time.Millisecond)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "尚未连接 aiyolo-vision IPC: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// Read one exact key and one boolean. Struct decoding also accepts duplicate
// and case-insensitive keys, which are ambiguous for a hardware switch.
func readLoopoutSwitch(r io.Reader) (bool, bool) {
	d := json.NewDecoder(r)
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return false, false
	}
	if key, err := d.Token(); err != nil || key != "enabled" {
		return false, false
	}
	value, err := d.Token()
	enabled, ok := value.(bool)
	if err != nil || !ok {
		return false, false
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return false, false
	}
	_, err = d.Token()
	return enabled, err == io.EOF
}

func (s *Server) handleHDMILoopout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	enabled, ok := readLoopoutSwitch(http.MaxBytesReader(w, r.Body, 1024))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体只能包含布尔字段 enabled"})
		return
	}
	saved, err := s.cfgStore.UpdateHDMILoopout(enabled)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.logBuf.Add("info", "config", fmt.Sprintf("HDMI 环出已保存至版本 v%d，enabled=%t", saved.ConfigVersion, enabled))
	go func() {
		_ = ipc.SendCommand(s.visionSock, "RELOAD_HDMI_LOOPOUT", 400*time.Millisecond)
	}()
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.cfgStore.Get())
	case http.MethodPut:
		var raw json.RawMessage
		var next config.Config
		// The typed config defaults missing values to false. Track presence
		// separately to distinguish legacy imports from stale explicit writes.
		var fields struct {
			Vision struct {
				HDMILoopout *bool `json:"hdmi_loopout"`
			} `json:"vision"`
		}
		if json.NewDecoder(r.Body).Decode(&raw) != nil || json.Unmarshal(raw, &next) != nil || json.Unmarshal(raw, &fields) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		cur := s.cfgStore.Get()
		// R05/E03/T07: 普通配置保存与导入共用字段保护（禁止修改生效模型 ID/摘要，禁止关闭首次真实显示器 EDID 强约束）
		if code, perr := config.CheckProtectedFields(cur, next); perr != nil {
			writeJSON(w, code, map[string]string{"error": perr.Error()})
			return
		}
		// Serialize hardware binding changes and rule commits in the same lock order.
		if s.auto != nil {
			s.auto.mu.Lock()
			defer s.auto.mu.Unlock()
			if err := checkBindings(s.auto.rules, next.Mtkmbox); err != nil {
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
				return
			}
		}
		saved, err := s.cfgStore.UpdateFromClient(next, fields.Vision.HDMILoopout != nil)
		if errors.Is(err, config.ErrStaleLoopout) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.logBuf.SetLevel(saved.System.LogLevel)
		s.logBuf.Add("info", "config", fmt.Sprintf("配置已原子保存至版本 v%d", saved.ConfigVersion))
		s.notifyHotReload("")
		writeJSON(w, http.StatusOK, saved)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleConfigRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var check func(config.Config) error
	if s.auto != nil {
		s.auto.mu.Lock()
		defer s.auto.mu.Unlock()
		check = func(prev config.Config) error { return checkBindings(s.auto.rules, prev.Mtkmbox) }
	}
	prev, err := s.cfgStore.RollbackChecked(check)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.logBuf.SetLevel(prev.System.LogLevel)
	s.logBuf.Add("info", "config", fmt.Sprintf("已回滚配置至上一备份并生成 v%d", prev.ConfigVersion))
	s.notifyHotReload("")
	writeJSON(w, http.StatusOK, prev)
}

type modelListEntry struct {
	models.Manifest
	IsActiveVersion bool `json:"is_active_version"`
}

func (s *Server) handleModels(w http.ResponseWriter, _ *http.Request) {
	cfg := s.cfgStore.Get()
	activeID := cfg.Detection.ActiveModelID
	activeSHA := strings.ToLower(strings.TrimSpace(cfg.Detection.ActiveModelSHA256))
	activeMSHA := strings.ToLower(strings.TrimSpace(cfg.Detection.ActiveModelManifestSHA256))
	var activeModelPtr *models.Manifest
	if cm, ok := s.resolveConfirmedActiveManifest(cfg); ok {
		cmCopy := cm
		activeModelPtr = &cmCopy
		if activeSHA == "" {
			activeSHA = strings.ToLower(cmCopy.SHA256)
		}
		if activeMSHA == "" {
			activeMSHA = strings.ToLower(cmCopy.ManifestSHA256)
		}
	}
	rawModels := s.modelStore.List()
	entries := make([]modelListEntry, 0, len(rawModels))
	for _, m := range rawModels {
		isActive := activeID != "" &&
			m.ID == activeID &&
			(activeSHA == "" || strings.EqualFold(m.SHA256, activeSHA)) &&
			(activeMSHA == "" || strings.EqualFold(m.ManifestSHA256, activeMSHA))
		entries = append(entries, modelListEntry{
			Manifest:        m,
			IsActiveVersion: isActive,
		})
	}
	visSt, visOk := s.queryVisionStatus(cfg)
	runtimeModel := map[string]any{
		"vision_online":                visOk,
		"model_loaded":                 false,
		"active_model_id":              "",
		"active_model_sha256":          "",
		"active_model_manifest_sha256": "",
		"input_width":                  0,
		"input_height":                 0,
		"matches_confirmed":            false,
	}
	if visOk && visSt != nil {
		loaded, _ := strictBoolField(visSt, "model_loaded")
		rid, _ := strictStringField(visSt, "active_model_id")
		rsha, _ := strictStringField(visSt, "active_model_sha256")
		rmsha, _ := strictStringField(visSt, "active_model_manifest_sha256")
		runtimeModel["model_loaded"] = loaded
		runtimeModel["active_model_id"] = rid
		runtimeModel["active_model_sha256"] = rsha
		runtimeModel["active_model_manifest_sha256"] = rmsha
		runtimeModel["input_width"] = jsonInt(visSt, "model_input_width")
		runtimeModel["input_height"] = jsonInt(visSt, "model_input_height")
		runtimeModel["matches_confirmed"] = visionMatchesExpected(visSt, activeID, activeSHA, activeMSHA)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"simulated":                    false,
		"models":                       entries,
		"active_model":                 activeModelPtr,
		"runtime_model":                runtimeModel,
		"active_model_id":              activeID,
		"active_model_sha256":          activeSHA,
		"active_model_manifest_sha256": activeMSHA,
		"model_switch":                 s.getModelSwitchState(),
	})
}

func (s *Server) handleModelsValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var m models.Manifest
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"valid": false, "errors": []string{"invalid json"}})
		return
	}
	saved, errs := s.modelStore.RegisterManifest(m)
	if len(errs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"valid": false, "errors": errs})
		return
	}
	s.logBuf.Add("info", "models", fmt.Sprintf("模型清单已通过校验并登记: %s", saved.ID))
	writeJSON(w, http.StatusOK, map[string]any{"valid": true, "errors": []string{}, "model": saved})
}

func (s *Server) handleModelsUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	id := r.URL.Query().Get("model_id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing model_id query param"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<20)
	sha, err := s.modelStore.SaveWeightsStream(id, r.Body)
	if err != nil {
		s.logBuf.Add("warn", "models", fmt.Sprintf("模型权重上传校验失败 (%s): %v", id, err))
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.logBuf.Add("info", "models", fmt.Sprintf("模型权重已通过 SHA256 校验: %s (%s)", id, sha[:12]))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sha256": sha})
}

func (s *Server) handleModelsSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		ModelID        string `json:"model_id"`
		SHA256         string `json:"sha256"`
		ManifestSHA256 string `json:"manifest_sha256"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}

	// T08/F04/G03: 串行化模型切换提交；若上一笔超时切换仍在待核对中，先执行即时对账。
	// 若视觉端仍报告 switch_in_progress=true，明确返回 409 Conflict 并保持既有后台对账器不中断！
	s.switchMu.Lock()
	defer s.switchMu.Unlock()
	s.reconcileModelRuntimeLocked()

	curCfg := s.cfgStore.Get()
	prevState := s.getModelSwitchState()
	initVisInst := ""
	if visPre, visPreOK := s.queryVisionStatus(curCfg); visPreOK && visPre != nil {
		initVisInst, _ = strictStringField(visPre, "vision_instance_id")
		if prevState.Status == "unconfirmed_reconciling" || prevState.Status == "drift_detected" {
			if inProg, _ := strictBoolField(visPre, "switch_in_progress"); inProg {
				writeJSON(w, http.StatusConflict, map[string]any{
					"ok":              false,
					"status":          "busy_reconciling",
					"active_model_id": curCfg.Detection.ActiveModelID,
					"switch_op_id":    prevState.OpID,
					"error":           "视觉端正在执行上一笔未确认模型切换，已拒绝并发切换并保持后台对账，请稍后重试",
				})
				return
			}
		}
	}

	prevActive := curCfg.Detection.ActiveModelID
	prevActiveSHA := curCfg.Detection.ActiveModelSHA256
	prevActiveMSHA := curCfg.Detection.ActiveModelManifestSHA256
	var prevConfirmed models.Manifest
	hasPrevConfirmed := false
	if prevActive != "" {
		if pm, psha, perr := s.modelStore.VerifyConfirmedRevision(prevActive, prevActiveSHA, prevActiveMSHA); perr == nil {
			prevConfirmed = pm
			hasPrevConfirmed = true
			if prevActiveSHA == "" {
				prevActiveSHA = psha
			}
			if prevActiveMSHA == "" {
				prevActiveMSHA = pm.ManifestSHA256
			}
		} else if pm, psha, perr2 := s.modelStore.VerifyConfirmedActive(prevActive); perr2 == nil {
			prevConfirmed = pm
			hasPrevConfirmed = true
			if prevActiveSHA == "" {
				prevActiveSHA = psha
			}
			if prevActiveMSHA == "" {
				prevActiveMSHA = pm.ManifestSHA256
			}
		} else if pm, ok := s.modelStore.Find(prevActive); ok {
			prevConfirmed = pm
			if prevActiveSHA == "" {
				prevActiveSHA = pm.SHA256
			}
			if prevActiveMSHA == "" {
				prevActiveMSHA = models.CanonicalManifestSHA256(pm)
			}
		}
	}

	// R05/T03/F06/G01: 核对 3 元组版本 (id, sha256, manifest_sha256)、不可变磁盘清单与权重 SHA256，固定为不可变快照 candM
	candM, sha, err := s.modelStore.VerifyPackageByVersion(body.ModelID, body.SHA256, body.ManifestSHA256)
	if err != nil {
		if errors.Is(err, models.ErrCandidateVersionChanged) {
			s.logBuf.Add("warn", "models", fmt.Sprintf("拒绝切换已过期候选版本 (%s): %v", body.ModelID, err))
			writeJSON(w, http.StatusConflict, map[string]any{
				"ok":               false,
				"status":           "version_conflict",
				"active_model_id":  prevActive,
				"disk_rollback_ok": true,
				"error":            err.Error(),
			})
			return
		}
		if errors.Is(err, models.ErrInvalidModelVersionSpec) {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":               false,
				"status":           "rejected",
				"active_model_id":  prevActive,
				"disk_rollback_ok": true,
				"error":            err.Error(),
			})
			return
		}
		diskOK := true
		if body.ModelID != "" && body.ModelID == prevActive && hasPrevConfirmed {
			if _, restored, rerr := s.modelStore.RestoreConfirmedActive(prevActive); rerr != nil || !restored {
				diskOK = false
			}
		}
		s.logBuf.Add("warn", "models", fmt.Sprintf("拒绝切换不完整/无效模型 %s: %v（保持原模型 %s）", body.ModelID, err, prevActive))
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":               false,
			"status":           "rejected",
			"active_model_id":  prevActive,
			"disk_rollback_ok": diskOK,
			"error":            "模型包校验未通过，保持原模型: " + err.Error(),
		})
		return
	}
	candMSHA := models.CanonicalManifestSHA256(candM)
	candM.ManifestSHA256 = candMSHA

	// G02/F05: 在向视觉端试跑新候选 B 与置为 switching 之前，先确保上一已确认版本 A 的不可变 revisions/<prev_msha> 落盘保护！
	// 若此处失败，绝不下发 B 给视觉端，也不遗留 switching 状态！
	if prevActive != "" && hasPrevConfirmed {
		if err := s.modelStore.StageConfirmedRevision(prevConfirmed); err != nil {
			s.setModelSwitchState(ModelSwitchState{
				Status:            "idle",
				ExpectedModelID:   prevActive,
				ExpectedSHA256:    prevActiveSHA,
				ExpectedManifest:  prevActiveMSHA,
				RuntimeRollbackOK: true,
				ReconcilerActive:  false,
				ReconcilePhase:    "resolved",
				LastError:         "保护旧版不可变清单失败: " + err.Error(),
			})
			s.clearPendingSwitchLocked()
			s.logBuf.Add("error", "models", fmt.Sprintf("试跑前备份旧版不可变 revisions 清单失败，未下发新模型至视觉端: %v", err))
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":                  false,
				"status":              "failed",
				"rollback_status":     "not_started_preserved",
				"runtime_rollback_ok": true,
				"disk_rollback_ok":    true,
				"rollback_error":      "",
				"active_model_id":     prevActive,
				"error":               "保护旧版不可变清单失败（未变更运行态）: " + err.Error(),
			})
			return
		}
	}

	opID := s.newSwitchOpID()
	s.setModelSwitchState(ModelSwitchState{
		Status:                  "switching",
		OpID:                    opID,
		TargetModelID:           candM.ID,
		TargetSHA256:            sha,
		TargetManifestSHA:       candMSHA,
		ExpectedModelID:         prevActive,
		ExpectedSHA256:          prevActiveSHA,
		ExpectedManifest:        prevActiveMSHA,
		InitialVisionInstanceID: initVisInst,
		RuntimeRollbackOK:       false,
		ReconcilerActive:        false,
	})

	rollbackBoth := func(restoreDisk bool) (bool, bool, string) {
		var errs []string
		diskOK := true
		if restoreDisk {
			if prevActive == "" {
				if rerr := s.modelStore.RemoveUnconfirmedActiveFiles(candM.ID); rerr != nil {
					diskOK = false
					errs = append(errs, "清理未确认首次激活快照失败: "+rerr.Error())
				}
			} else if hasPrevConfirmed {
				if candM.ID == prevActive {
					if cerr := s.modelStore.CommitConfirmedManifest(prevConfirmed); cerr != nil {
						diskOK = false
						errs = append(errs, "恢复旧 confirmed_manifest 失败: "+cerr.Error())
					}
				}
				if _, _, rerr := s.modelStore.RestoreConfirmedActive(prevActive); rerr != nil {
					diskOK = false
					errs = append(errs, "恢复旧版清单与索引失败: "+rerr.Error())
				} else if _, vsha, verr := s.modelStore.VerifyConfirmedRevision(prevActive, prevConfirmed.SHA256, prevConfirmed.ManifestSHA256); verr != nil || !strings.EqualFold(vsha, prevConfirmed.SHA256) {
					diskOK = false
					errs = append(errs, "恢复后旧版权重与清单核验失败")
				}
			}
		}
		rbOp := s.newSwitchOpID()
		runtimeOK, rtErr := s.rollbackVisionToExpected(prevActive, prevActiveSHA, prevActiveMSHA, rbOp)
		if !runtimeOK && rtErr != "" {
			errs = append(errs, rtErr)
		}
		return runtimeOK, diskOK, strings.Join(errs, "; ")
	}

	// R05/T08/F06: 同步等待 aiyolo-vision 完成加载、SHA256 + manifest_sha256 复核、张量契约校验与试跑
	resp, ipcErr := ipc.QueryJSON(s.visionSock, fmt.Sprintf("SWITCH_MODEL %s %s %s %s", candM.ID, sha, candMSHA, opID), s.modelSwitchTimeout())
	if ipcErr != nil {
		// F04/G03: 超时后先即时查一次 STATUS；若已切至 B 则立刻补偿回退；
		// 否则记录可追踪状态 unconfirmed_reconciling、持久化 pending_model_switch.json 并启动两阶段持久对账器！
		visSt, visOk := s.queryVisionStatus(curCfg)
		lateSuccess := false
		if visOk && visSt != nil {
			if instNow, ok := strictStringField(visSt, "vision_instance_id"); ok && instNow != "" && initVisInst == "" {
				initVisInst = instNow
			}
			curVisID, _ := strictStringField(visSt, "active_model_id")
			curVisSHA, _ := strictStringField(visSt, "active_model_sha256")
			curVisMSHA, _ := strictStringField(visSt, "active_model_manifest_sha256")
			if curVisID == candM.ID && strings.EqualFold(curVisSHA, sha) &&
				(curVisMSHA == "" || strings.EqualFold(curVisMSHA, candMSHA)) {
				lateSuccess = true
			}
		}
		rtOK := false
		dkOK := true
		rbErr := ""
		rbStatus := "unconfirmed_reconciling"
		if lateSuccess {
			rtOK, dkOK, rbErr = rollbackBoth(candM.ID == prevActive)
			rbStatus = s.finishPostTrialFailureLocked(
				opID, candM.ID, sha, candMSHA, prevActive, prevActiveSHA, prevActiveMSHA, initVisInst,
				true, rtOK, rbErr,
			)
		} else if isIpcDialError(ipcErr) && !visOk {
			if candM.ID == prevActive && hasPrevConfirmed {
				if _, _, rerr := s.modelStore.RestoreConfirmedActive(prevActive); rerr != nil {
					dkOK = false
					rbErr = rerr.Error()
				}
			}
			rbStatus = "vision_offline"
			if rbErr == "" {
				rbErr = "aiyolo-vision 离线，切换请求未送达运行端"
			}
			s.setModelSwitchState(ModelSwitchState{
				Status:            "idle",
				OpID:              opID,
				ExpectedModelID:   prevActive,
				ExpectedSHA256:    prevActiveSHA,
				ExpectedManifest:  prevActiveMSHA,
				LateSuccessCaught: false,
				RuntimeRollbackOK: false,
				ReconcilerActive:  false,
				LastError:         rbErr,
			})
			s.clearPendingSwitchLocked()
		} else {
			if candM.ID == prevActive && hasPrevConfirmed {
				if _, _, rerr := s.modelStore.RestoreConfirmedActive(prevActive); rerr != nil {
					dkOK = false
					rbErr = rerr.Error()
				}
			}
			if rbErr == "" {
				rbErr = "切换超时且当前无法确认视觉端是否会迟到生效，已进入后台持续对账"
			}
			rbStatus = s.finishPostTrialFailureLocked(
				opID, candM.ID, sha, candMSHA, prevActive, prevActiveSHA, prevActiveMSHA, initVisInst,
				false, false, rbErr,
			)
		}
		s.logBuf.Add("warn", "models", fmt.Sprintf("模型切换未完成（视觉服务离线/超时，op=%s，late_success=%v，rt_rb=%v，status=%s，dk_rb=%v）: %v", opID, lateSuccess, rtOK, rbStatus, dkOK, ipcErr))
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":                    false,
			"status":                "failed",
			"rollback_status":       rbStatus,
			"switch_op_id":          opID,
			"active_model_id":       prevActive,
			"late_success_detected": lateSuccess,
			"runtime_rollback_ok":   rtOK,
			"disk_rollback_ok":      dkOK,
			"rollback_error":        rbErr,
			"error":                 "aiyolo-vision 服务离线或切换超时，未提交生效模型: " + ipcErr.Error(),
		})
		return
	}

	// T08/F06/G04: 严格校验视觉端成功回执（ok===true、model_loaded===true、op_id===opID 与三元组版本全部类型精确一致）
	okFlag, mismatchErr := validateSwitchSuccessReceipt(resp, candM.ID, sha, candMSHA, opID)
	if !okFlag {
		needRtRollback := mismatchErr != ""
		rtOK, dkOK, rbErr := false, true, ""
		rolledBack := false
		rbStatus := "rollback_unverified"
		if needRtRollback {
			// G04: 收到自相矛盾/残缺的 ok=true 回执时，先查 STATUS 核实真实运行态：
			// 若运行态确证仍在已确认版本 A 且未切换中，无需盲目覆盖；否则再执行补偿回退！
			if candM.ID == prevActive && hasPrevConfirmed {
				if _, _, rerr := s.modelStore.RestoreConfirmedActive(prevActive); rerr != nil {
					dkOK = false
					rbErr = rerr.Error()
				}
			}
			visSt, visOk := s.queryVisionStatus(curCfg)
			visInProg, _ := strictBoolField(visSt, "switch_in_progress")
			if visOk && !visInProg && visionMatchesExpected(visSt, prevActive, prevActiveSHA, prevActiveMSHA) {
				rtOK = true
				rolledBack = dkOK
				rbStatus = "verified_preserved"
				s.setModelSwitchState(ModelSwitchState{
					Status:            "idle",
					OpID:              opID,
					ExpectedModelID:   prevActive,
					ExpectedSHA256:    prevActiveSHA,
					ExpectedManifest:  prevActiveMSHA,
					RuntimeRollbackOK: true,
					ReconcilerActive:  false,
					ReconcilePhase:    "resolved",
				})
				s.clearPendingSwitchLocked()
			} else {
				var dk2 bool
				rtOK, dk2, rbErr = rollbackBoth(candM.ID == prevActive)
				dkOK = dkOK && dk2
				rolledBack = rtOK && dkOK
				rbStatus = s.finishPostTrialFailureLocked(
					opID, candM.ID, sha, candMSHA, prevActive, prevActiveSHA, prevActiveMSHA, initVisInst,
					false, rtOK, rbErr,
				)
			}
		} else {
			if candM.ID == prevActive && hasPrevConfirmed {
				if _, _, rerr := s.modelStore.RestoreConfirmedActive(prevActive); rerr != nil {
					dkOK = false
					rbErr = rerr.Error()
				}
			}
			visRolledBack, hasVisRB := strictBoolField(resp, "rolled_back")
			// F04: 严禁在视觉端返回 rolled_back=false 或未经核验时谎报 runtime_rollback_ok=true！
			if hasVisRB && !visRolledBack {
				rolledBack = false
				rtOK = false
				rbStatus = "rollback_failed"
				rbErr = "视觉端明确报告回退旧模型失败 (rolled_back=false)"
			} else if visRolledBack {
				if visionMatchesExpected(resp, prevActive, prevActiveSHA, prevActiveMSHA) {
					rtOK = true
					rolledBack = dkOK
					rbStatus = "rolled_back"
				} else if visSt, visOk := s.queryVisionStatus(curCfg); visOk && visionMatchesExpected(visSt, prevActive, prevActiveSHA, prevActiveMSHA) {
					rtOK = true
					rolledBack = dkOK
					rbStatus = "rolled_back"
				} else {
					rtOK = false
					rolledBack = false
					rbStatus = "rollback_unverified"
					if rbErr == "" {
						rbErr = "视觉端声称已回退，但未提供与已确认版本一致的运行态凭证"
					}
				}
			}
			if rtOK {
				s.setModelSwitchState(ModelSwitchState{
					Status:            "idle",
					OpID:              opID,
					ExpectedModelID:   prevActive,
					ExpectedSHA256:    prevActiveSHA,
					ExpectedManifest:  prevActiveMSHA,
					RuntimeRollbackOK: true,
					ReconcilerActive:  false,
					ReconcilePhase:    "resolved",
				})
				s.clearPendingSwitchLocked()
			} else {
				s.setModelSwitchState(ModelSwitchState{
					Status:            "drift_detected",
					OpID:              opID,
					TargetModelID:     candM.ID,
					TargetSHA256:      sha,
					TargetManifestSHA: candMSHA,
					ExpectedModelID:   prevActive,
					ExpectedSHA256:    prevActiveSHA,
					ExpectedManifest:  prevActiveMSHA,
					RuntimeRollbackOK: false,
					ReconcilerActive:  false,
					LastError:         rbErr,
				})
			}
		}
		errMsg := mismatchErr
		if errMsg == "" {
			errMsg, _ = strictStringField(resp, "error")
		}
		if errMsg == "" {
			errMsg = "视觉端模型加载或试跑失败"
		}
		s.logBuf.Add("warn", "models", fmt.Sprintf("视觉端拒绝模型 %s: %s（rolled_back=%v，rt_rb=%v，status=%s，保持原模型 %s）", candM.ID, errMsg, rolledBack, rtOK, rbStatus, prevActive))
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":                  false,
			"status":              "failed",
			"rollback_status":     rbStatus,
			"switch_op_id":        opID,
			"rolled_back":         rolledBack,
			"runtime_rollback_ok": rtOK,
			"disk_rollback_ok":    dkOK,
			"rollback_error":      rbErr,
			"active_model_id":     prevActive,
			"error":               errMsg,
		})
		return
	}

	// T08/F04/F05/F06/G02: 先用本次固定的 candM 快照原子提交 revisions/<msha>、confirmed_manifest.json 与 manifest.json，
	// 失败统一经由 finishPostTrialFailureLocked 收口并强制双端回退（绝不残留 switching）！
	if err := s.modelStore.CommitConfirmedManifest(candM); err != nil {
		rtOK, dkOK, rbErr := rollbackBoth(candM.ID == prevActive)
		rbStatus := s.finishPostTrialFailureLocked(
			opID, candM.ID, sha, candMSHA, prevActive, prevActiveSHA, prevActiveMSHA, initVisInst,
			false, rtOK, rbErr,
		)
		s.logBuf.Add("error", "models", fmt.Sprintf("写入 confirmed_manifest.json 失败，已执行回退 (rt=%v, dk=%v, status=%s): %v", rtOK, dkOK, rbStatus, err))
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok":                  false,
			"status":              "failed",
			"rollback_status":     rbStatus,
			"switch_op_id":        opID,
			"runtime_rollback_ok": rtOK,
			"disk_rollback_ok":    dkOK,
			"rollback_error":      rbErr,
			"active_model_id":     prevActive,
			"error":               "持久化已确认模型快照失败: " + err.Error(),
		})
		return
	}

	savedCfg, err := s.cfgStore.UpdateActiveModel(candM.ID, sha, candMSHA)
	if err != nil {
		// T08/F04/G02: 配置落盘失败时，双端回退并统一经由 finishPostTrialFailureLocked 收口（绝不残留 switching）！
		rtOK, dkOK, rbErr := rollbackBoth(true)
		rbStatus := s.finishPostTrialFailureLocked(
			opID, candM.ID, sha, candMSHA, prevActive, prevActiveSHA, prevActiveMSHA, initVisInst,
			false, rtOK, rbErr,
		)
		s.logBuf.Add("error", "models", fmt.Sprintf("保存生效模型配置失败，已触发双端回退至 %s (rt=%v, dk=%v, status=%s): %v", prevActive, rtOK, dkOK, rbStatus, err))
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok":                  false,
			"status":              "failed",
			"rollback_status":     rbStatus,
			"switch_op_id":        opID,
			"runtime_rollback_ok": rtOK,
			"disk_rollback_ok":    dkOK,
			"rollback_error":      rbErr,
			"active_model_id":     prevActive,
			"error":               "写入生效模型配置失败: " + err.Error(),
		})
		return
	}

	s.setModelSwitchState(ModelSwitchState{
		Status:            "idle",
		OpID:              opID,
		ExpectedModelID:   candM.ID,
		ExpectedSHA256:    sha,
		ExpectedManifest:  candMSHA,
		RuntimeRollbackOK: true,
		ReconcilerActive:  false,
		ReconcilePhase:    "resolved",
	})
	s.clearPendingSwitchLocked()
	s.logBuf.Add("info", "models", fmt.Sprintf("模型 %s（sha=%s，manifest=%s）已通过张量校验、试跑与双端持久化并正式生效", candM.ID, sha[:12], candMSHA[:12]))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                           true,
		"status":                       "active",
		"switch_op_id":                 opID,
		"active_model_id":              candM.ID,
		"active_model_sha256":          sha,
		"active_model_manifest_sha256": candMSHA,
		"config_version":               savedCfg.ConfigVersion,
		"sha256":                       sha,
	})
}

func (s *Server) handleModelsDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		ModelID string `json:"model_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := s.modelStore.Delete(body.ModelID, s.cfgStore.Get().Detection.ActiveModelID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.logBuf.Add("info", "models", fmt.Sprintf("已移除模型: %s", body.ModelID))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleOfficialYOLOv8n(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if origin := r.Header.Get("Origin"); origin != "http://"+r.Host && origin != "https://"+r.Host {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "请从本机管理页面启动下载"})
		return
	}
	if r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.Header.Get("Content-Type") != "application/json" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "官方模型下载不接受自定义参数"})
		return
	}
	job, code, err := s.converter.SubmitOfficial()
	if err != nil {
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, code, map[string]any{"ok": true, "job": job})
}

func (s *Server) handleModelsConvertUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	q := r.URL.Query()
	sizeVal, _ := strconv.Atoi(q.Get("size"))
	end2end := q.Get("end2end") == "1" || strings.EqualFold(q.Get("end2end"), "true")
	r.Body = http.MaxBytesReader(w, r.Body, 256<<20)
	job, code, err := s.converter.Submit(models.ConvertRequest{
		Filename:         q.Get("filename"),
		ModelID:          q.Get("id"),
		Name:             q.Get("name"),
		Arch:             q.Get("arch"),
		Precision:        q.Get("precision"),
		Size:             sizeVal,
		ColorOrder:       q.Get("color_order"),
		Layout:           q.Get("layout"),
		Classes:          q.Get("classes"),
		End2End:          end2end,
		CalibrationDir:   q.Get("calibration_dir"),
		CalibrationLabel: q.Get("calibration_label"),
	}, r.Body)
	if err != nil {
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, code, map[string]any{"ok": true, "job": job})
}

func (s *Server) handleModelsInspect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	q := r.URL.Query()
	r.Body = http.MaxBytesReader(w, r.Body, 256<<20)
	res, code, err := s.converter.InspectFile(q.Get("filename"), q.Get("arch"), r.Body)
	if err != nil {
		writeJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, code, res)
}

func (s *Server) handleModelsJobs(w http.ResponseWriter, _ *http.Request) {
	running, jobs := s.converter.ListJobs()
	writeJSON(w, http.StatusOK, map[string]any{
		"simulated": false,
		"running":   running,
		"jobs":      jobs,
	})
}

// handleCalibrationUpload 接收网页上传的 INT8 校准图 .zip，防 Zip-Slip 安全解压至 /var/lib/aiyolo/calibration/<label>。
func (s *Server) handleCalibrationUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	label := strings.TrimSpace(r.URL.Query().Get("label"))
	if label == "" {
		label = "cal-" + time.Now().Format("20060102-150405")
	}
	if !reCalLabel.MatchString(label) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "校准集名称仅支持字母/数字/._-（≤48 字符）"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	data, err := io.ReadAll(r.Body)
	if err != nil || len(data) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取校准压缩包失败或文件为空"})
		return
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅支持标准 .zip 压缩包（内含 .jpg/.png 校准图）"})
		return
	}

	targetDir := filepath.Join(s.calibrationDir, label)
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	const maxImages = 300
	const maxUncompressed int64 = 96 << 20
	var totalBytes int64
	savedCount := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.Contains(f.Name, "..") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "压缩包包含非法路径（已拦截 Zip-Slip）"})
			return
		}
		ext := strings.ToLower(filepath.Ext(f.Name))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".bmp" {
			continue
		}
		if savedCount >= maxImages {
			break
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		limited := io.LimitReader(rc, 8<<20)
		imgBytes, readErr := io.ReadAll(limited)
		_ = rc.Close()
		if readErr != nil || len(imgBytes) == 0 {
			continue
		}
		totalBytes += int64(len(imgBytes))
		if totalBytes > maxUncompressed {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "解压总体积超过 96 MB 上限"})
			return
		}
		savedCount++
		outName := fmt.Sprintf("img_%03d%s", savedCount, ext)
		if err := os.WriteFile(filepath.Join(targetDir, outName), imgBytes, 0o640); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	if savedCount == 0 {
		_ = os.RemoveAll(targetDir)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "压缩包内未找到有效的 .jpg / .png / .bmp 校准图"})
		return
	}
	s.logBuf.Add("info", "models", fmt.Sprintf("已上传 INT8 校准图集 %s（%d 张）", label, savedCount))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"calibration_label": label,
		"calibration_dir":   targetDir,
		"image_count":       savedCount,
		"total_bytes":       totalBytes,
	})
}

// handleTestImage 接收单张 .jpg/.png 静态图校验尺寸、色序与当前激活模型兼容性。
func (s *Server) handleTestImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	data, err := io.ReadAll(r.Body)
	if err != nil || len(data) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取测试图片失败或文件为空"})
		return
	}
	cfgImg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "仅支持标准 JPEG / PNG 静态测试图"})
		return
	}
	cfg := s.cfgStore.Get()
	modelInfo := map[string]any{
		"active_model_id":              cfg.Detection.ActiveModelID,
		"active_model_sha256":          cfg.Detection.ActiveModelSHA256,
		"active_model_manifest_sha256": cfg.Detection.ActiveModelManifestSHA256,
	}
	if m, ok := s.resolveConfirmedActiveManifest(cfg); ok {
		modelInfo["arch"] = m.Arch
		modelInfo["input"] = fmt.Sprintf("%dx%d %s", m.Input.Width, m.Input.Height, m.Input.ColorOrder)
		modelInfo["output_layout"] = m.OutputLayout
		modelInfo["decoder_version"] = m.DecoderVersion
		modelInfo["classes"] = m.Classes
		modelInfo["active_model_sha256"] = m.SHA256
		modelInfo["active_model_manifest_sha256"] = m.ManifestSHA256
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"simulated":          false,
		"inference_executed": false,
		"capability_status":  "metadata_only",
		"image_format":       format,
		"image_width":        cfgImg.Width,
		"image_height":       cfgImg.Height,
		"model":              modelInfo,
		"boxes":              []any{},
		"note":               "当前仅完成静态图格式与模型元数据核对，未执行 NPU 推理（板端单图离线推理通道尚未接入）。",
	})
}

func (s *Server) handleNetworkApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	s.netMu.Lock()
	defer s.netMu.Unlock()
	cfg := s.cfgStore.Get()
	appliedNet := cfg.Network
	if appliedNet.DNS != nil {
		appliedNet.DNS = append([]string(nil), appliedNet.DNS...)
	}
	target, err := s.applyEthernet(appliedNet, network.WiredTarget{})
	if err != nil {
		s.logBuf.Add("warn", "network", fmt.Sprintf("下发有线网络变更失败（已保持旧配置）: %v", err))
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// R09/T10: 严格绑定本次实际下发成功的网络快照与事务 ID
	s.rollbackTarget = target
	st := s.netGuard.BeginWithSnapshot(appliedNet.RollbackTimeoutSec, appliedNet)
	s.logBuf.Add("warn", "network", fmt.Sprintf("有线网络已应用 (tx=%s) 并进入确认倒计时（%d 秒未确认自动回滚）", st.TxID, appliedNet.RollbackTimeoutSec))
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleNetworkConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		TxID string `json:"tx_id"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
	}
	// T10: 严禁空编号、旧编号或已过期事务确认；在同一受保护临界区内校验、持久化已下发快照并结束守卫
	s.netMu.Lock()
	defer s.netMu.Unlock()
	st, err := s.netGuard.ConfirmTxWithPersist(body.TxID, func(rawSnap any) error {
		if snapNet, ok := rawSnap.(config.NetworkConfig); ok {
			return s.cfgStore.SaveConfirmedNetworkSnapshot(snapNet)
		}
		return s.cfgStore.SaveConfirmedNetwork()
	})
	if err != nil {
		if errors.Is(err, network.ErrPersistFailed) {
			s.logBuf.Add("error", "network", fmt.Sprintf("写入已确认网络基线失败（保持回滚保护）: %v", err))
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":    false,
				"error": "持久化已确认网络基线失败，回滚保护保持开启: " + err.Error(),
			})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	s.logBuf.Add("info", "network", fmt.Sprintf("网络变更 (tx=%s) 已由管理员确认生效并更新独立网络基线", strings.TrimSpace(body.TxID)))
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleNetworkStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.netGuard.Status())
}

func (s *Server) handleWifiStatus(w http.ResponseWriter, _ *http.Request) {
	cfg := s.cfgStore.Get()
	res, err := s.wifiMgr.Status(cfg.Network.Hostname, cfg.Network.Interface, cfg.Network.FallbackWiredIP)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWifiScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	res, err := s.wifiMgr.Scan()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWifiConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		SSID     string `json:"ssid"`
		Password string `json:"password"`
		Hidden   bool   `json:"hidden"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	res, err := s.wifiMgr.Connect(body.SSID, body.Password, body.Hidden)
	if err != nil {
		s.logBuf.Add("warn", "wifi", fmt.Sprintf("连接 Wi-Fi '%s' 失败: %v", body.SSID, err))
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.logBuf.Add("info", "wifi", fmt.Sprintf("已连接 Wi-Fi '%s' 并设为开机自动重连", body.SSID))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWifiForget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	res, err := s.wifiMgr.Forget(body.Name)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.logBuf.Add("info", "wifi", fmt.Sprintf("已忘记 Wi-Fi 配置: %s", body.Name))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleHardware(w http.ResponseWriter, _ *http.Request) {
	cfg := s.cfgStore.Get()
	visSt, visOk := s.queryVisionStatus(cfg)
	mtkSt, mtkOk := s.queryMtkmboxStatus(cfg)

	hdmiState := "待连接 aiyolo-vision"
	hdmiTiming := "待上板读取"
	hdmiNode := "按能力动态发现（不固定 /dev/video0）"
	if visOk {
		if locked, _ := visSt["signal_locked"].(bool); locked {
			hdmiState = "信号已锁定"
		} else {
			hdmiState = "未锁定信号"
		}
		if t, ok := visSt["input_timing"].(string); ok && t != "" {
			hdmiTiming = t
		}
		if hw, ok := visSt["hardware"].(map[string]any); ok {
			if first, ok := hw["hdmirx_first"].(string); ok && first != "" {
				hdmiNode = first
			}
		}
	}

	ports := []any{}
	if mtkOk {
		if pList, ok := mtkSt["ch343_ports"].([]any); ok {
			ports = pList
		}
	}

	edidBackupAvail := false
	if s.edidMgr != nil {
		if est, err := s.edidMgr.Status(); err == nil && est != nil {
			edidBackupAvail, _ = est["has_default_backup"].(bool)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"simulated": false,
		"hdmi": map[string]any{
			"state":                   hdmiState,
			"node":                    hdmiNode,
			"timing":                  hdmiTiming,
			"edid_backup_available":   edidBackupAvail,
			"edid_write_supported_v1": cfg.System.EdidWriteEnabled,
		},
		"mtkmbox": map[string]any{
			"enabled":     cfg.Mtkmbox.Enabled,
			"port_path":   cfg.Mtkmbox.PortPath,
			"baud_rate":   cfg.Mtkmbox.BaudRate,
			"protocol":    cfg.Mtkmbox.Protocol,
			"ch343_ports": ports,
			"note":        "已核对 8K/1K 协议：默认 MAKCU ASCII 115200 8N1；需严格完成 km.version() 握手后才启用 km.echo(0) + km.buttons(1) 事件流",
		},
		"usb": map[string]any{
			"udc_state":     "已停用（改用外接 mtkmbox CH343 串口）",
			"f_hid_warning": "已按需求取消板载 USB OTG 鼠标兼容性适配，改为外接 mtkmbox 透传盒子。",
			"matrix_rows":   []any{},
		},
	})
}

func (s *Server) handleEdidStatus(w http.ResponseWriter, _ *http.Request) {
	if s.edidMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "EDID 管理器未初始化"})
		return
	}
	res, err := s.edidMgr.Status()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	res["simulated"] = false
	cfg := s.cfgStore.Get()
	reqFirstBoot := config.RequireFirstBootEnabled(cfg)
	res["write_enabled"] = cfg.System.EdidWriteEnabled
	res["require_first_boot_edid"] = reqFirstBoot
	visSt, visOk := s.queryVisionStatus(cfg)
	res["vision_online"] = visOk

	// T05: 区分磁盘历史回读与当前视觉实例真实硬件状态；仅当视觉在线、未写入中、本次启动已核验且与磁盘有效绑定版本/长度/摘要全一致时才点亮成功！
	liveVerified := false
	liveState := "vision_offline"
	liveSHA := ""
	liveBytes := 0
	liveNode := ""
	liveRev := ""
	visInstID := ""

	if visOk && visSt != nil {
		for _, k := range []string{
			"vision_instance_id",
			"edid_bound_on_disk", "edid_verified_this_boot", "edid_auto_rebind_paused",
			"capture_allowed", "edid_gate_state", "edid_active_rev_id",
			"edid_readback_sha256", "edid_readback_bytes", "edid_readback_node",
			"edid_busy", "edid_subprocess_stuck", "edid_active_req_id", "edid_last_error",
		} {
			if v, ok := visSt[k]; ok {
				res[k] = v
			}
		}
		if hw, ok := visSt["hardware"].(map[string]any); ok {
			res["tools"] = map[string]any{
				"python3_present":  hw["python3_present"],
				"v4l2_ctl_present": hw["v4l2_ctl_present"],
			}
		}
		visInstID, _ = visSt["vision_instance_id"].(string)
		visBusy, _ := visSt["edid_busy"].(bool)
		visStuck, _ := visSt["edid_subprocess_stuck"].(bool)
		visVerified, _ := visSt["edid_verified_this_boot"].(bool)
		liveRev, _ = visSt["edid_active_rev_id"].(string)
		liveSHA, _ = visSt["edid_readback_sha256"].(string)
		liveBytesVal, hasLiveBytes := strictIntField(visSt, "edid_readback_bytes")
		if hasLiveBytes {
			liveBytes = liveBytesVal
		}
		liveNode, _ = visSt["edid_readback_node"].(string)

		activeMap, _ := res["active_binding"].(map[string]any)
		activeRev := ""
		activeSHA := ""
		activeBytes := 0
		if activeMap != nil {
			activeRev, _ = activeMap["revision_id"].(string)
			activeSHA, _ = activeMap["sha256"].(string)
			if ab, ok := strictIntField(activeMap, "byte_length"); ok {
				activeBytes = ab
			}
		}

		if visStuck {
			liveState = "subprocess_stuck_busy"
		} else if visBusy {
			liveState = "busy_writing"
		} else if !visVerified {
			liveState = "unverified_this_boot"
		} else if activeMap == nil || activeRev == "" || !reSHA256.MatchString(activeSHA) || !validEdidByteLen(activeBytes) {
			liveState = "no_valid_binding"
		} else if visInstID == "" {
			liveState = "missing_instance_id"
		} else if !hasLiveBytes || !validEdidByteLen(liveBytes) || liveRev != activeRev || !strings.EqualFold(liveSHA, activeSHA) || liveBytes != activeBytes {
			liveState = "version_mismatch"
		} else if !edidFitsCurrentDriver(res, liveNode, liveBytes) {
			liveState = "driver_mismatch"
			res["edid_verified_this_boot"] = false
		} else {
			liveVerified = true
			liveState = "verified_live"
		}
	} else {
		res["edid_verified_this_boot"] = false
		res["capture_allowed"] = false
		res["edid_busy"] = false
	}

	outSHA := ""
	outBytes := 0
	outNode := ""
	if liveVerified {
		outSHA = liveSHA
		outBytes = liveBytes
		outNode = liveNode
	}

	res["readback_verified"] = liveVerified
	res["applied_to_hdmirx"] = liveVerified
	res["runtime_readback"] = map[string]any{
		"verified":           liveVerified,
		"state":              liveState,
		"disk_only":          false,
		"vision_online":      visOk,
		"vision_instance_id": visInstID,
		"revision_id":        liveRev,
		"sha256":             outSHA,
		"byte_length":        outBytes,
		"node":               outNode,
	}
	writeJSON(w, http.StatusOK, res)
}

// runVisionEdidJob 统一经由 aiyolo-vision 单一设备执行器提交并轮询带实例 ID、req_id、op、终态与严格整型退出码核验的 EDID 任务（E03/E06/T06/F01）。
// 严禁在 IPC 异常或超时后回退到本地直接写设备（控制服务保持 PrivateDevices=true）。
func (s *Server) runVisionEdidJob(cmd, expectedOp string) (map[string]any, int, error) {
	submitResp, err := ipc.QueryJSON(s.visionSock, cmd, 5*time.Second)
	if err != nil {
		return nil, http.StatusServiceUnavailable, fmt.Errorf("aiyolo-vision 服务离线或 IPC 通信失败（已禁止控制服务直接写设备）: %w", err)
	}
	if busy, _ := submitResp["busy"].(bool); busy {
		errMsg, _ := submitResp["error"].(string)
		if errMsg == "" {
			errMsg = "已有正在执行的 EDID 硬件操作，请稍后再试"
		}
		return submitResp, http.StatusConflict, errors.New(errMsg)
	}
	if accepted, _ := submitResp["accepted"].(bool); accepted {
		reqID, hasReqID := strictInt64Field(submitResp, "req_id")
		if !hasReqID || reqID <= 0 {
			return submitResp, http.StatusBadGateway, errors.New("视觉服务返回了缺失或非法的整型 EDID req_id")
		}
		wantInst, _ := submitResp["vision_instance_id"].(string)
		wantInst = strings.TrimSpace(wantInst)
		if wantInst == "" {
			return submitResp, http.StatusBadGateway, errors.New("视觉服务提交响应缺少 vision_instance_id，拒绝采信")
		}
		subOp, _ := submitResp["op"].(string)
		if subOp != expectedOp {
			return submitResp, http.StatusBadGateway, fmt.Errorf("视觉服务提交响应缺少或错配操作类型 op（期望 %s，实际 %q）", expectedOp, subOp)
		}
		deadline := time.Now().Add(28 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(150 * time.Millisecond)
			pollResp, perr := ipc.QueryJSON(s.visionSock, fmt.Sprintf("EDID_JOB %d", reqID), 2*time.Second)
			if perr != nil {
				continue
			}
			if found, _ := pollResp["found"].(bool); !found {
				return pollResp, http.StatusBadGateway, errors.New("视觉服务未找到对应的 EDID 任务记录（可能已重启）")
			}
			// T06/F01: 严禁覆盖或忽略错号、缺/错实例或错操作回复！
			gotReqID, hasGotReqID := strictInt64Field(pollResp, "req_id")
			if !hasGotReqID || gotReqID != reqID {
				return pollResp, http.StatusBadGateway, fmt.Errorf("EDID 轮询任务号缺失或不匹配（期望 #%d，收到 #%d），拒绝采信", reqID, gotReqID)
			}
			gotInst, _ := pollResp["vision_instance_id"].(string)
			if strings.TrimSpace(gotInst) != wantInst {
				return pollResp, http.StatusBadGateway, fmt.Errorf("视觉服务实例已变更或缺失（期望 %s，收到 %q），旧任务编号已失效", wantInst, gotInst)
			}
			if gotOp, _ := pollResp["op"].(string); gotOp != expectedOp {
				return pollResp, http.StatusBadGateway, fmt.Errorf("EDID 任务操作类型不匹配（期望 %s，收到 %q），拒绝采信", expectedOp, gotOp)
			}
			if done, _ := pollResp["done"].(bool); done {
				stateStr, _ := pollResp["state"].(string)
				exitCode, hasExitCode := strictIntField(pollResp, "exit_code")
				resultMap, hasResult := pollResp["result"].(map[string]any)
				if !hasResult || resultMap == nil {
					resultMap = map[string]any{"ok": false, "error": "EDID 任务缺少结构化返回"}
				}
				if stateStr != "completed" {
					msg, _ := resultMap["error"].(string)
					if msg == "" {
						msg = fmt.Sprintf("EDID 任务 #%d 终态为 %q（非 completed）", reqID, stateStr)
					}
					return resultMap, http.StatusBadRequest, errors.New(msg)
				}
				if !hasExitCode {
					return resultMap, http.StatusBadGateway, fmt.Errorf("EDID 任务 #%d 缺少有效整型退出码 exit_code，拒绝采信", reqID)
				}
				if exitCode != 0 {
					msg, _ := resultMap["error"].(string)
					if msg == "" {
						msg = fmt.Sprintf("EDID 任务 #%d 退出码非零 (%d)", reqID, exitCode)
					}
					return resultMap, http.StatusBadRequest, errors.New(msg)
				}
				if !hasResult {
					return resultMap, http.StatusBadGateway, errors.New("EDID 任务缺少结构化 result 返回")
				}
				out := make(map[string]any, len(resultMap)+4)
				for k, v := range resultMap {
					out[k] = v
				}
				out["req_id"] = gotReqID
				out["op"] = expectedOp
				out["exit_code"] = exitCode
				out["vision_instance_id"] = wantInst
				return out, http.StatusOK, nil
			}
		}
		return map[string]any{"ok": false, "req_id": reqID, "timed_out": true}, http.StatusGatewayTimeout,
			fmt.Errorf("等待视觉服务完成 EDID 任务 #%d 超时（后台仍由视觉服务单一执行器串行收尾，请刷新状态核对）", reqID)
	}
	// F01: 同步返回分支同样强制要求完整任务元数据（实例、op、整型 req_id、终态 completed、整型 exit_code=0），拒绝裸 {"ok":true}！
	syncInst, _ := submitResp["vision_instance_id"].(string)
	if strings.TrimSpace(syncInst) == "" {
		return submitResp, http.StatusBadGateway, errors.New("EDID 同步返回缺少 vision_instance_id，拒绝采信")
	}
	syncOp, _ := submitResp["op"].(string)
	if syncOp != expectedOp {
		return submitResp, http.StatusBadGateway, fmt.Errorf("EDID 同步返回缺少或错配操作类型 op（期望 %s，收到 %q）", expectedOp, syncOp)
	}
	syncReqID, hasSyncReqID := strictInt64Field(submitResp, "req_id")
	if !hasSyncReqID || syncReqID <= 0 {
		return submitResp, http.StatusBadGateway, errors.New("EDID 同步返回缺少有效整型 req_id，拒绝采信")
	}
	stStr, _ := submitResp["state"].(string)
	if stStr != "completed" {
		return submitResp, http.StatusBadRequest, fmt.Errorf("EDID 同步返回终态非 completed: %q", stStr)
	}
	exitCode, hasEC := strictIntField(submitResp, "exit_code")
	if !hasEC {
		return submitResp, http.StatusBadGateway, errors.New("EDID 同步返回缺少有效整型 exit_code，拒绝采信")
	}
	if exitCode != 0 {
		return submitResp, http.StatusBadRequest, fmt.Errorf("EDID 同步返回退出码非零 (%d)", exitCode)
	}
	return submitResp, http.StatusOK, nil
}

func verifyEdidProvisionProof(resp map[string]any) (bool, string) {
	if okFlag, _ := resp["ok"].(bool); !okFlag {
		if msg, _ := resp["error"].(string); msg != "" {
			return false, msg
		}
		return false, "首次 EDID 绑定未成功"
	}
	if rb, _ := resp["readback_verified"].(bool); !rb {
		return false, "缺少 readback_verified=true 逐字节回读证明"
	}
	if hwOK, _ := resp["hardware_verified_active"].(bool); !hwOK {
		return false, "缺少 hardware_verified_active=true 硬件生效证明"
	}
	if fbOK, _ := resp["first_boot_bound"].(bool); !fbOK {
		return false, "缺少 first_boot_bound=true 真实显示器 1:1 首绑证明"
	}
	if rev, _ := resp["active_rev_id"].(string); strings.TrimSpace(rev) == "" {
		return false, "缺少已提交版本编号 active_rev_id"
	}
	sha, _ := resp["readback_sha256"].(string)
	if !reSHA256.MatchString(sha) {
		return false, "缺少完整 64 位回读摘要 readback_sha256"
	}
	rbBytes, hasBytes := strictIntField(resp, "readback_bytes")
	if !hasBytes || !validEdidByteLen(rbBytes) {
		return false, "缺少或非法的整型回读字节长度 readback_bytes（必须为 128..512 且为 128 的倍数）"
	}
	if binding, ok := resp["binding"].(map[string]any); ok && binding != nil {
		if bSHA, ok := binding["sha256"].(string); ok && bSHA != "" && !strings.EqualFold(bSHA, sha) {
			return false, "binding.sha256 与 readback_sha256 不一致"
		}
		if bLen, ok := strictIntField(binding, "byte_length"); ok && bLen != rbBytes {
			return false, fmt.Sprintf("binding.byte_length (%d) 与 readback_bytes (%d) 不一致", bLen, rbBytes)
		}
	}
	return true, ""
}

func verifyEdidApplyProof(resp map[string]any, requireFirstBootBound bool, expectedSHA string, expectedBytes int) (bool, string) {
	if okFlag, _ := resp["ok"].(bool); !okFlag {
		if msg, _ := resp["error"].(string); msg != "" {
			return false, msg
		}
		return false, "EDID 硬件写入未成功"
	}
	if rb, _ := resp["readback_verified"].(bool); !rb {
		return false, "缺少 readback_verified=true 逐字节回读证明"
	}
	if hwOK, _ := resp["hardware_verified_active"].(bool); !hwOK {
		return false, "缺少 hardware_verified_active=true 硬件生效证明"
	}
	if rev, _ := resp["active_rev_id"].(string); strings.TrimSpace(rev) == "" {
		return false, "缺少已提交版本编号 active_rev_id"
	}
	sha, _ := resp["readback_sha256"].(string)
	if !reSHA256.MatchString(sha) {
		return false, "缺少完整 64 位回读摘要 readback_sha256"
	}
	if expectedSHA != "" && !strings.EqualFold(sha, expectedSHA) {
		return false, fmt.Sprintf("回读摘要 (%s) 与用户确认候选摘要 (%s) 不一致", sha[:12], expectedSHA[:12])
	}
	rbBytes, hasBytes := strictIntField(resp, "readback_bytes")
	if !hasBytes || !validEdidByteLen(rbBytes) {
		return false, "缺少或非法的整型回读字节长度 readback_bytes（必须为 128..512 且为 128 的倍数）"
	}
	if expectedBytes > 0 && rbBytes != expectedBytes {
		return false, fmt.Sprintf("回读长度 (%d B) 与用户确认候选长度 (%d B) 不一致", rbBytes, expectedBytes)
	}
	if binding, ok := resp["binding"].(map[string]any); ok && binding != nil {
		if bSHA, ok := binding["sha256"].(string); ok && bSHA != "" && !strings.EqualFold(bSHA, sha) {
			return false, "binding.sha256 与 readback_sha256 不一致"
		}
		if bLen, ok := strictIntField(binding, "byte_length"); ok && bLen != rbBytes {
			return false, fmt.Sprintf("binding.byte_length (%d) 与 readback_bytes (%d) 不一致", bLen, rbBytes)
		}
	}
	if requireFirstBootBound {
		if fbOK, _ := resp["first_boot_bound"].(bool); !fbOK {
			return false, "强制首绑模式下拒绝无 first_boot_bound=true 证明的写入结果"
		}
	}
	return true, ""
}

func verifyEdidRestoreProof(resp map[string]any) (bool, string) {
	if okFlag, _ := resp["ok"].(bool); !okFlag {
		if msg, _ := resp["error"].(string); msg != "" {
			return false, msg
		}
		return false, "恢复原厂默认 EDID 未成功"
	}
	if rf, _ := resp["restored_to_factory"].(bool); !rf {
		return false, "缺少 restored_to_factory=true 原厂恢复证明"
	}
	if rb, _ := resp["readback_verified"].(bool); !rb {
		return false, "缺少 readback_verified=true 原厂回读证明"
	}
	if paused, _ := resp["auto_rebind_paused"].(bool); !paused {
		return false, "缺少 auto_rebind_paused=true 暂停自动重绑确认"
	}
	if sha, _ := resp["readback_sha256"].(string); !reSHA256.MatchString(sha) {
		return false, "缺少完整 64 位原厂回读摘要 readback_sha256"
	}
	rbBytes, hasBytes := strictIntField(resp, "readback_bytes")
	if !hasBytes || !validEdidByteLen(rbBytes) {
		return false, "缺少或非法的整型原厂回读字节长度 readback_bytes（必须为 128..512 且为 128 的倍数）"
	}
	return true, ""
}

func (s *Server) handleEdidCapture(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if s.edidMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "EDID 管理器未初始化"})
		return
	}
	var body struct {
		Connector string `json:"connector"`
		Mode      string `json:"mode"`
		Profile   string `json:"profile"`
		Blocks    int    `json:"blocks"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Mode == "" {
		body.Mode = "exact"
	}
	res, code, err := s.edidMgr.Capture(body.Connector, body.Mode, body.Profile, body.Blocks)
	if err != nil {
		writeJSON(w, code, map[string]any{"ok": false, "error": err.Error(), "detail": res})
		return
	}
	s.logBuf.Add("info", "edid", fmt.Sprintf("已从 HDMI OUT 只读采集候选 EDID (mode=%s，未修改已确认生效版本)", body.Mode))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleEdidProvision(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Connector string `json:"connector"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
	}
	cmd := "EDID_PROVISION"
	conn := strings.TrimSpace(body.Connector)
	if conn != "" {
		if !hardware.ValidateConnector(conn) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "非法 HDMI OUT 连接器名称"})
			return
		}
		cmd = "EDID_PROVISION " + conn
	}
	// 唯一经由具备 /dev/video* 权限的 aiyolo-vision 串行执行首绑（保持 control-api PrivateDevices=true）
	resp, code, err := s.runVisionEdidJob(cmd, "EDID_PROVISION")
	if err != nil {
		s.logBuf.Add("warn", "edid", fmt.Sprintf("首次 EDID 采集写入失败: %v", err))
		writeJSON(w, code, map[string]any{"ok": false, "error": err.Error(), "detail": resp})
		return
	}
	if verified, reason := verifyEdidProvisionProof(resp); !verified {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": reason, "detail": resp})
		return
	}
	s.logBuf.Add("info", "edid", "首次启动真实显示器 1:1 EDID 已写入 HDMI IN 并通过字节回读校验")
	if s.edidMgr != nil {
		if st, serr := s.edidMgr.Status(); serr == nil {
			resp["state"] = st
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleEdidApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if s.edidMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "EDID 管理器未初始化"})
		return
	}
	cfg := s.cfgStore.Get()
	if !cfg.System.EdidWriteEnabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "system.edid_write_enabled 当前为关闭状态，已拒绝手动覆盖写入 HDMI IN EDID（首次启动请使用首次采集入口或在配置中显式开启写入）",
		})
		return
	}
	var body struct {
		CandidateID string `json:"candidate_id"`
		SHA256      string `json:"sha256"`
		Connector   string `json:"connector"`
		Mode        string `json:"mode"`
		ByteLength  int    `json:"byte_length"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
	}
	cid := strings.TrimSpace(body.CandidateID)
	sha := strings.ToLower(strings.TrimSpace(body.SHA256))
	conn := strings.TrimSpace(body.Connector)
	mode := strings.TrimSpace(body.Mode)
	if cid == "" || sha == "" {
		// 先确认视觉服务是否在线：离线保持 503（严禁回退直接写设备），在线则强制要求携带预览确认的候选编号与摘要（T02）
		if _, visOk := s.queryVisionStatus(cfg); !visOk {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"ok":    false,
				"error": "aiyolo-vision 服务离线或 IPC 通信失败（已禁止控制服务直接写设备）",
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": "写入候选 EDID 必须携带预览确认的 candidate_id 与 64 位 sha256 摘要（防止多会话误写不同屏幕）",
		})
		return
	}
	if !reCandID.MatchString(cid) || !reSHA256.MatchString(sha) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": "candidate_id 或 sha256 格式非法",
		})
		return
	}
	if conn != "" && !hardware.ValidateConnector(conn) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "非法 HDMI OUT 连接器名称"})
		return
	}
	if mode != "" && mode != "exact" && mode != "safe_clamp" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "mode 仅支持 exact 或 safe_clamp"})
		return
	}
	if body.ByteLength != 0 && (body.ByteLength < 128 || body.ByteLength > 512 || body.ByteLength%128 != 0) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "byte_length 必须为 128 的倍数"})
		return
	}
	connTok := conn
	if connTok == "" {
		connTok = "-"
	}
	modeTok := mode
	if modeTok == "" {
		modeTok = "-"
	}
	cmd := fmt.Sprintf("EDID_APPLY %s %s %s %s %d", cid, sha, connTok, modeTok, body.ByteLength)

	// E06/T02: 严禁 IPC 失败后回退到控制进程直接写设备，必须唯一经由 aiyolo-vision 串行执行并复核指定候选
	resp, code, err := s.runVisionEdidJob(cmd, "EDID_APPLY")
	if err != nil {
		s.logBuf.Add("warn", "edid", fmt.Sprintf("写入 HDMI IN EDID 失败: %v", err))
		writeJSON(w, code, map[string]any{"ok": false, "error": err.Error(), "detail": resp})
		return
	}
	if verified, reason := verifyEdidApplyProof(resp, config.RequireFirstBootEnabled(cfg), sha, body.ByteLength); !verified {
		s.logBuf.Add("warn", "edid", fmt.Sprintf("写入 HDMI IN EDID 未通过核验: %s", reason))
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": reason, "detail": resp})
		return
	}
	s.logBuf.Add("warn", "edid", fmt.Sprintf("已通过 aiyolo-vision 写入候选 %s 并通过回读核验", cid))
	if st, serr := s.edidMgr.Status(); serr == nil {
		resp["state"] = st
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleEdidRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if s.edidMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "EDID 管理器未初始化"})
		return
	}
	// E05/E06/T06: 唯一经由 aiyolo-vision 串行恢复有效原厂备份并单独验证原厂恢复凭证
	resp, code, err := s.runVisionEdidJob("EDID_RESTORE", "EDID_RESTORE")
	if err != nil {
		s.logBuf.Add("warn", "edid", fmt.Sprintf("恢复默认 HDMI IN EDID 失败: %v", err))
		writeJSON(w, code, map[string]any{"ok": false, "error": err.Error(), "detail": resp})
		return
	}
	if verified, reason := verifyEdidRestoreProof(resp); !verified {
		s.logBuf.Add("warn", "edid", fmt.Sprintf("恢复默认 HDMI IN EDID 未通过回读核验: %s", reason))
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": reason, "detail": resp})
		return
	}
	s.logBuf.Add("info", "edid", "已通过 aiyolo-vision 恢复 HDMI IN 原厂默认 EDID 并通过回读核验（已暂停自动重绑）")
	if st, serr := s.edidMgr.Status(); serr == nil {
		resp["state"] = st
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLogs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"entries": s.logBuf.List()})
}

func (s *Server) handleSystemSelfCheck(w http.ResponseWriter, _ *http.Request) {
	cfg := s.cfgStore.Get()
	visSt, visOk := s.queryVisionStatus(cfg)
	mtkSt, mtkOk := s.queryMtkmboxStatus(cfg)
	writeJSON(w, http.StatusOK, sysinfo.RunSelfCheck(s.otaPubKeyHex, sysinfo.ExternalProbe{
		VisionOnline:  visOk,
		VisionStatus:  visSt,
		MtkmboxOnline: mtkOk,
		MtkmboxStatus: mtkSt,
	}))
}

func (s *Server) handleSystemPower(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Action  string `json:"action"`
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if body.Action != "reboot" || body.Confirm != "REBOOT" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "需要显式确认参数 action=reboot 且 confirm=REBOOT"})
		return
	}
	s.logBuf.Add("warn", "system", "收到管理员软重启指令，1 秒后重启开发板")
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "message": "开发板将在 1 秒后安全重启，约 20–30 秒后可重新访问当前控制台地址"})
	go func() {
		time.Sleep(1 * time.Second)
		_ = exec.Command("systemctl", "reboot").Run()
	}()
}

func (s *Server) buildSafeDiagnostics() map[string]any {
	cfg := s.cfgStore.Get()
	otaSt := s.otaMgr.Status()
	visSt, _ := s.queryVisionStatus(cfg)
	mtkSt, _ := s.queryMtkmboxStatus(cfg)
	roiSummary := fmt.Sprintf("%s(%.2f,%.2f,%.2f,%.2f)", cfg.Detection.Roi.Mode, cfg.Detection.Roi.X, cfg.Detection.Roi.Y, cfg.Detection.Roi.Width, cfg.Detection.Roi.Height)
	if cfg.Detection.Roi.Mode == "center_px" {
		roiSummary = fmt.Sprintf("center_px(%dx%d)", cfg.Detection.Roi.PixelWidth, cfg.Detection.Roi.PixelHeight)
	}
	diag := map[string]any{
		"app_version":          otaSt.CurrentVersion,
		"config_version":       cfg.ConfigVersion,
		"log_level":            cfg.System.LogLevel,
		"uptime_sec":           int(time.Since(s.startTime).Seconds()),
		"active_model_id":      cfg.Detection.ActiveModelID,
		"confidence_threshold": cfg.Detection.ConfidenceThreshold,
		"nms_iou_threshold":    cfg.Detection.NmsIouThreshold,
		"inference_mode":       cfg.Vision.InferenceMode,
		"worker_threads":       cfg.Vision.WorkerThreads,
		"roi_summary":          roiSummary,
		"hdmi_locked":          visSt["signal_locked"],
		"hdmi_timing":          visSt["input_timing"],
		"pixel_format":         visSt["pixel_format"],
		"preprocess_path":      visSt["preprocess_path"],
		"fps_summary":          fmt.Sprintf("%v / %v / %v", visSt["capture_fps"], visSt["infer_fps"], visSt["preview_fps"]),
		"dropped_summary":      fmt.Sprintf("%v / %v / %v", visSt["driver_dropped_frames"], visSt["infer_skipped_frames"], visSt["preview_dropped_frames"]),
		"vision_last_error":    visSt["last_error"],
		"mtkmbox_protocol":     cfg.Mtkmbox.Protocol,
		"mtkmbox_baud_rate":    cfg.Mtkmbox.BaudRate,
		"mtkmbox_last_error":   mtkSt["last_error"],
		"simulated":            false,
	}
	if m, ok := s.resolveConfirmedActiveManifest(cfg); ok {
		diag["active_model_arch"] = m.Arch
		diag["active_model_sha256"] = m.SHA256
		diag["active_model_manifest_sha256"] = m.ManifestSHA256
		diag["model_input"] = fmt.Sprintf("%dx%d %s %s", m.Input.Width, m.Input.Height, m.Input.ColorOrder, m.Input.Dtype)
		diag["model_quant"] = m.Quantization.Mode
		diag["model_layout"] = m.OutputLayout
		diag["model_decoder"] = m.DecoderVersion
		diag["model_classes_count"] = len(m.Classes)
	}
	return diag
}

func formatCopyableDiagText(diag map[string]any, recentLogs []logs.Entry) string {
	var b strings.Builder
	b.WriteString("=== Mt血手算力盒子系统 脱敏诊断与调试日志 ===\n")
	b.WriteString(fmt.Sprintf("版本: v%v | 配置: v%v | 日志级别: %v | 运行: %vs\n",
		diag["app_version"], diag["config_version"], diag["log_level"], diag["uptime_sec"]))
	b.WriteString(fmt.Sprintf("模型: %v (%v / %v / %v / %v)\n",
		diag["active_model_id"], diag["active_model_arch"], diag["model_input"], diag["model_quant"], diag["model_layout"]))
	b.WriteString(fmt.Sprintf("参数: conf=%v | iou=%v | ROI=%v | NPU=%v(%v线程)\n",
		diag["confidence_threshold"], diag["nms_iou_threshold"], diag["roi_summary"], diag["inference_mode"], diag["worker_threads"]))
	b.WriteString(fmt.Sprintf("采集: locked=%v | %v | %v | FPS=%v | 丢帧=%v\n",
		diag["hdmi_locked"], diag["hdmi_timing"], diag["pixel_format"], diag["fps_summary"], diag["dropped_summary"]))
	b.WriteString(fmt.Sprintf("串口: %v @%v | 视觉错误=%v | 串口错误=%v\n",
		diag["mtkmbox_protocol"], diag["mtkmbox_baud_rate"], diag["vision_last_error"], diag["mtkmbox_last_error"]))
	b.WriteString(fmt.Sprintf("--- 最近 %d 条脱敏日志 ---\n", len(recentLogs)))
	for _, lg := range recentLogs {
		b.WriteString(fmt.Sprintf("[%s] [%s] [%s] %s\n", lg.Timestamp, lg.Level, lg.Source, lg.Message))
	}
	b.WriteString("=== END ===")
	return b.String()
}

func (s *Server) handleFeedback(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		all, inboxCnt, quarCnt := s.fbStore.List()
		writeJSON(w, http.StatusOK, map[string]any{
			"simulated":           false,
			"reports":             all,
			"email_preview":       true,
			"inbox_count":         inboxCnt,
			"quarantined_count":   quarCnt,
			"diagnostics_preview": s.buildSafeDiagnostics(),
			"recent_logs_count":   len(s.logBuf.List()),
		})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的反馈 JSON 格式"})
			return
		}
		report, code, err := s.fbStore.Submit(payload, s.buildSafeDiagnostics(), s.logBuf.List())
		if err != nil {
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		quar, _ := report["quarantined"].(bool)
		rid, _ := report["report_id"].(string)
		if quar {
			s.logBuf.Add("warn", "feedback", fmt.Sprintf("反馈工单 %s 命中高危规则已去活并转入隔离区", rid))
		} else {
			s.logBuf.Add("info", "feedback", fmt.Sprintf("已登记安全清洗反馈工单: %s", rid))
		}
		writeJSON(w, code, map[string]any{"ok": true, "report": report})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) handleFeedbackExportAISafe(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.fbStore.ExportAISafe())
}

func (s *Server) handleFeedbackDiagBundle(w http.ResponseWriter, _ *http.Request) {
	diag := s.buildSafeDiagnostics()
	entries := s.logBuf.List()
	if len(entries) > 20 {
		entries = entries[len(entries)-20:]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"simulated":     false,
		"diagnostics":   diag,
		"recent_logs":   entries,
		"copyable_text": formatCopyableDiagText(diag, entries),
	})
}

func (s *Server) handleDebugCapStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.debugCapMgr.Status())
}

func (s *Server) handleDebugCapStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{
		"error": "板端实时抓拍需接入 HDMI IN 画面编码通道（历史已落盘诊断会话可直接查看与下载）",
	})
}

func (s *Server) handleDebugCapStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, s.debugCapMgr.Status())
}

func (s *Server) handleDebugCapFrame(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p, err := s.debugCapMgr.ResolveFramePath(q.Get("session_id"), q.Get("file"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, p)
}

func (s *Server) handleDebugCapDownload(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("session_id")
	p, err := s.debugCapMgr.ResolveZipPath(sid)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"aiyolo-debug-%s.zip\"", sid))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, p)
}

func (s *Server) handleDebugCapDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if err := s.debugCapMgr.DeleteSession(body.SessionID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleOtaStatus(w http.ResponseWriter, _ *http.Request) {
	st := s.otaMgr.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"simulated":       st.Simulated,
		"current_version": st.CurrentVersion,
		"running":         st.Running,
		"status":          st.Status,
		"progress":        st.Progress,
		"stage":           st.Stage,
		"message":         st.Message,
		"last_checked_at": st.LastCheckedAt,
		"etag":            st.ETag,
		"plan":            st.Plan,
		"snapshots":       st.Snapshots,
		"logs":            st.Logs,
		"pubkey_enabled":  s.otaPubKeyHex != "",
	})
}

func (s *Server) handleOtaCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		ManifestURL string `json:"manifest_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	urlStr := strings.TrimSpace(body.ManifestURL)
	if urlStr == "" {
		if cfg := s.cfgStore.Get(); cfg.Ota != nil {
			urlStr = cfg.Ota.ManifestURL
		}
	}
	st, code, err := s.otaMgr.Check(urlStr)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error(), "state": st})
		return
	}
	writeJSON(w, code, st)
}

func (s *Server) handleOtaApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		ManifestURL string `json:"manifest_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	urlStr := strings.TrimSpace(body.ManifestURL)
	if urlStr == "" {
		if cfg := s.cfgStore.Get(); cfg.Ota != nil {
			urlStr = cfg.Ota.ManifestURL
		}
	}
	st, code, err := s.otaMgr.Apply(urlStr)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error(), "state": st})
		return
	}
	writeJSON(w, code, st)
}

func (s *Server) handleOtaRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var body struct {
		Snapshot string `json:"snapshot"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	st, code, err := s.otaMgr.Rollback(body.Snapshot)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error(), "state": st})
		return
	}
	writeJSON(w, code, st)
}

func readOptionalPubKey(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/sdk/capabilities", sdkCapabilities)
	mux.HandleFunc("/api/v1/plugins", s.requireAuthMiddleware(s.handlePlugins))
	mux.HandleFunc("/api/v1/test/car", s.requireAuthMiddleware(s.handleCarTest))
	mux.HandleFunc("/api/v1/automation", s.requireAuthMiddleware(s.handleAutomation))
	mux.HandleFunc("/api/v1/automation/image/", s.requireAuthMiddleware(s.handleDecisionImage))
	mux.HandleFunc("/api/v1/automation/agent", s.handleAutomation)
	mux.HandleFunc("/api/v1/ssh", s.requireAuthMiddleware(s.handleSSH))
	mux.HandleFunc("/api/v1/ssh/offer", s.handleSSHOffer)
	mux.HandleFunc("/api/v1/auth/status", s.handleAuthStatus)
	mux.HandleFunc("/api/v1/auth/pair", s.beginPair)
	mux.HandleFunc("/api/v1/auth/setup", s.handleSetup)
	mux.HandleFunc("/api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("/api/v1/auth/change-password", s.requireAuthMiddleware(s.handleChangePassword))
	mux.HandleFunc("/api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("/api/v1/status", s.requireAuthMiddleware(s.handleStatus))
	mux.HandleFunc("/api/v1/detections/latest", s.requireAuthMiddleware(s.handleDetectionsLatest))
	mux.HandleFunc("/api/v1/mtkmbox/curve", s.requireAuthMiddleware(s.handlePersonalCurve))
	mux.HandleFunc("/api/v1/mtkmbox/buttons/stream", s.requireAuthMiddleware(s.handleButtonStream))
	mux.HandleFunc("/api/v1/detections/stream", s.requireAuthMiddleware(s.handleDetectionsStream))
	mux.HandleFunc("/api/v1/preview.mjpg", s.requireAuthMiddleware(s.handlePreviewMjpeg))
	mux.HandleFunc("/api/v1/services/vision", s.requireAuthMiddleware(s.handleServiceControl("aiyolo-vision")))
	mux.HandleFunc("/api/v1/services/mtkmbox", s.requireAuthMiddleware(s.handleServiceControl("aiyolo-mtkmbox")))
	mux.HandleFunc("/api/v1/tracker/lock", s.requireAuthMiddleware(s.handleTrackerLock))
	mux.HandleFunc("/api/v1/config", s.requireAuthMiddleware(s.handleConfig))
	mux.HandleFunc("/api/v1/hardware/hdmi/loopout", s.requireAuthMiddleware(s.handleHDMILoopout))
	mux.HandleFunc("/api/v1/config/rollback", s.requireAuthMiddleware(s.handleConfigRollback))
	mux.HandleFunc("/api/v1/models", s.requireAuthMiddleware(s.handleModels))
	mux.HandleFunc("/api/v1/models/validate", s.requireAuthMiddleware(s.handleModelsValidate))
	mux.HandleFunc("/api/v1/models/upload", s.requireAuthMiddleware(s.handleModelsUpload))
	mux.HandleFunc("/api/v1/models/inspect", s.requireAuthMiddleware(s.handleModelsInspect))
	mux.HandleFunc("/api/v1/models/convert-upload", s.requireAuthMiddleware(s.handleModelsConvertUpload))
	mux.HandleFunc("/api/v1/models/official-yolov8n", s.requireAuthMiddleware(s.handleOfficialYOLOv8n))
	mux.HandleFunc("/api/v1/models/calibration-upload", s.requireAuthMiddleware(s.handleCalibrationUpload))
	mux.HandleFunc("/api/v1/models/test-image", s.requireAuthMiddleware(s.handleTestImage))
	mux.HandleFunc("/api/v1/models/jobs", s.requireAuthMiddleware(s.handleModelsJobs))
	mux.HandleFunc("/api/v1/models/switch", s.requireAuthMiddleware(s.handleModelsSwitch))
	mux.HandleFunc("/api/v1/models/delete", s.requireAuthMiddleware(s.handleModelsDelete))
	mux.HandleFunc("/api/v1/network/apply", s.requireAuthMiddleware(s.handleNetworkApply))
	mux.HandleFunc("/api/v1/network/confirm", s.requireAuthMiddleware(s.handleNetworkConfirm))
	mux.HandleFunc("/api/v1/network/status", s.requireAuthMiddleware(s.handleNetworkStatus))
	mux.HandleFunc("/api/v1/network/wifi/status", s.requireAuthMiddleware(s.handleWifiStatus))
	mux.HandleFunc("/api/v1/network/wifi/scan", s.requireAuthMiddleware(s.handleWifiScan))
	mux.HandleFunc("/api/v1/network/wifi/connect", s.requireAuthMiddleware(s.handleWifiConnect))
	mux.HandleFunc("/api/v1/network/wifi/forget", s.requireAuthMiddleware(s.handleWifiForget))
	mux.HandleFunc("/api/v1/hardware/diagnostics", s.requireAuthMiddleware(s.handleHardware))
	mux.HandleFunc("/api/v1/hardware/edid/status", s.requireAuthMiddleware(s.handleEdidStatus))
	mux.HandleFunc("/api/v1/hardware/edid/provision", s.requireAuthMiddleware(s.handleEdidProvision))
	mux.HandleFunc("/api/v1/hardware/edid/capture", s.requireAuthMiddleware(s.handleEdidCapture))
	mux.HandleFunc("/api/v1/hardware/edid/apply", s.requireAuthMiddleware(s.handleEdidApply))
	mux.HandleFunc("/api/v1/hardware/edid/restore", s.requireAuthMiddleware(s.handleEdidRestore))
	mux.HandleFunc("/api/v1/logs", s.requireAuthMiddleware(s.handleLogs))
	mux.HandleFunc("/api/v1/system/selfcheck", s.requireAuthMiddleware(s.handleSystemSelfCheck))
	mux.HandleFunc("/api/v1/system/power", s.requireAuthMiddleware(s.handleSystemPower))
	mux.HandleFunc("/api/v1/notice", s.requireAuthMiddleware(s.noticeHandler()))
	mux.HandleFunc("/api/v1/ota/status", s.requireAuthMiddleware(s.handleOtaStatus))
	mux.HandleFunc("/api/v1/ota/check", s.requireAuthMiddleware(s.handleOtaCheck))
	mux.HandleFunc("/api/v1/ota/apply", s.requireAuthMiddleware(s.handleOtaApply))
	mux.HandleFunc("/api/v1/ota/rollback", s.requireAuthMiddleware(s.handleOtaRollback))
	mux.HandleFunc("/api/v1/feedback", s.requireAuthMiddleware(s.handleFeedback))
	mux.HandleFunc("/api/v1/feedback/email-preview", s.requireAuthMiddleware(s.handleFeedbackEmailPreview))
	mux.HandleFunc("/api/v1/feedback/export-ai-safe", s.requireAuthMiddleware(s.handleFeedbackExportAISafe))
	mux.HandleFunc("/api/v1/feedback/diagnostic-bundle", s.requireAuthMiddleware(s.handleFeedbackDiagBundle))
	mux.HandleFunc("/api/v1/debug-capture/status", s.requireAuthMiddleware(s.handleDebugCapStatus))
	mux.HandleFunc("/api/v1/debug-capture/start", s.requireAuthMiddleware(s.handleDebugCapStart))
	mux.HandleFunc("/api/v1/debug-capture/stop", s.requireAuthMiddleware(s.handleDebugCapStop))
	mux.HandleFunc("/api/v1/debug-capture/frame", s.requireAuthMiddleware(s.handleDebugCapFrame))
	mux.HandleFunc("/api/v1/debug-capture/download", s.requireAuthMiddleware(s.handleDebugCapDownload))
	mux.HandleFunc("/api/v1/debug-capture/delete", s.requireAuthMiddleware(s.handleDebugCapDelete))

	if s.staticDir != "" {
		if info, err := os.Stat(s.staticDir); err == nil && info.IsDir() {
			fs := http.FileServer(http.Dir(s.staticDir))
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/api/") {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
					return
				}
				clean := filepath.Clean(r.URL.Path)
				target := filepath.Join(s.staticDir, clean)
				if st, err := os.Stat(target); err == nil && !st.IsDir() {
					fs.ServeHTTP(w, r)
					return
				}
				http.ServeFile(w, r, filepath.Join(s.staticDir, "index.html"))
			})
		}
	}
	return mux
}

func main() {
	listen := flag.String("listen", "0.0.0.0:80", "Primary HTTP bind address")
	altListen := flag.String("alt-listen", "0.0.0.0:8080", "Optional secondary HTTP bind address (empty to disable)")
	cfgPath := flag.String("config", "/var/lib/aiyolo/config.json", "Runtime config JSON path")
	credPath := flag.String("cred", "/var/lib/aiyolo/admin.cred.json", "Admin credential JSON path")
	modelsDir := flag.String("models", "/var/lib/aiyolo/models", "RKNN models storage dir")
	calDir := flag.String("calibration-dir", "/var/lib/aiyolo/calibration", "INT8 calibration images dir")
	staticDir := flag.String("static", "/opt/aiyolo/web/dist", "Static built Vue 3 dist dir")
	visionSock := flag.String("vision-sock", "/run/aiyolo-vision/vision.sock", "aiyolo-vision Unix Domain Socket path")
	mtkmboxSock := flag.String("mtkmbox-sock", "/run/aiyolo-mtkmbox/mtkmbox.sock", "aiyolo-mtkmbox Unix Domain Socket path")
	pythonBin := flag.String("python", "python3", "Python binary for board helpers")
	convScript := flag.String("converter-script", "/opt/aiyolo/scripts/board/convert_model.py", "Board model conversion script path")
	installDir := flag.String("install-dir", "/opt/aiyolo", "Installed MtBox root directory for incremental OTA")
	otaScript := flag.String("ota-script", "/opt/aiyolo/scripts/board/ota_updater.py", "Board incremental OTA updater script")
	otaBackupDir := flag.String("ota-backup-dir", "/var/backups/aiyolo-releases", "OTA backup snapshots directory")
	otaPubKeyFile := flag.String("ota-pubkey-file", "/etc/aiyolo/ota_pubkey.hex", "Root-owned read-only Ed25519 hex public key file for OTA manifest verification")
	netScript := flag.String("net-script", "/opt/aiyolo/scripts/board/network_manager.py", "Board Wi-Fi & fixed URL helper script")
	feedbackDir := flag.String("feedback-dir", "/var/lib/aiyolo/feedback", "Security-isolated feedback storage dir")
	feedbackScript := flag.String("feedback-script", "/opt/aiyolo/scripts/board/feedback_sanitizer.py", "Feedback security sanitizer script")
	debugCapDir := flag.String("debug-capture-dir", "/var/lib/aiyolo/debug_captures", "On-demand debug capture sessions dir")
	edidDir := flag.String("edid-dir", "/var/lib/aiyolo/edid", "HDMI OUT -> HDMI IN safe EDID backups & clamped output dir")
	edidScript := flag.String("edid-script", "/opt/aiyolo/scripts/board/edid_cloner.py", "Board HDMI EDID capture/clamp/apply helper script")
	requireAuthFlag := flag.Bool("require-auth", true, "Require admin login for all endpoints including read-only views")
	protectWritesFlag := flag.Bool("protect-writes", true, "Require admin login for all mutating/management operations")
	physicalSetupFlag := flag.Bool("physical-setup", true, "Require physical mouse confirmation for first administrator")
	flag.Parse()
	if *physicalSetupFlag && !*requireAuthFlag {
		log.Fatal("physical setup requires authenticated access")
	}

	store, err := config.NewStore(*cfgPath)
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	authMgr, err := auth.NewManager(*credPath)
	if err != nil {
		log.Fatalf("init auth failed: %v", err)
	}
	modelStore, err := models.NewStore(*modelsDir)
	if err != nil {
		log.Fatalf("init model store failed: %v", err)
	}
	logBuf := logs.NewRingBuffer(500)
	logBuf.SetLevel(store.Get().System.LogLevel)
	pubKeyHex := readOptionalPubKey(*otaPubKeyFile)

	converter := models.NewConverter(modelStore, *pythonBin, *convScript, logBuf.Add)
	autoCalibCacheDir := filepath.Join(*calDir, ".auto_hdmi_cache")
	copyCachedCalib := func(dstDir string, maxFrames int) int {
		entries, err := os.ReadDir(autoCalibCacheDir)
		if err != nil {
			return 0
		}
		copied := 0
		for _, e := range entries {
			if e.IsDir() || copied >= maxFrames {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext != ".jpg" && ext != ".jpeg" && ext != ".png" {
				continue
			}
			raw, rerr := os.ReadFile(filepath.Join(autoCalibCacheDir, e.Name()))
			if rerr == nil && len(raw) > 100 {
				if os.WriteFile(filepath.Join(dstDir, e.Name()), raw, 0o640) == nil {
					copied++
				}
			}
		}
		return copied
	}
	converter.SetAutoCalibProvider(func(dstDir string, maxFrames int) (int, string, error) {
		if maxFrames < 1 {
			maxFrames = 8
		}
		saved := 0
		var lastFID uint64
		var lastErr error
		for attempt := 0; attempt < maxFrames*3 && saved < maxFrames; attempt++ {
			cmd := fmt.Sprintf("PREVIEW_JPEG 92 %d", lastFID)
			resp, qerr := ipc.QueryJSON(*visionSock, cmd, 700*time.Millisecond)
			if qerr != nil {
				lastErr = fmt.Errorf("视觉服务未运行: %w", qerr)
				break
			}
			if dis, _ := resp["preview_disabled"].(bool); dis {
				lastErr = errors.New("预览通道已关闭")
				break
			}
			if unsup, _ := resp["unsupported"].(bool); unsup || resp["error"] != nil {
				snap, serr := ipc.QueryJSON(*visionSock, "PREVIEW_SNAPSHOT", 700*time.Millisecond)
				if serr != nil {
					lastErr = serr
					break
				}
				if has, _ := snap["has_frame"].(bool); has {
					if jpg, jerr := encodeBoundPreviewJpeg(snap, 640, 640, 92); jerr == nil && len(jpg) > 2 {
						p := filepath.Join(dstDir, fmt.Sprintf("hdmi_cal_%02d.jpg", saved))
						if os.WriteFile(p, jpg, 0o640) == nil {
							saved++
						}
					}
				}
				time.Sleep(80 * time.Millisecond)
				continue
			}
			if locked, _ := resp["locked"].(bool); !locked {
				lastErr = errors.New("HDMI IN 未锁定信号")
				break
			}
			if unch, _ := resp["unchanged"].(bool); unch {
				time.Sleep(45 * time.Millisecond)
				continue
			}
			if fid, ok := resp["frame_id"].(float64); ok && fid > 0 {
				lastFID = uint64(fid)
			}
			if has, _ := resp["has_frame"].(bool); has {
				if b64, _ := resp["jpeg_b64"].(string); b64 != "" {
					if raw, derr := base64.StdEncoding.DecodeString(b64); derr == nil && len(raw) > 2 {
						p := filepath.Join(dstDir, fmt.Sprintf("hdmi_cal_%02d.jpg", saved))
						if os.WriteFile(p, raw, 0o640) == nil {
							saved++
						}
					}
				}
			}
			time.Sleep(55 * time.Millisecond)
		}
		if saved > 0 {
			// 更新本地真实 HDMI 校准帧缓存，方便后续即使手动停止视觉服务也能离线复用真实场景校准帧
			_ = os.RemoveAll(autoCalibCacheDir)
			if os.MkdirAll(autoCalibCacheDir, 0o750) == nil {
				for i := 0; i < saved; i++ {
					name := fmt.Sprintf("hdmi_cal_%02d.jpg", i)
					if raw, rerr := os.ReadFile(filepath.Join(dstDir, name)); rerr == nil {
						_ = os.WriteFile(filepath.Join(autoCalibCacheDir, name), raw, 0o640)
					}
				}
			}
			return saved, fmt.Sprintf("已自动采集 %d 帧 HDMI IN 实时画面作为 INT8 校准集并刷新本地缓存", saved), nil
		}
		// 视觉服务已停止或预览关闭时，回退复用最近一次缓存的真实 HDMI 场景校准帧
		if cached := copyCachedCalib(dstDir, maxFrames); cached > 0 {
			return cached, fmt.Sprintf("当前未实时抓帧（%v），已自动复用最近缓存的 %d 帧真实 HDMI 场景画面进行 INT8 量化校准", lastErr, cached), nil
		}
		if lastErr == nil {
			lastErr = errors.New("未能抓取到有效 HDMI IN 画面")
		}
		return 0, "", lastErr
	})
	converter.SetPauseInferenceHook(func() (func(), bool) {
		st, err := ipc.QueryJSON(*visionSock, "STATUS", 600*time.Millisecond)
		if err != nil {
			return nil, false
		}
		detOn, _ := st["detection_enabled"].(bool)
		if !detOn {
			return nil, false
		}
		if _, err := ipc.QueryJSON(*visionSock, "PAUSE", 1200*time.Millisecond); err != nil {
			return nil, false
		}
		logBuf.Add("info", "models", "模型转换开始：已自动暂停实时 NPU 推理以释放算力与内存")
		return func() {
			_, _ = ipc.QueryJSON(*visionSock, "RESUME", 1200*time.Millisecond)
			logBuf.Add("info", "models", "模型转换结束：已自动恢复实时 NPU 推理")
		}, true
	})
	otaMgr := ota.NewManager(*pythonBin, *otaScript, *installDir, *otaBackupDir, pubKeyHex, logBuf.Add)
	wifiMgr := network.NewWifiManager(*pythonBin, *netScript)
	fbStore, err := feedback.NewStore(*feedbackDir, *pythonBin, *feedbackScript)
	if err != nil {
		log.Fatalf("init feedback store failed: %v", err)
	}
	debugCapMgr, err := debugcap.NewManager(*debugCapDir)
	if err != nil {
		log.Fatalf("init debug capture manager failed: %v", err)
	}
	edidMgr, err := hardware.NewEdidManager(*pythonBin, *edidScript, *edidDir)
	if err != nil {
		log.Fatalf("init edid manager failed: %v", err)
	}
	var srv *Server
	netGuard := network.NewRollbackGuardWithTx(func(txID string) {
		if srv != nil {
			srv.runNetworkRollbackTx(txID)
		}
	})
	logBuf.Add("info", "control", "aiyolo-ctl 管理服务启动（无网络鼠标注入接口）")

	srv = &Server{
		cfgStore:       store,
		authMgr:        authMgr,
		modelStore:     modelStore,
		converter:      converter,
		otaMgr:         otaMgr,
		netGuard:       netGuard,
		wifiMgr:        wifiMgr,
		fbStore:        fbStore,
		debugCapMgr:    debugCapMgr,
		edidMgr:        edidMgr,
		logBuf:         logBuf,
		staticDir:      *staticDir,
		visionSock:     *visionSock,
		mtkmboxSock:    *mtkmboxSock,
		calibrationDir: *calDir,
		otaPubKeyHex:   pubKeyHex,
		requireAuth:    *requireAuthFlag,
		physicalSetup:  *physicalSetupFlag,
		protectWrites:  *protectWritesFlag,
		startTime:      time.Now(),
	}

	_ = srv.reconcileActiveModelOnStartup()
	srv.auto = newAutomation(filepath.Join(filepath.Dir(*cfgPath), "automation.json"))
	srv.auto.startup(srv)
	go srv.auto.run(srv)
	mux := srv.routes()

	if *altListen != "" && *altListen != *listen {
		altSrv := &http.Server{
			Addr:              *altListen,
			Handler:           mux,
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			log.Printf("aiyolo-ctl secondary listener on %s", *altListen)
			if err := altSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("secondary listener (%s) stopped: %v", *altListen, err)
			}
		}()
	}

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("aiyolo-ctl listening on %s", *listen)
	log.Fatal(httpSrv.ListenAndServe())
}
