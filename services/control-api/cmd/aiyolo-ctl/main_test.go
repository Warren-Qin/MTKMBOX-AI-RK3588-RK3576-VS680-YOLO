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
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aiyolo/control-api/internal/auth"
	"aiyolo/control-api/internal/config"
	"aiyolo/control-api/internal/debugcap"
	"aiyolo/control-api/internal/feedback"
	"aiyolo/control-api/internal/hardware"
	"aiyolo/control-api/internal/logs"
	"aiyolo/control-api/internal/models"
	"aiyolo/control-api/internal/network"
	"aiyolo/control-api/internal/ota"
)

func detectTestPython() string {
	for _, cand := range []string{"python3", "python"} {
		if p, err := exec.LookPath(cand); err == nil && !strings.Contains(strings.ToLower(p), "windowsapps") {
			return p
		}
	}
	return "python3"
}

func newTestServer(t *testing.T, protectWrites bool, pubKeyHex string, visionSock, mtkSock string) (*Server, *http.ServeMux) {
	t.Helper()
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.json")
	defBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "deploy", "config", "default.json"))
	if err != nil {
		t.Fatalf("read default.json: %v", err)
	}
	if err := os.WriteFile(cfgFile, defBytes, 0o640); err != nil {
		t.Fatalf("write config.json: %v", err)
	}
	store, err := config.NewStore(cfgFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	authMgr, err := auth.NewManager(filepath.Join(dir, "admin.cred.json"))
	if err != nil {
		t.Fatalf("auth.NewManager: %v", err)
	}
	modelStore, err := models.NewStore(filepath.Join(dir, "models"))
	if err != nil {
		t.Fatalf("models.NewStore: %v", err)
	}
	logBuf := logs.NewRingBuffer(100)
	pyBin := detectTestPython()
	otaMgr := ota.NewManager(pyBin, filepath.Join(dir, "ota.py"), dir, filepath.Join(dir, "backups"), pubKeyHex, logBuf.Add)
	wifiMgr := network.NewWifiManager(pyBin, filepath.Join(dir, "net.py"))
	fbStore, err := feedback.NewStore(filepath.Join(dir, "feedback"), pyBin, filepath.Join(dir, "fb.py"))
	if err != nil {
		t.Fatalf("feedback.NewStore: %v", err)
	}
	debugCapMgr, err := debugcap.NewManager(filepath.Join(dir, "debugcap"))
	if err != nil {
		t.Fatalf("debugcap.NewManager: %v", err)
	}
	edidMgr, err := hardware.NewEdidManager(pyBin, filepath.Join("..", "..", "..", "..", "scripts", "board", "edid_cloner.py"), filepath.Join(dir, "edid"))
	if err != nil {
		t.Fatalf("hardware.NewEdidManager: %v", err)
	}
	var srv *Server
	netGuard := network.NewRollbackGuardWithTx(func(txID string) {
		if srv != nil {
			srv.runNetworkRollbackTx(txID)
		}
	})
	srv = &Server{
		cfgStore:       store,
		authMgr:        authMgr,
		modelStore:     modelStore,
		converter:      models.NewConverter(modelStore, "python3", filepath.Join(dir, "conv.py"), logBuf.Add),
		otaMgr:         otaMgr,
		netGuard:       netGuard,
		wifiMgr:        wifiMgr,
		fbStore:        fbStore,
		debugCapMgr:    debugCapMgr,
		edidMgr:        edidMgr,
		logBuf:         logBuf,
		visionSock:     visionSock,
		mtkmboxSock:    mtkSock,
		calibrationDir: filepath.Join(dir, "cal"),
		otaPubKeyHex:   pubKeyHex,
		requireAuth:    false,
		protectWrites:  protectWrites,
		startTime:      time.Now(),
	}
	t.Cleanup(srv.Close)
	return srv, srv.routes()
}

func startMockUnixIPC(t *testing.T, handler func(cmd string) map[string]any) (string, func()) {
	t.Helper()
	// 使用短临时路径避免 Windows AF_UNIX 108 字节上限导致 bind: invalid argument
	shortDir, err := os.MkdirTemp("", "aiy-")
	if err != nil {
		t.Fatalf("mkdir short temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortDir) })
	sockPath := filepath.Join(shortDir, "m.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix %s: %v", sockPath, err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				line, err := r.ReadString('\n')
				if err != nil && len(line) == 0 {
					return
				}
				resp := handler(strings.TrimSpace(line))
				b, _ := json.Marshal(resp)
				_, _ = c.Write(append(b, '\n'))
			}(conn)
		}
	}()
	return sockPath, func() {
		_ = ln.Close()
		<-done
	}
}

func TestWriteProtectionAndUnsignedOtaBlocked_R08(t *testing.T) {
	srv, mux := newTestServer(t, true, "", "", "")

	// 1. 只读 GET 在 protectWrites=true, requireAuth=false 时应直接放行
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/status expected 200, got %d", rec.Code)
	}

	// 2. 未登录写操作必须 401 拒绝
	cfgBytes, _ := json.Marshal(srv.cfgStore.Get())
	reqPut := httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(cfgBytes))
	recPut := httptest.NewRecorder()
	mux.ServeHTTP(recPut, reqPut)
	if recPut.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated PUT /api/v1/config expected 401, got %d", recPut.Code)
	}

	reqPower := httptest.NewRequest(http.MethodPost, "/api/v1/system/power", strings.NewReader(`{"action":"reboot","confirm":"REBOOT"}`))
	recPower := httptest.NewRecorder()
	mux.ServeHTTP(recPower, reqPower)
	if recPower.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST /api/v1/system/power expected 401, got %d", recPower.Code)
	}

	// 3. 初始化管理员并登录后，配置保存放行；但未配置 OTA 公钥时远程 OTA Apply 必须 403 拒绝
	recSetup := httptest.NewRecorder()
	mux.ServeHTTP(recSetup, httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", strings.NewReader(`{"password":"strong-pass-123"}`)))
	if recSetup.Code != http.StatusOK {
		t.Fatalf("setup expected 200, got %d: %s", recSetup.Code, recSetup.Body.String())
	}
	recLogin := httptest.NewRecorder()
	mux.ServeHTTP(recLogin, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"password":"strong-pass-123"}`)))
	if recLogin.Code != http.StatusOK {
		t.Fatalf("login expected 200, got %d", recLogin.Code)
	}
	var loginResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(recLogin.Body.Bytes(), &loginResp)
	if loginResp.Token == "" {
		t.Fatalf("expected non-empty session token")
	}

	// R12 + 320px center_px 带认证保存成功
	nextCfg := srv.cfgStore.Get()
	nextCfg.Vision.NpuCoreMask = "core0_1_2"
	nextCfg.Detection.Roi = config.RoiConfig{Mode: "center_px", PixelWidth: 320, PixelHeight: 320}
	nextBytes, _ := json.Marshal(nextCfg)
	reqAuthPut := httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(nextBytes))
	reqAuthPut.Header.Set("Authorization", "Bearer "+loginResp.Token)
	recAuthPut := httptest.NewRecorder()
	mux.ServeHTTP(recAuthPut, reqAuthPut)
	if recAuthPut.Code != http.StatusOK {
		t.Fatalf("authenticated PUT /api/v1/config expected 200, got %d: %s", recAuthPut.Code, recAuthPut.Body.String())
	}

	// 未配置受信公钥 -> OTA Apply 必须 403
	reqOta := httptest.NewRequest(http.MethodPost, "/api/v1/ota/apply", strings.NewReader(`{"manifest_url":"https://example.com/update.json"}`))
	reqOta.Header.Set("Authorization", "Bearer "+loginResp.Token)
	recOta := httptest.NewRecorder()
	mux.ServeHTTP(recOta, reqOta)
	if recOta.Code != http.StatusForbidden {
		t.Fatalf("unsigned OTA apply expected 403, got %d: %s", recOta.Code, recOta.Body.String())
	}
}

func TestModelSwitchRequiresCompletePackageAndVisionConfirm_R05(t *testing.T) {
	weights := []byte("RKNN_TEST_PAYLOAD_320_INT8_BYTES")
	sum := sha256.Sum256(weights)
	shaHex := hex.EncodeToString(sum[:])

	visionReject := false
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			if visionReject {
				return map[string]any{"ok": false, "rolled_back": true, "model_loaded": false, "active_model_id": "", "error": "tensor width mismatch"}
			}
			gotMSHA := ""
			gotOpID := ""
			if len(parts) >= 4 {
				gotMSHA = parts[3]
			}
			if len(parts) >= 5 {
				gotOpID = parts[4]
			}
			return map[string]any{"ok": true, "status": "active", "model_loaded": true, "op_id": gotOpID, "active_model_id": "yolov8n-320-test", "active_model_sha256": shaHex, "active_model_manifest_sha256": gotMSHA}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", filepath.Join(t.TempDir(), "offline.sock"), "")
	origActive := srv.cfgStore.Get().Detection.ActiveModelID

	// 1. 仅登记清单无权重 -> 切换必须 400 且原配置不变
	m := models.Manifest{
		SchemaVersion:  "1.0",
		ID:             "yolov8n-320-test",
		Name:           "YOLOv8n 320 Test",
		Arch:           "yolov8",
		ModelFile:      "model.rknn",
		SHA256:         shaHex,
		TargetPlatform: "rk3588",
		Input: models.InputSpec{
			Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8",
		},
		Quantization:   models.QuantSpec{Mode: "int8"},
		OutputLayout:   "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1",
		Classes:        []string{"person"},
	}
	if _, errs := srv.modelStore.RegisterManifest(m); len(errs) > 0 {
		t.Fatalf("RegisterManifest failed: %v", errs)
	}
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"yolov8n-320-test"}`)))
	if rec1.Code != http.StatusBadRequest {
		t.Fatalf("switch without weights expected 400, got %d: %s", rec1.Code, rec1.Body.String())
	}
	if srv.cfgStore.Get().Detection.ActiveModelID != origActive {
		t.Fatalf("active_model_id changed despite missing weights")
	}

	// 2. 上传权重，验证磁盘 manifest.json 与 SHA256 完整；但 vision 离线时必须 503 且不改配置
	if _, err := srv.modelStore.SaveWeightsStream("yolov8n-320-test", bytes.NewReader(weights)); err != nil {
		t.Fatalf("SaveWeightsStream: %v", err)
	}
	if _, _, err := srv.modelStore.VerifyCompletePackage("yolov8n-320-test"); err != nil {
		t.Fatalf("VerifyCompletePackage expected ok, got: %v", err)
	}
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"yolov8n-320-test"}`)))
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("switch with offline vision expected 503, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if srv.cfgStore.Get().Detection.ActiveModelID != origActive {
		t.Fatalf("active_model_id changed while vision offline")
	}

	// 3. 接通 mock vision，先模拟张量不匹配拒绝 -> 400 + rolled_back=true + 不改配置
	srv.visionSock = vSock
	visionReject = true
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"yolov8n-320-test"}`)))
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("switch rejected by vision expected 400, got %d", rec3.Code)
	}
	if srv.cfgStore.Get().Detection.ActiveModelID != origActive {
		t.Fatalf("active_model_id changed after vision rejection")
	}

	// 4. 模拟 vision 校验试跑通过 -> 200 且配置更新为新模型
	visionReject = false
	rec4 := httptest.NewRecorder()
	mux.ServeHTTP(rec4, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"yolov8n-320-test"}`)))
	if rec4.Code != http.StatusOK {
		t.Fatalf("switch confirmed by vision expected 200, got %d: %s", rec4.Code, rec4.Body.String())
	}
	if srv.cfgStore.Get().Detection.ActiveModelID != "yolov8n-320-test" {
		t.Fatalf("expected active_model_id=yolov8n-320-test, got %s", srv.cfgStore.Get().Detection.ActiveModelID)
	}
}

func TestBoundPreviewMjpegAndSelfCheckViaIPC_R03_R16(t *testing.T) {
	// 1. 直接验证 bound RGB24 + boxes 编码成合法 JPEG
	w, h := 64, 36
	rgb := make([]byte, w*h*3)
	for i := 0; i < w*h; i++ {
		rgb[i*3] = 40
		rgb[i*3+1] = 120
		rgb[i*3+2] = 200
	}
	snap := map[string]any{
		"locked":            true,
		"has_frame":         true,
		"frame_id":          float64(77),
		"signal_generation": float64(2),
		"width":             float64(w),
		"height":            float64(h),
		"source_width":      float64(1920),
		"source_height":     float64(1080),
		"roi_px":            map[string]any{"x": float64(800), "y": float64(380), "width": float64(320), "height": float64(320)},
		"boxes": []any{
			map[string]any{"x1": float64(820), "y1": float64(400), "x2": float64(980), "y2": float64(640), "is_locked_target": true},
		},
		"rgb24_b64": base64.StdEncoding.EncodeToString(rgb),
	}
	jpg, err := encodeBoundPreviewJpeg(snap, 640, 360, 75)
	if err != nil {
		t.Fatalf("encodeBoundPreviewJpeg failed: %v", err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		t.Fatalf("decode produced jpeg failed: %v", err)
	}
	if decoded.Bounds().Dx() != w || decoded.Bounds().Dy() != h {
		t.Fatalf("expected %dx%d jpeg, got %dx%d", w, h, decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}

	// 2. 通过 mock Unix Socket 验证 GET /api/v1/preview.mjpg 与 R16 /api/v1/system/selfcheck
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "PREVIEW_SNAPSHOT" {
			return snap
		}
		return map[string]any{
			"running":         true,
			"signal_locked":   true,
			"input_timing":    "1920x1080@60",
			"preprocess_path": "rga_nv12",
			"model_loaded":    true,
			"infer_fps":       58.2,
			"hardware": map[string]any{
				"rknpu_present":     true,
				"rknpu_accessible":  true,
				"rga_present":       true,
				"rga_accessible":    true,
				"hdmirx_node_count": float64(1),
				"hdmirx_first":      "/dev/video0",
			},
		}
	})
	defer stopV()

	mSock, stopM := startMockUnixIPC(t, func(cmd string) map[string]any {
		return map[string]any{
			"running":           true,
			"enabled":           true,
			"connected":         true,
			"handshake_ok":      true,
			"port_path":         "/dev/ttyACM0",
			"detected_protocol": "makcu_ascii",
			"hardware": map[string]any{
				"ch343_count":        float64(1),
				"total_serial_count": float64(1),
				"handshake_ok":       true,
			},
		}
	})
	defer stopM()

	_, mux := newTestServer(t, false, "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", vSock, mSock)

	// 测试 /api/v1/preview.mjpg 输出真实 multipart JPEG 帧后按 Context 取消退出
	ctx, cancel := context.WithTimeout(context.Background(), 220*time.Millisecond)
	defer cancel()
	reqMjpg := httptest.NewRequest(http.MethodGet, "/api/v1/preview.mjpg", nil).WithContext(ctx)
	recMjpg := httptest.NewRecorder()
	mux.ServeHTTP(recMjpg, reqMjpg)
	if recMjpg.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/preview.mjpg expected 200, got %d: %s", recMjpg.Code, recMjpg.Body.String())
	}
	if !strings.Contains(recMjpg.Header().Get("Content-Type"), "multipart/x-mixed-replace") {
		t.Fatalf("unexpected content-type: %s", recMjpg.Header().Get("Content-Type"))
	}
	if !bytes.Contains(recMjpg.Body.Bytes(), []byte{0xFF, 0xD8, 0xFF}) {
		t.Fatalf("expected JPEG SOI bytes in MJPEG stream body")
	}

	// 测试 R16 /api/v1/system/selfcheck 经 IPC 聚合 NPU/RGA/HDMI/CH343 状态，全项识别为已完成运行验证
	recSC := httptest.NewRecorder()
	mux.ServeHTTP(recSC, httptest.NewRequest(http.MethodGet, "/api/v1/system/selfcheck", nil))
	if recSC.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/system/selfcheck expected 200, got %d", recSC.Code)
	}
	var report struct {
		Items []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Detail string `json:"detail"`
		} `json:"items"`
	}
	if err := json.Unmarshal(recSC.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode selfcheck: %v", err)
	}
	checked := map[string]string{}
	for _, it := range report.Items {
		checked[it.ID] = it.Status
	}
	for _, id := range []string{"npu", "rga", "hdmirx", "ch343", "services", "ota_sig"} {
		if checked[id] != "ok" {
			t.Fatalf("expected selfcheck item %s=ok via IPC, got %q (body=%s)", id, checked[id], recSC.Body.String())
		}
	}
}

func TestEdidApplyBlockedByDefaultConfigGuard(t *testing.T) {
	_, mux := newTestServer(t, false, "", "", "")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/apply", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 when system.edid_write_enabled=false, got %d: %s", rec.Code, rec.Body.String())
	}

	// 首次启动 EDID 委托至具备 /dev/video* 权限的 aiyolo-vision IPC（保持 PrivateDevices=true）
	validSHA := strings.Repeat("a", 64)
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "EDID_PROVISION" {
			return map[string]any{
				"ok":                       true,
				"vision_instance_id":       "vis-sync-01",
				"op":                       "EDID_PROVISION",
				"req_id":                   float64(1),
				"state":                    "completed",
				"exit_code":                float64(0),
				"gate_state":               "provisioned",
				"readback_verified":        true,
				"hardware_verified_active": true,
				"first_boot_bound":         true,
				"active_rev_id":            "rev_test_001",
				"readback_sha256":          validSHA,
				"readback_bytes":           float64(256),
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()
	_, mux2 := newTestServer(t, false, "", vSock, "")
	recProv := httptest.NewRecorder()
	mux2.ServeHTTP(recProv, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/provision", nil))
	if recProv.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/hardware/edid/provision expected 200 via vision IPC, got %d: %s", recProv.Code, recProv.Body.String())
	}
}

func TestR05_E03_PutConfigGuardsAndImmutableSameIDRollback(t *testing.T) {
	wA := []byte("RKNN_WEIGHTS_VERSION_A_320")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])

	wB := []byte("RKNN_WEIGHTS_VERSION_B_320_BROKEN")
	sB := sha256.Sum256(wB)
	shaB := hex.EncodeToString(sB[:])

	var mu sync.Mutex
	rejectB := false
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			mu.Lock()
			rej := rejectB
			mu.Unlock()
			if rej && len(parts) >= 3 && strings.EqualFold(parts[2], shaB) {
				return map[string]any{"ok": false, "rolled_back": true, "error": "trial inference failed on version B"}
			}
			gotID := ""
			gotSHA := ""
			gotMSHA := ""
			gotOpID := ""
			if len(parts) >= 2 {
				gotID = parts[1]
			}
			if len(parts) >= 3 {
				gotSHA = parts[2]
			}
			if len(parts) >= 4 {
				gotMSHA = parts[3]
			}
			if len(parts) >= 5 {
				gotOpID = parts[4]
			}
			return map[string]any{"ok": true, "status": "active", "model_loaded": true, "op_id": gotOpID, "active_model_id": gotID, "active_model_sha256": gotSHA, "active_model_manifest_sha256": gotMSHA}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")

	// 1. R05: 普通 PUT /api/v1/config 不允许更改 active_model_id
	badModelCfg := srv.cfgStore.Get()
	badModelCfg.Detection.ActiveModelID = "missing-weights-320"
	b1, _ := json.Marshal(badModelCfg)
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(b1)))
	if rec1.Code != http.StatusBadRequest {
		t.Fatalf("PUT /api/v1/config changing active_model_id expected 400, got %d: %s", rec1.Code, rec1.Body.String())
	}
	if srv.cfgStore.Get().Detection.ActiveModelID == "missing-weights-320" {
		t.Fatalf("ordinary PUT /api/v1/config persisted unverified active_model_id")
	}

	// 2. E03: 普通 PUT /api/v1/config 不允许关闭出厂 require_first_boot_edid 强约束
	badEdidCfg := srv.cfgStore.Get()
	fVal := false
	badEdidCfg.System.RequireFirstBootEdid = &fVal
	b2, _ := json.Marshal(badEdidCfg)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(b2)))
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("PUT /api/v1/config disabling require_first_boot_edid expected 403, got %d: %s", rec2.Code, rec2.Body.String())
	}

	// 3. 同 ID 升级版本 A -> 版本 B：版本 A 不可变文件保留，版本 B 试跑失败时自动回退磁盘清单至 A
	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "same-id-320", Name: "SameID vA", Arch: "yolov8",
		ModelFile: "model.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	if _, errs := srv.modelStore.RegisterManifest(mA); len(errs) > 0 {
		t.Fatalf("RegisterManifest A: %v", errs)
	}
	if _, err := srv.modelStore.SaveWeightsStream("same-id-320", bytes.NewReader(wA)); err != nil {
		t.Fatalf("SaveWeightsStream A: %v", err)
	}
	recSwA := httptest.NewRecorder()
	mux.ServeHTTP(recSwA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"same-id-320"}`)))
	if recSwA.Code != http.StatusOK {
		t.Fatalf("switch A expected 200, got %d: %s", recSwA.Code, recSwA.Body.String())
	}
	mAAfter, _ := srv.modelStore.Find("same-id-320")
	oldWeightsPath := filepath.Join(srv.modelStore.Dir(), "same-id-320", mAAfter.ModelFile)

	// 上传同 ID 新权重 B
	mB := mA
	mB.Name = "SameID vB"
	mB.SHA256 = shaB
	mB.ModelFile = "model.rknn"
	if _, errs := srv.modelStore.RegisterManifest(mB); len(errs) > 0 {
		t.Fatalf("RegisterManifest B: %v", errs)
	}
	if _, err := srv.modelStore.SaveWeightsStream("same-id-320", bytes.NewReader(wB)); err != nil {
		t.Fatalf("SaveWeightsStream B: %v", err)
	}
	// 版本 A 的不可变权重文件必须完整保留在磁盘上（绝不原地覆盖！）
	diskA, err := os.ReadFile(oldWeightsPath)
	if err != nil || !bytes.Equal(diskA, wA) {
		t.Fatalf("previous version A weights overwritten or lost before trial: err=%v", err)
	}

	// 模拟视觉端试跑拒绝版本 B -> 返回 400 且磁盘清单/索引恢复至已确认版本 A
	mu.Lock()
	rejectB = true
	mu.Unlock()
	recSwB := httptest.NewRecorder()
	mux.ServeHTTP(recSwB, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"same-id-320"}`)))
	if recSwB.Code != http.StatusBadRequest {
		t.Fatalf("switch rejected B expected 400, got %d: %s", recSwB.Code, recSwB.Body.String())
	}
	restoredM, restoredSHA, err := srv.modelStore.VerifyCompletePackage("same-id-320")
	if err != nil || !strings.EqualFold(restoredSHA, shaA) || restoredM.SHA256 != shaA {
		t.Fatalf("expected same-id-320 restored to confirmed version A (%s), got sha=%s err=%v", shaA, restoredSHA, err)
	}
}

func TestR09_NetworkConfirmRequiresPendingTransaction(t *testing.T) {
	srv, mux := newTestServer(t, false, "", "", "")
	origBaseline := srv.cfgStore.ConfirmedNetwork().Hostname

	// 仅改主机名并保存配置，不调用 /api/v1/network/apply，直接调用 confirm 必须 409 拒绝且不改基线
	cfg := srv.cfgStore.Get()
	cfg.Network.Hostname = "unsent-host"
	b, _ := json.Marshal(cfg)
	recPut := httptest.NewRecorder()
	mux.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(b)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("PUT config expected 200, got %d", recPut.Code)
	}
	recConf := httptest.NewRecorder()
	mux.ServeHTTP(recConf, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", nil))
	if recConf.Code != http.StatusConflict {
		t.Fatalf("confirm without apply expected 409, got %d: %s", recConf.Code, recConf.Body.String())
	}
	if got := srv.cfgStore.ConfirmedNetwork().Hostname; got != origBaseline {
		t.Fatalf("baseline corrupted without apply: want %q got %q", origBaseline, got)
	}

	// 启动带快照的待确认事务后，再保存一个未下发的主机名，确认必须只持久化实际下发的快照
	appliedSnap := srv.cfgStore.Get().Network
	appliedSnap.Hostname = "actually-applied-host"
	st := srv.netGuard.BeginWithSnapshot(60, appliedSnap)
	if !st.Pending || st.TxID == "" {
		t.Fatalf("expected pending state with tx_id")
	}
	cfg2 := srv.cfgStore.Get()
	cfg2.Network.Hostname = "edited-during-countdown"
	b2, _ := json.Marshal(cfg2)
	recPut2 := httptest.NewRecorder()
	mux.ServeHTTP(recPut2, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(b2)))
	if recPut2.Code != http.StatusOK {
		t.Fatalf("PUT config2 expected 200, got %d", recPut2.Code)
	}
	// 错误 tx_id 必须 409 拒绝
	recWrongTx := httptest.NewRecorder()
	mux.ServeHTTP(recWrongTx, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", strings.NewReader(`{"tx_id":"wrong-tx"}`)))
	if recWrongTx.Code != http.StatusConflict {
		t.Fatalf("confirm with mismatched tx_id expected 409, got %d", recWrongTx.Code)
	}
	// 正确 tx_id 确认 -> 持久化的是 actually-applied-host 而非 edited-during-countdown
	recOK := httptest.NewRecorder()
	mux.ServeHTTP(recOK, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", strings.NewReader(`{"tx_id":"`+st.TxID+`"}`)))
	if recOK.Code != http.StatusOK {
		t.Fatalf("confirm with valid tx_id expected 200, got %d: %s", recOK.Code, recOK.Body.String())
	}
	if got := srv.cfgStore.ConfirmedNetwork().Hostname; got != "actually-applied-host" {
		t.Fatalf("expected confirmed snapshot 'actually-applied-host', got %q", got)
	}
}

func TestE06_R16_EdidAsyncJobNoFallbackAndSelfCheckGate(t *testing.T) {
	// 1. vision 离线时，即使开启 edid_write_enabled，apply 和 restore 也必须 503 拒绝（严禁控制进程直接写设备！）
	srvOff, muxOff := newTestServer(t, false, "", filepath.Join(t.TempDir(), "offline.sock"), "")
	c := srvOff.cfgStore.Get()
	c.System.EdidWriteEnabled = true
	if _, err := srvOff.cfgStore.UpdateAtomic(c); err != nil {
		t.Fatalf("enable edid write: %v", err)
	}
	recAppOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recAppOff, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/apply", nil))
	if recAppOff.Code != http.StatusServiceUnavailable {
		t.Fatalf("apply with offline vision expected 503 (no direct fallback), got %d: %s", recAppOff.Code, recAppOff.Body.String())
	}
	recRstOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recRstOff, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/restore", nil))
	if recRstOff.Code != http.StatusServiceUnavailable {
		t.Fatalf("restore with offline vision expected 503 (no direct fallback), got %d: %s", recRstOff.Code, recRstOff.Body.String())
	}

	// 2. 异步 req_id 队列轮询 + 透传 connector 参数 + R16 自检明确区分首绑阻断与缺少工具
	var mu sync.Mutex
	var gotProvCmd string
	polls := 0
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if strings.HasPrefix(cmd, "EDID_PROVISION") {
			mu.Lock()
			gotProvCmd = cmd
			mu.Unlock()
			return map[string]any{"ok": true, "accepted": true, "vision_instance_id": "vis-test-1", "op": "EDID_PROVISION", "req_id": float64(7), "state": "queued"}
		}
		if cmd == "EDID_JOB 7" {
			mu.Lock()
			polls++
			p := polls
			mu.Unlock()
			if p == 1 {
				return map[string]any{"ok": true, "found": true, "vision_instance_id": "vis-test-1", "op": "EDID_PROVISION", "req_id": float64(7), "state": "running", "done": false}
			}
			return map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-test-1", "op": "EDID_PROVISION", "req_id": float64(7), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true, "first_boot_bound": true,
					"active_rev_id": "rev_async_7", "readback_sha256": strings.Repeat("b", 64), "readback_bytes": float64(256),
				},
			}
		}
		if cmd == "STATUS" {
			return map[string]any{
				"running": true, "signal_locked": false, "capture_allowed": false,
				"edid_gate_state": "waiting_hdmi_out_monitor",
				"hardware": map[string]any{
					"rknpu_present": true, "rknpu_accessible": true,
					"rga_present": true, "rga_accessible": true,
					"python3_present": true, "v4l2_ctl_present": false,
					"hdmirx_node_count": float64(1), "hdmirx_first": "/dev/video0",
				},
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	_, mux := newTestServer(t, false, "", vSock, "")
	recProv := httptest.NewRecorder()
	mux.ServeHTTP(recProv, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/provision", strings.NewReader(`{"connector":"card0-HDMI-A-2"}`)))
	if recProv.Code != http.StatusOK {
		t.Fatalf("async EDID_PROVISION expected 200, got %d: %s", recProv.Code, recProv.Body.String())
	}
	mu.Lock()
	cmdSeen := gotProvCmd
	mu.Unlock()
	if cmdSeen != "EDID_PROVISION card0-HDMI-A-2" {
		t.Fatalf("expected connector forwarded in IPC command, got %q", cmdSeen)
	}

	// R16: 自检必须将 waiting_hdmi_out_monitor 报告为被首绑门控阻止，而非误报“未连接信号”，且缺失 v4l2-ctl 报 error
	recSC := httptest.NewRecorder()
	mux.ServeHTTP(recSC, httptest.NewRequest(http.MethodGet, "/api/v1/system/selfcheck", nil))
	if recSC.Code != http.StatusOK {
		t.Fatalf("selfcheck expected 200, got %d", recSC.Code)
	}
	bodyStr := recSC.Body.String()
	if strings.Contains(bodyStr, "未连接信号") {
		t.Fatalf("selfcheck misreported waiting_hdmi_out_monitor as no-signal: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, "首绑") || !strings.Contains(bodyStr, "v4l2-ctl") {
		t.Fatalf("selfcheck missing EDID gate or v4l2-ctl error details: %s", bodyStr)
	}
}

func TestT02_EdidApplyForwardsVersionedCandidateAndRejectsMissingFields(t *testing.T) {
	candSHA := strings.Repeat("c", 64)
	var mu sync.Mutex
	var gotCmd string
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "STATUS" {
			return map[string]any{"running": true, "vision_instance_id": "vis-t02"}
		}
		if strings.HasPrefix(cmd, "EDID_APPLY ") {
			mu.Lock()
			gotCmd = cmd
			mu.Unlock()
			return map[string]any{
				"ok": true, "accepted": true, "vision_instance_id": "vis-t02",
				"op": "EDID_APPLY", "req_id": float64(3), "state": "queued",
			}
		}
		if cmd == "EDID_JOB 3" {
			return map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-t02",
				"op": "EDID_APPLY", "req_id": float64(3), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true, "first_boot_bound": true,
					"active_rev_id": "rev_t02", "readback_sha256": candSHA, "readback_bytes": float64(256),
				},
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")
	c := srv.cfgStore.Get()
	c.System.EdidWriteEnabled = true
	if _, err := srv.cfgStore.UpdateAtomic(c); err != nil {
		t.Fatalf("enable edid write: %v", err)
	}

	// 1. 视觉在线但未携带 candidate_id 与 sha256 -> 必须 400 拒绝
	recMiss := httptest.NewRecorder()
	mux.ServeHTTP(recMiss, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/apply", strings.NewReader(`{}`)))
	if recMiss.Code != http.StatusBadRequest {
		t.Fatalf("apply without candidate_id/sha256 expected 400, got %d: %s", recMiss.Code, recMiss.Body.String())
	}

	// 2. 携带完整候选版本号、摘要、端口、模式、长度 -> 原样经 IPC 传递并通过回读摘要校验
	payload := `{"candidate_id":"cand_20261220_abc123","sha256":"` + candSHA + `","connector":"card0-HDMI-A-1","mode":"exact","byte_length":256}`
	recOK := httptest.NewRecorder()
	mux.ServeHTTP(recOK, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/apply", strings.NewReader(payload)))
	if recOK.Code != http.StatusOK {
		t.Fatalf("apply with versioned candidate expected 200, got %d: %s", recOK.Code, recOK.Body.String())
	}
	mu.Lock()
	seen := gotCmd
	mu.Unlock()
	wantCmd := "EDID_APPLY cand_20261220_abc123 " + candSHA + " card0-HDMI-A-1 exact 256"
	if seen != wantCmd {
		t.Fatalf("expected IPC %q, got %q", wantCmd, seen)
	}
}

func TestEdidLiveCapacityMatchesReceiver(t *testing.T) {
	const device = "/dev/video77"
	st := map[string]any{"hdmirx_node": device, "max_driver_blocks": 4, "driver_capacity_reported": true}
	for _, n := range []int{128, 256, 384, 512} {
		if !edidFitsCurrentDriver(st, device, n) {
			t.Fatalf("unexpected refusal for %d B", n)
		}
	}
	if edidFitsCurrentDriver(st, "/dev/video3", 384) || edidFitsCurrentDriver(st, "", 512) || edidFitsCurrentDriver(st, device, 640) {
		t.Fatal("unmatched node or excessive length was accepted")
	}
	for _, blocks := range []any{nil, 2, 4.1, 8, "4"} {
		st["max_driver_blocks"] = blocks
		if edidFitsCurrentDriver(st, device, 384) || !edidFitsCurrentDriver(st, device, 256) {
			t.Fatalf("wrong handling for driver capacity %v", blocks)
		}
	}
	st["max_driver_blocks"], st["driver_capacity_reported"] = 4, false
	if edidFitsCurrentDriver(st, device, 384) {
		t.Fatal("unreported extended capacity was accepted")
	}
}

func TestT05_EdidStatusRequiresLiveVisionInstanceAndMatchingBinding(t *testing.T) {
	shaA := strings.Repeat("a", 64)
	// 先模拟离线视觉：即便磁盘有历史记录，handleEdidStatus 也必须报告 verified=false
	srvOff, muxOff := newTestServer(t, false, "", filepath.Join(t.TempDir(), "offline.sock"), "")
	_ = srvOff
	recOff := httptest.NewRecorder()
	muxOff.ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/api/v1/hardware/edid/status", nil))
	if recOff.Code != http.StatusOK {
		t.Fatalf("edid status offline expected 200, got %d", recOff.Code)
	}
	var stOff map[string]any
	_ = json.Unmarshal(recOff.Body.Bytes(), &stOff)
	if v, _ := stOff["readback_verified"].(bool); v {
		t.Fatalf("T05 failed: offline vision reported readback_verified=true")
	}
	if rb, _ := stOff["runtime_readback"].(map[string]any); rb == nil || rb["state"] != "vision_offline" {
		t.Fatalf("T05 failed: expected runtime_readback.state=vision_offline, got %v", stOff["runtime_readback"])
	}

	// 视觉在线但未完成本次核验（edid_verified_this_boot=false）-> 不可点亮成功
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "STATUS" {
			return map[string]any{
				"running": true, "vision_instance_id": "vis-t05", "edid_busy": false,
				"edid_verified_this_boot": false, "edid_active_rev_id": "rev_a",
				"edid_readback_sha256": shaA, "edid_readback_bytes": float64(256),
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()
	_, muxOn := newTestServer(t, false, "", vSock, "")
	recUnv := httptest.NewRecorder()
	muxOn.ServeHTTP(recUnv, httptest.NewRequest(http.MethodGet, "/api/v1/hardware/edid/status", nil))
	var stUnv map[string]any
	_ = json.Unmarshal(recUnv.Body.Bytes(), &stUnv)
	if v, _ := stUnv["readback_verified"].(bool); v {
		t.Fatalf("T05 failed: unverified_this_boot reported readback_verified=true")
	}
	if rb, _ := stUnv["runtime_readback"].(map[string]any); rb == nil || rb["state"] != "unverified_this_boot" {
		t.Fatalf("T05 failed: expected unverified_this_boot, got %v", stUnv["runtime_readback"])
	}
}

func TestT06_EdidJobStrictValidationIndependentCasesAndRestoreProof(t *testing.T) {
	validSHA := strings.Repeat("d", 64)
	cases := []struct {
		name      string
		pollReply map[string]any
		wantOK    bool
	}{
		{
			name: "complete_proof_succeeds",
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-17", "op": "EDID_PROVISION",
				"req_id": float64(17), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_17", "readback_sha256": validSHA, "readback_bytes": float64(256),
				},
			},
			wantOK: true,
		},
		{
			name: "missing_hw_and_first_boot_proof_rejected",
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-17", "op": "EDID_PROVISION",
				"req_id": float64(17), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{"ok": true, "readback_verified": true},
			},
			wantOK: false,
		},
		{
			name: "wrong_req_id_18_rejected",
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-17", "op": "EDID_PROVISION",
				"req_id": float64(18), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_18", "readback_sha256": validSHA, "readback_bytes": float64(256),
				},
			},
			wantOK: false,
		},
		{
			name: "wrong_op_restore_rejected",
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-17", "op": "EDID_RESTORE",
				"req_id": float64(17), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_17", "readback_sha256": validSHA, "readback_bytes": float64(256),
				},
			},
			wantOK: false,
		},
		{
			name: "wrong_instance_after_restart_rejected",
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-restarted-99", "op": "EDID_PROVISION",
				"req_id": float64(17), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_17", "readback_sha256": validSHA, "readback_bytes": float64(256),
				},
			},
			wantOK: false,
		},
		{
			name: "state_failed_rejected",
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-17", "op": "EDID_PROVISION",
				"req_id": float64(17), "state": "failed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_17", "readback_sha256": validSHA, "readback_bytes": float64(256),
				},
			},
			wantOK: false,
		},
		{
			name: "nonzero_exit_code_7_rejected",
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-17", "op": "EDID_PROVISION",
				"req_id": float64(17), "state": "completed", "done": true, "exit_code": float64(7),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_17", "readback_sha256": validSHA, "readback_bytes": float64(256),
				},
			},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
				if strings.HasPrefix(cmd, "EDID_PROVISION") {
					return map[string]any{
						"ok": true, "accepted": true, "vision_instance_id": "vis-17",
						"op": "EDID_PROVISION", "req_id": float64(17), "state": "queued",
					}
				}
				if cmd == "EDID_JOB 17" {
					return tc.pollReply
				}
				return map[string]any{"ok": true}
			})
			defer stopV()
			_, mux := newTestServer(t, false, "", vSock, "")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/provision", strings.NewReader(`{}`)))
			if tc.wantOK && rec.Code != http.StatusOK {
				t.Fatalf("case %s expected 200, got %d: %s", tc.name, rec.Code, rec.Body.String())
			}
			if !tc.wantOK && rec.Code == http.StatusOK {
				t.Fatalf("case %s expected rejection (!=200), got 200: %s", tc.name, rec.Body.String())
			}
		})
	}

	// 恢复原厂独立凭证校验：缺少 restored_to_factory / auto_rebind_paused 必须拒绝，完整凭证返回 200
	var restoreComplete bool
	vSockR, stopVR := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "EDID_RESTORE" {
			return map[string]any{
				"ok": true, "accepted": true, "vision_instance_id": "vis-rst",
				"op": "EDID_RESTORE", "req_id": float64(5), "state": "queued",
			}
		}
		if cmd == "EDID_JOB 5" {
			res := map[string]any{"ok": true, "readback_verified": true, "readback_sha256": validSHA, "readback_bytes": float64(256)}
			if restoreComplete {
				res["restored_to_factory"] = true
				res["auto_rebind_paused"] = true
			}
			return map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-rst",
				"op": "EDID_RESTORE", "req_id": float64(5), "state": "completed", "done": true, "exit_code": float64(0),
				"result": res,
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopVR()
	_, muxR := newTestServer(t, false, "", vSockR, "")
	restoreComplete = false
	recBadRst := httptest.NewRecorder()
	muxR.ServeHTTP(recBadRst, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/restore", nil))
	if recBadRst.Code == http.StatusOK {
		t.Fatalf("restore missing restored_to_factory/auto_rebind_paused must fail, got 200")
	}
	restoreComplete = true
	recOkRst := httptest.NewRecorder()
	muxR.ServeHTTP(recOkRst, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/restore", nil))
	if recOkRst.Code != http.StatusOK {
		t.Fatalf("restore with complete proof expected 200, got %d: %s", recOkRst.Code, recOkRst.Body.String())
	}
}

func TestT07_ConfigRollbackProtectsActiveModelAndRequireFirstBootEdid(t *testing.T) {
	wA := []byte("RKNN_T07_DEMO320_PAYLOAD")
	sumA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sumA[:])
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			gotMSHA := ""
			gotOpID := ""
			if len(parts) >= 4 {
				gotMSHA = parts[3]
			}
			if len(parts) >= 5 {
				gotOpID = parts[4]
			}
			return map[string]any{"ok": true, "status": "active", "model_loaded": true, "op_id": gotOpID, "active_model_id": "demo320", "active_model_sha256": shaA, "active_model_manifest_sha256": gotMSHA}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")
	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "demo320", Name: "Demo320", Arch: "yolov8",
		ModelFile: "demo320.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	if _, errs := srv.modelStore.RegisterManifest(mA); len(errs) > 0 {
		t.Fatalf("register: %v", errs)
	}
	if _, err := srv.modelStore.SaveWeightsStream("demo320", bytes.NewReader(wA)); err != nil {
		t.Fatalf("save weights: %v", err)
	}

	// 1. 首次激活 demo320 -> 立刻调用 POST /api/v1/config/rollback -> 生效模型 ID 与摘要绝不可变空！
	recSw := httptest.NewRecorder()
	mux.ServeHTTP(recSw, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"demo320"}`)))
	if recSw.Code != http.StatusOK {
		t.Fatalf("switch demo320 expected 200, got %d: %s", recSw.Code, recSw.Body.String())
	}
	recRb := httptest.NewRecorder()
	mux.ServeHTTP(recRb, httptest.NewRequest(http.MethodPost, "/api/v1/config/rollback", nil))
	if recRb.Code != http.StatusOK {
		t.Fatalf("config rollback expected 200, got %d: %s", recRb.Code, recRb.Body.String())
	}
	afterRb := srv.cfgStore.Get()
	if afterRb.Detection.ActiveModelID != "demo320" || afterRb.Detection.ActiveModelSHA256 != shaA {
		t.Fatalf("T07 failed: config rollback cleared active model: id=%q sha=%q", afterRb.Detection.ActiveModelID, afterRb.Detection.ActiveModelSHA256)
	}

	// 2. 模拟旧配置 require_first_boot_edid=false 切回 true 后再回滚 -> 绝不可降回 false
	fVal := false
	tVal := true
	legacy := srv.cfgStore.Get()
	legacy.System.RequireFirstBootEdid = &fVal
	if _, err := srv.cfgStore.UpdateAtomic(legacy); err != nil {
		t.Fatalf("write legacy false: %v", err)
	}
	enforced := srv.cfgStore.Get()
	enforced.System.RequireFirstBootEdid = &tVal
	bEnf, _ := json.Marshal(enforced)
	recPut := httptest.NewRecorder()
	mux.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(bEnf)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("PUT enabling require_first_boot_edid expected 200, got %d: %s", recPut.Code, recPut.Body.String())
	}
	recRb2 := httptest.NewRecorder()
	mux.ServeHTTP(recRb2, httptest.NewRequest(http.MethodPost, "/api/v1/config/rollback", nil))
	if recRb2.Code != http.StatusOK {
		t.Fatalf("rollback2 expected 200, got %d", recRb2.Code)
	}
	if !config.RequireFirstBootEnabled(srv.cfgStore.Get()) {
		t.Fatalf("T07 failed: rollback re-disabled require_first_boot_edid")
	}
}

func TestT08_ModelSwitchStrictProofCommitFailureAndLateTimeoutReconcile(t *testing.T) {
	wA := []byte("RKNN_T08_VERSION_A")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])
	wB := []byte("RKNN_T08_VERSION_B_NEW")
	sB := sha256.Sum256(wB)
	shaB := hex.EncodeToString(sB[:])
	wC := []byte("RKNN_T08_VERSION_C_CONCURRENT_UNTRIALED")
	sC := sha256.Sum256(wC)
	shaC := hex.EncodeToString(sC[:])

	var mu sync.Mutex
	mode := "normal" // normal | ok_only | wrong_sha | slow_timeout | concurrent_c
	runningID := ""
	runningSHA := ""
	runningMSHA := ""
	rollbackCalls := 0
	var onSwitchBHook func()

	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "STATUS" {
			mu.Lock()
			id, sha, msha := runningID, runningSHA, runningMSHA
			mu.Unlock()
			return map[string]any{"running": true, "active_model_id": id, "active_model_sha256": sha, "active_model_manifest_sha256": msha, "model_loaded": id != ""}
		}
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			reqID, reqSHA, reqMSHA, reqOpID := parts[1], "", "", ""
			if len(parts) >= 3 {
				reqSHA = parts[2]
			}
			if len(parts) >= 4 {
				reqMSHA = parts[3]
			}
			if len(parts) >= 5 {
				reqOpID = parts[4]
			}
			mu.Lock()
			m := mode
			hook := onSwitchBHook
			if strings.EqualFold(reqSHA, shaA) && runningSHA == shaB {
				rollbackCalls++
			}
			mu.Unlock()
			if m == "concurrent_c" && strings.EqualFold(reqSHA, shaB) && hook != nil {
				hook()
			}
			if m == "ok_only" && strings.EqualFold(reqSHA, shaB) {
				return map[string]any{"ok": true}
			}
			if m == "wrong_sha" && strings.EqualFold(reqSHA, shaB) {
				return map[string]any{"ok": true, "model_loaded": true, "op_id": reqOpID, "active_model_id": reqID, "active_model_sha256": strings.Repeat("0", 64), "active_model_manifest_sha256": reqMSHA}
			}
			if m == "slow_timeout" && strings.EqualFold(reqSHA, shaB) {
				// 超过客户端超时后视觉端“迟到成功”把运行态切到 B
				mu.Lock()
				runningID = reqID
				runningSHA = reqSHA
				runningMSHA = reqMSHA
				mu.Unlock()
				time.Sleep(220 * time.Millisecond)
				return map[string]any{"ok": true, "model_loaded": true, "op_id": reqOpID, "active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA}
			}
			mu.Lock()
			runningID = reqID
			runningSHA = reqSHA
			runningMSHA = reqMSHA
			mu.Unlock()
			return map[string]any{"ok": true, "status": "active", "model_loaded": true, "op_id": reqOpID, "active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")
	srv.switchTimeout = 120 * time.Millisecond

	// 先完整确认 A
	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "t08-model", Name: "vA", Arch: "yolov8",
		ModelFile: "model.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	_, _ = srv.modelStore.RegisterManifest(mA)
	_, _ = srv.modelStore.SaveWeightsStream("t08-model", bytes.NewReader(wA))
	recA := httptest.NewRecorder()
	mux.ServeHTTP(recA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"t08-model"}`)))
	if recA.Code != http.StatusOK {
		t.Fatalf("switch A expected 200, got %d: %s", recA.Code, recA.Body.String())
	}

	// 上传候选 B（不破坏 A）
	mB := mA
	mB.Name = "vB"
	mB.SHA256 = shaB
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("t08-model", bytes.NewReader(wB))

	// 1. 仅返回 {"ok":true} -> 必须拒绝（400）
	mu.Lock()
	mode = "ok_only"
	mu.Unlock()
	recOkOnly := httptest.NewRecorder()
	mux.ServeHTTP(recOkOnly, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"t08-model"}`)))
	if recOkOnly.Code == http.StatusOK {
		t.Fatalf("T08 failed: reply with only {ok:true} was accepted")
	}

	// 重新上传候选 B 并测试错误摘要 -> 必须拒绝
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("t08-model", bytes.NewReader(wB))
	mu.Lock()
	mode = "wrong_sha"
	mu.Unlock()
	recWrongSHA := httptest.NewRecorder()
	mux.ServeHTTP(recWrongSHA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"t08-model"}`)))
	if recWrongSHA.Code == http.StatusOK {
		t.Fatalf("T08 failed: reply with mismatched sha256 was accepted")
	}

	// 2. 强制 confirmed_manifest.json 不可替换（置为同名目录）-> 必须返回 500 并回退运行端至 A（绝不返回 200！）
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("t08-model", bytes.NewReader(wB))
	mu.Lock()
	mode = "normal"
	mu.Unlock()
	confPath := filepath.Join(srv.modelStore.Dir(), "t08-model", "confirmed_manifest.json")
	origConfBytes, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read confirmed_manifest: %v", err)
	}
	_ = os.Remove(confPath)
	if err := os.Mkdir(confPath, 0o750); err != nil {
		t.Fatalf("mkdir blocking confirmed_manifest: %v", err)
	}
	recBlock := httptest.NewRecorder()
	mux.ServeHTTP(recBlock, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"t08-model"}`)))
	if recBlock.Code != http.StatusInternalServerError {
		t.Fatalf("T08 failed: unreplaceable confirmed_manifest.json expected 500, got %d: %s", recBlock.Code, recBlock.Body.String())
	}
	if srv.cfgStore.Get().Detection.ActiveModelSHA256 != shaA {
		t.Fatalf("T08 failed: config active_model_sha256 mutated despite confirmed_manifest failure")
	}
	mu.Lock()
	afterBlockRunSHA := runningSHA
	mu.Unlock()
	if !strings.EqualFold(afterBlockRunSHA, shaA) {
		t.Fatalf("T08 failed: runtime not rolled back to A after confirmed_manifest failure, got %s", afterBlockRunSHA)
	}
	// 恢复 confirmed_manifest.json
	_ = os.RemoveAll(confPath)
	_ = os.WriteFile(confPath, origConfBytes, 0o640)

	// 3. 超时后的迟到成功 -> 返回 503 且触发补偿回退，把运行态拉回 A
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("t08-model", bytes.NewReader(wB))
	mu.Lock()
	mode = "slow_timeout"
	rollbackCalls = 0
	mu.Unlock()
	recLate := httptest.NewRecorder()
	mux.ServeHTTP(recLate, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"t08-model"}`)))
	if recLate.Code != http.StatusServiceUnavailable {
		t.Fatalf("T08 failed: timeout expected 503, got %d: %s", recLate.Code, recLate.Body.String())
	}
	mu.Lock()
	gotRunSHA := runningSHA
	rbCnt := rollbackCalls
	mu.Unlock()
	if !strings.EqualFold(gotRunSHA, shaA) || rbCnt < 1 {
		t.Fatalf("T08 failed: late success after timeout was not reconciled back to A (runningSHA=%s rbCnt=%d)", gotRunSHA, rbCnt)
	}

	// 4. 同名并发上传：试跑 B 期间并发上传未试跑的新候选 C -> 最终 confirmed_manifest.json 与 config 必须固定为 B，绝不可被 C 劫持！
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("t08-model", bytes.NewReader(wB))
	mC := mA
	mC.Name = "vC-untrialed"
	mC.SHA256 = shaC
	mu.Lock()
	mode = "concurrent_c"
	onSwitchBHook = func() {
		_, _ = srv.modelStore.RegisterManifest(mC)
		_, _ = srv.modelStore.SaveWeightsStream("t08-model", bytes.NewReader(wC))
	}
	mu.Unlock()
	recConc := httptest.NewRecorder()
	mux.ServeHTTP(recConc, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"t08-model"}`)))
	if recConc.Code != http.StatusOK {
		t.Fatalf("T08 concurrent switch B expected 200, got %d: %s", recConc.Code, recConc.Body.String())
	}
	if !strings.EqualFold(srv.cfgStore.Get().Detection.ActiveModelSHA256, shaB) {
		t.Fatalf("T08 failed: config active_model_sha256 expected B (%s), got %s", shaB, srv.cfgStore.Get().Detection.ActiveModelSHA256)
	}
	if _, confSHA, err := srv.modelStore.VerifyConfirmedActive("t08-model"); err != nil || !strings.EqualFold(confSHA, shaB) {
		t.Fatalf("T08 failed: confirmed_manifest.json hijacked by concurrent C! want B (%s), got %s err=%v", shaB, confSHA, err)
	}
}

func TestT10_NetworkConfirmRejectsEmptyOldExpiredAndIsolatesTwoTransactions(t *testing.T) {
	srv, mux := newTestServer(t, false, "", "", "")
	var nicMu sync.Mutex
	nicApplied := []string{}
	srv.applyEthFn = func(n config.NetworkConfig) error {
		nicMu.Lock()
		nicApplied = append(nicApplied, n.Hostname)
		nicMu.Unlock()
		return nil
	}

	// 1. 连续应用两笔变更 A、B：空编号与旧编号 A 一律 409 拒绝，绝不误确认 B
	cA := srv.cfgStore.Get()
	cA.Network.Hostname = "host-A"
	_, _ = srv.cfgStore.UpdateAtomic(cA)
	recA := httptest.NewRecorder()
	mux.ServeHTTP(recA, httptest.NewRequest(http.MethodPost, "/api/v1/network/apply", nil))
	if recA.Code != http.StatusOK {
		t.Fatalf("apply A expected 200, got %d", recA.Code)
	}
	var stA network.PendingState
	_ = json.Unmarshal(recA.Body.Bytes(), &stA)

	cB := srv.cfgStore.Get()
	cB.Network.Hostname = "host-B"
	_, _ = srv.cfgStore.UpdateAtomic(cB)
	recB := httptest.NewRecorder()
	mux.ServeHTTP(recB, httptest.NewRequest(http.MethodPost, "/api/v1/network/apply", nil))
	if recB.Code != http.StatusOK {
		t.Fatalf("apply B expected 200, got %d", recB.Code)
	}
	var stB network.PendingState
	_ = json.Unmarshal(recB.Body.Bytes(), &stB)

	// 空对象 {} 必须 409 拒绝
	recEmpty := httptest.NewRecorder()
	mux.ServeHTTP(recEmpty, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", strings.NewReader(`{}`)))
	if recEmpty.Code != http.StatusConflict {
		t.Fatalf("T10 failed: empty confirm expected 409, got %d: %s", recEmpty.Code, recEmpty.Body.String())
	}
	// 旧编号 A 必须 409 拒绝
	recOld := httptest.NewRecorder()
	mux.ServeHTTP(recOld, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", strings.NewReader(`{"tx_id":"`+stA.TxID+`"}`)))
	if recOld.Code != http.StatusConflict {
		t.Fatalf("T10 failed: old tx A confirm expected 409, got %d: %s", recOld.Code, recOld.Body.String())
	}

	// 2. 故障注入：让 confirmed_network.json 不可替换（置为目录）-> 返回 500 且保持 guard pending，修复后再确认 B 成功
	snapPath := srv.cfgStore.NetSnapPath()
	origSnap, _ := os.ReadFile(snapPath)
	_ = os.Remove(snapPath)
	if err := os.Mkdir(snapPath, 0o750); err != nil {
		t.Fatalf("mkdir blocking confirmed_network.json: %v", err)
	}
	recFailPersist := httptest.NewRecorder()
	mux.ServeHTTP(recFailPersist, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", strings.NewReader(`{"tx_id":"`+stB.TxID+`"}`)))
	if recFailPersist.Code != http.StatusInternalServerError {
		t.Fatalf("T10 failed: persist failure expected 500, got %d: %s", recFailPersist.Code, recFailPersist.Body.String())
	}
	if !srv.netGuard.Status().Pending || srv.netGuard.Status().TxID != stB.TxID {
		t.Fatalf("T10 failed: guard must remain pending on %s after persist failure", stB.TxID)
	}
	_ = os.RemoveAll(snapPath)
	if len(origSnap) > 0 {
		_ = os.WriteFile(snapPath, origSnap, 0o640)
	}

	recOK := httptest.NewRecorder()
	mux.ServeHTTP(recOK, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", strings.NewReader(`{"tx_id":"`+stB.TxID+`"}`)))
	if recOK.Code != http.StatusOK {
		t.Fatalf("confirm B expected 200, got %d: %s", recOK.Code, recOK.Body.String())
	}
	if srv.cfgStore.ConfirmedNetwork().Hostname != "host-B" {
		t.Fatalf("expected confirmed baseline host-B, got %q", srv.cfgStore.ConfirmedNetwork().Hostname)
	}
	nicMu.Lock()
	appliedCnt := len(nicApplied)
	nicMu.Unlock()
	if appliedCnt < 2 {
		t.Fatalf("expected fake NIC applied at least twice (A and B), got %d", appliedCnt)
	}

	// 3. 假网卡回滚失败反馈 + 过期事务 C 拒绝确认
	srv.applyEthFn = func(n config.NetworkConfig) error {
		return errors.New("mock nic apply failed")
	}
	snapC := srv.cfgStore.Get().Network
	snapC.Hostname = "host-C-expire"
	stC := srv.netGuard.BeginWithSnapshotDuration(35*time.Millisecond, snapC)
	time.Sleep(90 * time.Millisecond)
	recExp := httptest.NewRecorder()
	mux.ServeHTTP(recExp, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", strings.NewReader(`{"tx_id":"`+stC.TxID+`"}`)))
	if recExp.Code != http.StatusConflict {
		t.Fatalf("T10 failed: expired tx C expected 409, got %d: %s", recExp.Code, recExp.Body.String())
	}
	finalGuard := srv.netGuard.Status()
	if finalGuard.LastRollbackNICOK == nil || *finalGuard.LastRollbackNICOK {
		t.Fatalf("expected fake NIC rollback failure recorded, got %+v", finalGuard)
	}
}

func TestF01_GoRejectsMalformedEdidJobAndProofReplies(t *testing.T) {
	validSHA := strings.Repeat("e", 64)
	cases := []struct {
		name        string
		submitReply map[string]any
		pollReply   map[string]any
		wantOK      bool
	}{
		{
			name: "submit_missing_instance_poll_other_instance_rejected",
			submitReply: map[string]any{
				"ok": true, "accepted": true, "op": "EDID_PROVISION", "req_id": float64(21), "state": "queued",
			},
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-other-99", "op": "EDID_PROVISION",
				"req_id": float64(21), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_21", "readback_sha256": validSHA, "readback_bytes": float64(256),
				},
			},
			wantOK: false,
		},
		{
			name: "string_exit_code_failed_rejected",
			submitReply: map[string]any{
				"ok": true, "accepted": true, "vision_instance_id": "vis-f01", "op": "EDID_PROVISION", "req_id": float64(22), "state": "queued",
			},
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-f01", "op": "EDID_PROVISION",
				"req_id": float64(22), "state": "completed", "done": true, "exit_code": "failed",
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_22", "readback_sha256": validSHA, "readback_bytes": float64(256),
				},
			},
			wantOK: false,
		},
		{
			name: "missing_readback_bytes_rejected",
			submitReply: map[string]any{
				"ok": true, "accepted": true, "vision_instance_id": "vis-f01", "op": "EDID_PROVISION", "req_id": float64(23), "state": "queued",
			},
			pollReply: map[string]any{
				"ok": true, "found": true, "vision_instance_id": "vis-f01", "op": "EDID_PROVISION",
				"req_id": float64(23), "state": "completed", "done": true, "exit_code": float64(0),
				"result": map[string]any{
					"ok": true, "readback_verified": true, "hardware_verified_active": true,
					"first_boot_bound": true, "active_rev_id": "rev_23", "readback_sha256": validSHA,
				},
			},
			wantOK: false,
		},
		{
			name: "bare_sync_reply_without_job_metadata_rejected",
			submitReply: map[string]any{
				"ok": true, "readback_verified": true, "hardware_verified_active": true,
				"first_boot_bound": true, "active_rev_id": "rev_sync", "readback_sha256": validSHA, "readback_bytes": float64(256),
			},
			wantOK: false,
		},
		{
			name: "complete_sync_reply_with_metadata_and_bytes_accepted",
			submitReply: map[string]any{
				"ok": true, "vision_instance_id": "vis-f01", "op": "EDID_PROVISION", "req_id": float64(25),
				"state": "completed", "exit_code": float64(0),
				"readback_verified": true, "hardware_verified_active": true,
				"first_boot_bound": true, "active_rev_id": "rev_25", "readback_sha256": validSHA, "readback_bytes": float64(256),
			},
			wantOK: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
				if strings.HasPrefix(cmd, "EDID_PROVISION") {
					return tc.submitReply
				}
				if strings.HasPrefix(cmd, "EDID_JOB ") {
					return tc.pollReply
				}
				return map[string]any{"ok": true}
			})
			defer stopV()
			_, mux := newTestServer(t, false, "", vSock, "")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/provision", strings.NewReader(`{}`)))
			if tc.wantOK && rec.Code != http.StatusOK {
				t.Fatalf("F01 case %s expected 200, got %d: %s", tc.name, rec.Code, rec.Body.String())
			}
			if !tc.wantOK && rec.Code == http.StatusOK {
				t.Fatalf("F01 case %s expected rejection (!=200), got 200: %s", tc.name, rec.Body.String())
			}
		})
	}

	// 额外覆盖：EDID_APPLY 期望 256 B 但返回 128 B 必须拒绝；EDID_RESTORE 缺 readback_bytes 必须拒绝
	vSockLen, stopVLen := startMockUnixIPC(t, func(cmd string) map[string]any {
		if strings.HasPrefix(cmd, "EDID_APPLY ") {
			return map[string]any{
				"ok": true, "vision_instance_id": "vis-len", "op": "EDID_APPLY", "req_id": float64(31),
				"state": "completed", "exit_code": float64(0),
				"readback_verified": true, "hardware_verified_active": true, "first_boot_bound": true,
				"active_rev_id": "rev_len_128", "readback_sha256": validSHA, "readback_bytes": float64(128),
			}
		}
		if cmd == "EDID_RESTORE" {
			return map[string]any{
				"ok": true, "vision_instance_id": "vis-len", "op": "EDID_RESTORE", "req_id": float64(32),
				"state": "completed", "exit_code": float64(0),
				"restored_to_factory": true, "readback_verified": true, "auto_rebind_paused": true,
				"readback_sha256": validSHA,
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopVLen()
	srvLen, muxLen := newTestServer(t, false, "", vSockLen, "")
	cLen := srvLen.cfgStore.Get()
	cLen.System.EdidWriteEnabled = true
	_, _ = srvLen.cfgStore.UpdateAtomic(cLen)

	recWrongLen := httptest.NewRecorder()
	muxLen.ServeHTTP(recWrongLen, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/apply",
		strings.NewReader(`{"candidate_id":"cand_f01_256","sha256":"`+validSHA+`","byte_length":256}`)))
	if recWrongLen.Code == http.StatusOK {
		t.Fatalf("F01 failed: EDID_APPLY expecting 256B accepted 128B reply: %s", recWrongLen.Body.String())
	}
	recNoBytesRst := httptest.NewRecorder()
	muxLen.ServeHTTP(recNoBytesRst, httptest.NewRequest(http.MethodPost, "/api/v1/hardware/edid/restore", nil))
	if recNoBytesRst.Code == http.StatusOK {
		t.Fatalf("F01 failed: EDID_RESTORE missing readback_bytes was accepted: %s", recNoBytesRst.Body.String())
	}
}

func TestF03_SwitchThenEditThresholdAnd320PresetSaveAndUndoReturns200(t *testing.T) {
	wA := []byte("RKNN_F03_MODEL_A_320")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])
	wB := []byte("RKNN_F03_MODEL_B_320_UPGRADE")
	sB := sha256.Sum256(wB)
	shaB := hex.EncodeToString(sB[:])

	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			reqOpID := ""
			if len(parts) >= 5 {
				reqOpID = parts[4]
			}
			return map[string]any{
				"ok": true, "status": "active", "model_loaded": true, "op_id": reqOpID,
				"active_model_id": parts[1], "active_model_sha256": parts[2], "active_model_manifest_sha256": parts[3],
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")
	// 1. 首次切换前读取网页草稿与撤销快照
	recGet0 := httptest.NewRecorder()
	mux.ServeHTTP(recGet0, httptest.NewRequest(http.MethodGet, "/api/v1/config", nil))
	var draftCfg, undoSnapshot config.Config
	_ = json.Unmarshal(recGet0.Body.Bytes(), &draftCfg)
	_ = json.Unmarshal(recGet0.Body.Bytes(), &undoSnapshot)

	// 登记并首次切换 A
	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "demo320", Name: "DemoA", Arch: "yolov8",
		ModelFile: "demo320.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	_, _ = srv.modelStore.RegisterManifest(mA)
	_, _ = srv.modelStore.SaveWeightsStream("demo320", bytes.NewReader(wA))
	recSwA := httptest.NewRecorder()
	mux.ServeHTTP(recSwA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"demo320"}`)))
	if recSwA.Code != http.StatusOK {
		t.Fatalf("F03 switch A expected 200, got %d: %s", recSwA.Code, recSwA.Body.String())
	}
	var swAResp struct {
		ActiveModelID          string `json:"active_model_id"`
		ActiveModelSHA256      string `json:"active_model_sha256"`
		ActiveModelManifestSHA string `json:"active_model_manifest_sha256"`
		ConfigVersion          int    `json:"config_version"`
	}
	_ = json.Unmarshal(recSwA.Body.Bytes(), &swAResp)
	if swAResp.ActiveModelSHA256 != shaA || swAResp.ActiveModelManifestSHA == "" {
		t.Fatalf("F03 switch A missing version fields: %+v", swAResp)
	}

	// 模拟网页 F03 同步：同时同步 draftCfg 与 undoSnapshot 的生效模型版本信息，不丢弃草稿其他编辑
	draftCfg.Detection.ActiveModelID = swAResp.ActiveModelID
	draftCfg.Detection.ActiveModelSHA256 = swAResp.ActiveModelSHA256
	draftCfg.Detection.ActiveModelManifestSHA256 = swAResp.ActiveModelManifestSHA
	draftCfg.ConfigVersion = swAResp.ConfigVersion
	undoSnapshot.Detection.ActiveModelID = swAResp.ActiveModelID
	undoSnapshot.Detection.ActiveModelSHA256 = swAResp.ActiveModelSHA256
	undoSnapshot.Detection.ActiveModelManifestSHA256 = swAResp.ActiveModelManifestSHA
	undoSnapshot.ConfigVersion = swAResp.ConfigVersion

	// 切换 A 后改阈值 + 320x320 预设并保存 -> 必须 200
	draftCfg.Detection.ConfidenceThreshold = 0.52
	draftCfg.Detection.Roi = config.RoiConfig{Mode: "center_px", PixelWidth: 320, PixelHeight: 320}
	bSave1, _ := json.Marshal(draftCfg)
	recSave1 := httptest.NewRecorder()
	mux.ServeHTTP(recSave1, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(bSave1)))
	if recSave1.Code != http.StatusOK {
		t.Fatalf("F03 save after first switch expected 200, got %d: %s", recSave1.Code, recSave1.Body.String())
	}

	// 撤销至已同步的 undoSnapshot 再保存 -> 仍为 200 且保留 A 版本
	bUndo, _ := json.Marshal(undoSnapshot)
	recUndo := httptest.NewRecorder()
	mux.ServeHTTP(recUndo, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(bUndo)))
	if recUndo.Code != http.StatusOK {
		t.Fatalf("F03 save after undo expected 200, got %d: %s", recUndo.Code, recUndo.Body.String())
	}

	// 2. 同 ID 升级 B：用户先在草稿里修改阈值 0.68（未保存），再切换 B -> 同步 B 版本并保留 0.68 草稿
	draftCfg.Detection.ConfidenceThreshold = 0.68
	mB := mA
	mB.Name = "DemoB"
	mB.SHA256 = shaB
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("demo320", bytes.NewReader(wB))
	recSwB := httptest.NewRecorder()
	mux.ServeHTTP(recSwB, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"demo320"}`)))
	if recSwB.Code != http.StatusOK {
		t.Fatalf("F03 switch B expected 200, got %d: %s", recSwB.Code, recSwB.Body.String())
	}
	// 若仍携带旧 A 摘要保存（未同步）-> 后端保护依然严格返回 400（绝不放宽保护！）
	bStaleA, _ := json.Marshal(draftCfg)
	recStaleA := httptest.NewRecorder()
	mux.ServeHTTP(recStaleA, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(bStaleA)))
	if recStaleA.Code != http.StatusBadRequest {
		t.Fatalf("F03 backend guard must still reject stale A sha with 400, got %d", recStaleA.Code)
	}
	// 同步 B 版本后保存 -> 200 且未保存编辑 0.68 完整保留
	var swBResp struct {
		ActiveModelID          string `json:"active_model_id"`
		ActiveModelSHA256      string `json:"active_model_sha256"`
		ActiveModelManifestSHA string `json:"active_model_manifest_sha256"`
		ConfigVersion          int    `json:"config_version"`
	}
	_ = json.Unmarshal(recSwB.Body.Bytes(), &swBResp)
	draftCfg.Detection.ActiveModelID = swBResp.ActiveModelID
	draftCfg.Detection.ActiveModelSHA256 = swBResp.ActiveModelSHA256
	draftCfg.Detection.ActiveModelManifestSHA256 = swBResp.ActiveModelManifestSHA
	draftCfg.ConfigVersion = swBResp.ConfigVersion
	bSaveB, _ := json.Marshal(draftCfg)
	recSaveB := httptest.NewRecorder()
	mux.ServeHTTP(recSaveB, httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(bSaveB)))
	if recSaveB.Code != http.StatusOK {
		t.Fatalf("F03 save after same-ID upgrade B expected 200, got %d: %s", recSaveB.Code, recSaveB.Body.String())
	}
	if srv.cfgStore.Get().Detection.ConfidenceThreshold != 0.68 {
		t.Fatalf("F03 unsaved confidence edit 0.68 lost after upgrade B")
	}
}

func TestF04_ModelSwitchLateSuccessAfterStatusFirstFailUnloadAndRolledBackFalse(t *testing.T) {
	wA := []byte("RKNN_F04_VERSION_A")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])
	wB := []byte("RKNN_F04_VERSION_B")
	sB := sha256.Sum256(wB)
	shaB := hex.EncodeToString(sB[:])

	var mu sync.Mutex
	runID := ""
	runSHA := ""
	runMSHA := ""
	runLoaded := false
	inProg := false
	unloadCalls := 0
	failUnload := false
	lateAfterStatus := false
	rejectNoRollback := false
	statusHitAfterTimeout := make(chan struct{}, 4)

	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "STATUS" {
			mu.Lock()
			id, sha, msha, loaded, prog := runID, runSHA, runMSHA, runLoaded, inProg
			isLate := lateAfterStatus
			mu.Unlock()
			if isLate && prog {
				select {
				case statusHitAfterTimeout <- struct{}{}:
				default:
				}
			}
			return map[string]any{
				"running": true, "model_loaded": loaded, "switch_in_progress": prog,
				"active_model_id": id, "active_model_sha256": sha, "active_model_manifest_sha256": msha,
			}
		}
		if cmd == "UNLOAD_MODEL" || strings.HasPrefix(cmd, "UNLOAD_MODEL ") {
			parts := strings.Fields(cmd)
			ulOpID := ""
			if len(parts) >= 2 {
				ulOpID = parts[1]
			}
			mu.Lock()
			unloadCalls++
			fail := failUnload
			curID := runID
			if !fail {
				runID = ""
				runSHA = ""
				runMSHA = ""
				runLoaded = false
			}
			mu.Unlock()
			if fail {
				return map[string]any{"ok": false, "op_id": ulOpID, "model_loaded": true, "active_model_id": curID, "error": "npu unload busy"}
			}
			return map[string]any{"ok": true, "op_id": ulOpID, "model_loaded": false, "active_model_id": "", "active_model_sha256": "", "active_model_manifest_sha256": ""}
		}
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			reqID, reqSHA, reqMSHA, reqOpID := parts[1], parts[2], "", ""
			if len(parts) >= 4 {
				reqMSHA = parts[3]
			}
			if len(parts) >= 5 {
				reqOpID = parts[4]
			}
			mu.Lock()
			isLate := lateAfterStatus
			isRejNoRB := rejectNoRollback
			mu.Unlock()
			if isRejNoRB && strings.EqualFold(reqSHA, shaB) {
				mu.Lock()
				runID, runSHA, runMSHA, runLoaded = "", "", "", false
				mu.Unlock()
				return map[string]any{
					"ok": false, "rolled_back": false, "model_loaded": false, "op_id": reqOpID,
					"active_model_id": "", "error": "B failed and A restore also failed",
				}
			}
			if isLate && strings.EqualFold(reqSHA, shaB) {
				// F04 精确故障注入：B 在切换超时 AND 紧接着的 STATUS 查询都结束后才真正生效！
				mu.Lock()
				inProg = true
				mu.Unlock()
				select {
				case <-statusHitAfterTimeout:
				case <-time.After(400 * time.Millisecond):
				}
				time.Sleep(120 * time.Millisecond)
				mu.Lock()
				runID, runSHA, runMSHA, runLoaded, inProg = reqID, reqSHA, reqMSHA, true, false
				mu.Unlock()
				return map[string]any{
					"ok": true, "model_loaded": true, "op_id": reqOpID,
					"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
				}
			}
			mu.Lock()
			runID, runSHA, runMSHA, runLoaded, inProg = reqID, reqSHA, reqMSHA, true, false
			mu.Unlock()
			return map[string]any{
				"ok": true, "status": "active", "model_loaded": true, "op_id": reqOpID,
				"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")
	srv.switchTimeout = 100 * time.Millisecond
	srv.reconcilePollMs = 30

	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "f04-model", Name: "vA", Arch: "yolov8",
		ModelFile: "model.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	_, _ = srv.modelStore.RegisterManifest(mA)
	_, _ = srv.modelStore.SaveWeightsStream("f04-model", bytes.NewReader(wA))

	// 场景 2a：首次激活 A（prevActive==""）时 confirmed_manifest.json 落盘失败 -> 必须向视觉端发送 UNLOAD_MODEL 回到空闲！
	confPath := filepath.Join(srv.modelStore.Dir(), "f04-model", "confirmed_manifest.json")
	if err := os.Mkdir(confPath, 0o750); err != nil {
		t.Fatalf("mkdir block confirmed_manifest: %v", err)
	}
	recFirstFail := httptest.NewRecorder()
	mux.ServeHTTP(recFirstFail, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"f04-model"}`)))
	if recFirstFail.Code != http.StatusInternalServerError {
		t.Fatalf("F04 first-time confirmed_manifest fail expected 500, got %d: %s", recFirstFail.Code, recFirstFail.Body.String())
	}
	mu.Lock()
	uCalls := unloadCalls
	loadedAfterFirstFail := runLoaded
	idAfterFirstFail := runID
	mu.Unlock()
	if uCalls < 1 || loadedAfterFirstFail || idAfterFirstFail != "" {
		t.Fatalf("F04 failed: first-time switch failure left vision loaded! unloadCalls=%d loaded=%v id=%q", uCalls, loadedAfterFirstFail, idAfterFirstFail)
	}

	// 场景 2b：首次激活失败且 UNLOAD_MODEL 也失败 -> 必须诚实返回 runtime_rollback_ok=false
	mu.Lock()
	failUnload = true
	mu.Unlock()
	recUnloadFail := httptest.NewRecorder()
	mux.ServeHTTP(recUnloadFail, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"f04-model"}`)))
	var unloadFailBody map[string]any
	_ = json.Unmarshal(recUnloadFail.Body.Bytes(), &unloadFailBody)
	if rtOK, _ := unloadFailBody["runtime_rollback_ok"].(bool); rtOK {
		t.Fatalf("F04 failed: reported runtime_rollback_ok=true when UNLOAD_MODEL failed: %s", recUnloadFail.Body.String())
	}
	mu.Lock()
	failUnload = false
	mu.Unlock()
	_ = os.RemoveAll(confPath)

	// 正常首次激活 A
	recActA := httptest.NewRecorder()
	mux.ServeHTTP(recActA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"f04-model"}`)))
	if recActA.Code != http.StatusOK {
		t.Fatalf("F04 activate A expected 200, got %d: %s", recActA.Code, recActA.Body.String())
	}

	// 上传候选 B
	mB := mA
	mB.Name = "vB"
	mB.SHA256 = shaB
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("f04-model", bytes.NewReader(wB))

	// 场景 1：B 在切换超时 AND 紧接着的 STATUS 查询都结束后才真正生效
	mu.Lock()
	lateAfterStatus = true
	mu.Unlock()
	recLate := httptest.NewRecorder()
	mux.ServeHTTP(recLate, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"f04-model"}`)))
	if recLate.Code != http.StatusServiceUnavailable {
		t.Fatalf("F04 late timeout expected 503, got %d: %s", recLate.Code, recLate.Body.String())
	}
	var lateBody map[string]any
	_ = json.Unmarshal(recLate.Body.Bytes(), &lateBody)
	if rtOK, _ := lateBody["runtime_rollback_ok"].(bool); rtOK {
		t.Fatalf("F04 failed: reported runtime_rollback_ok=true before slow B finished: %s", recLate.Body.String())
	}
	if rbSt, _ := lateBody["rollback_status"].(string); rbSt != "unconfirmed_reconciling" {
		t.Fatalf("F04 failed: expected rollback_status=unconfirmed_reconciling, got %q (%s)", rbSt, recLate.Body.String())
	}
	// 等待后台对账器捕获迟到的 B 并强制回退到 A！
	deadline := time.Now().Add(2 * time.Second)
	reconciledOK := false
	for time.Now().Before(deadline) {
		st := srv.getModelSwitchState()
		mu.Lock()
		curSHA := runSHA
		mu.Unlock()
		if st.Status == "reconciled_rolled_back" && st.LateSuccessCaught && st.RuntimeRollbackOK && strings.EqualFold(curSHA, shaA) {
			reconciledOK = true
			break
		}
		time.Sleep(35 * time.Millisecond)
	}
	if !reconciledOK {
		mu.Lock()
		curSHA := runSHA
		mu.Unlock()
		t.Fatalf("F04 failed: background reconciler did not catch late B and rollback to A (runSHA=%s state=%+v)", curSHA, srv.getModelSwitchState())
	}
	mu.Lock()
	lateAfterStatus = false
	mu.Unlock()

	// 场景 3：视觉端拒绝 B 且明确返回 rolled_back=false -> 禁止同时返回 runtime_rollback_ok=true！
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("f04-model", bytes.NewReader(wB))
	mu.Lock()
	rejectNoRollback = true
	mu.Unlock()
	recNoRB := httptest.NewRecorder()
	mux.ServeHTTP(recNoRB, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"f04-model"}`)))
	if recNoRB.Code != http.StatusBadRequest {
		t.Fatalf("F04 rolled_back=false expected 400, got %d: %s", recNoRB.Code, recNoRB.Body.String())
	}
	var noRBBody map[string]any
	_ = json.Unmarshal(recNoRB.Body.Bytes(), &noRBBody)
	rbFlag, _ := noRBBody["rolled_back"].(bool)
	rtOKFlag, _ := noRBBody["runtime_rollback_ok"].(bool)
	if rbFlag || rtOKFlag {
		t.Fatalf("F04 failed: vision returned rolled_back=false, control-api must NOT return rolled_back=%v runtime_rollback_ok=%v (%s)", rbFlag, rtOKFlag, recNoRB.Body.String())
	}
}

func TestF05_F06_ModelCommitCrashRecoveryLegacyMigrationAndSameWeightsClasses(t *testing.T) {
	wSame := []byte("RKNN_F05_F06_SAME_WEIGHTS_320")
	sSame := sha256.Sum256(wSame)
	shaSame := hex.EncodeToString(sSame[:])

	var mu sync.Mutex
	var lastSwitchMSHA string
	spoofOldMSHA := ""
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			reqID, reqSHA, reqMSHA, reqOpID := parts[1], parts[2], "", ""
			if len(parts) >= 4 {
				reqMSHA = parts[3]
			}
			if len(parts) >= 5 {
				reqOpID = parts[4]
			}
			mu.Lock()
			lastSwitchMSHA = reqMSHA
			spoof := spoofOldMSHA
			mu.Unlock()
			replyMSHA := reqMSHA
			if spoof != "" {
				replyMSHA = spoof
			}
			return map[string]any{
				"ok": true, "status": "active", "model_loaded": true, "op_id": reqOpID,
				"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": replyMSHA,
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")
	// 1. F06: 相同 ID demo320、相同权重 shaSame，先确认 classes=["person"]
	mPerson := models.Manifest{
		SchemaVersion: "1.0", ID: "demo320", Name: "DemoPerson", Arch: "yolov8",
		ModelFile: "demo320.rknn", SHA256: shaSame, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	bPerson, _ := json.Marshal(mPerson)
	recVal1 := httptest.NewRecorder()
	mux.ServeHTTP(recVal1, httptest.NewRequest(http.MethodPost, "/api/v1/models/validate", bytes.NewReader(bPerson)))
	if recVal1.Code != http.StatusOK {
		t.Fatalf("validate person: %d %s", recVal1.Code, recVal1.Body.String())
	}
	recUp1 := httptest.NewRecorder()
	mux.ServeHTTP(recUp1, httptest.NewRequest(http.MethodPost, "/api/v1/models/upload?model_id=demo320", bytes.NewReader(wSame)))
	if recUp1.Code != http.StatusOK {
		t.Fatalf("upload person: %d %s", recUp1.Code, recUp1.Body.String())
	}
	recSw1 := httptest.NewRecorder()
	mux.ServeHTTP(recSw1, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"demo320"}`)))
	if recSw1.Code != http.StatusOK {
		t.Fatalf("switch person: %d %s", recSw1.Code, recSw1.Body.String())
	}
	mshaPerson := srv.cfgStore.Get().Detection.ActiveModelManifestSHA256
	if mshaPerson == "" {
		t.Fatalf("expected non-empty active_model_manifest_sha256 for person")
	}

	// 同 ID + 同权重，仅修改类别表为 ["dog"]
	mDog := mPerson
	mDog.Name = "DemoDog"
	mDog.Classes = []string{"dog"}
	bDog, _ := json.Marshal(mDog)
	recVal2 := httptest.NewRecorder()
	mux.ServeHTTP(recVal2, httptest.NewRequest(http.MethodPost, "/api/v1/models/validate", bytes.NewReader(bDog)))
	if recVal2.Code != http.StatusOK {
		t.Fatalf("validate dog: %d %s", recVal2.Code, recVal2.Body.String())
	}
	recUp2 := httptest.NewRecorder()
	mux.ServeHTTP(recUp2, httptest.NewRequest(http.MethodPost, "/api/v1/models/upload?model_id=demo320", bytes.NewReader(wSame)))
	if recUp2.Code != http.StatusOK {
		t.Fatalf("upload dog: %d %s", recUp2.Code, recUp2.Body.String())
	}
	wantDogMSHA := models.CanonicalManifestSHA256(mDog)
	if wantDogMSHA == mshaPerson {
		t.Fatalf("F06 failed: person and dog have same canonical manifest sha256")
	}

	// 若视觉端错返回旧 mshaPerson -> Go 必须拒绝（400）！
	mu.Lock()
	spoofOldMSHA = mshaPerson
	mu.Unlock()
	recSpoof := httptest.NewRecorder()
	mux.ServeHTTP(recSpoof, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"demo320"}`)))
	if recSpoof.Code == http.StatusOK {
		t.Fatalf("F06 failed: Go accepted vision reply returning person manifest_sha256 when switching to dog")
	}
	mu.Lock()
	spoofOldMSHA = ""
	mu.Unlock()

	// 重新登记 dog 后正常切换 -> SWITCH_MODEL 收到 dog 的 manifest_sha256 且配置提交 dog！
	_, _ = srv.modelStore.RegisterManifest(mDog)
	_, _ = srv.modelStore.SaveWeightsStream("demo320", bytes.NewReader(wSame))
	recSw2 := httptest.NewRecorder()
	mux.ServeHTTP(recSw2, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"demo320"}`)))
	if recSw2.Code != http.StatusOK {
		t.Fatalf("F06 switch dog expected 200, got %d: %s", recSw2.Code, recSw2.Body.String())
	}
	mu.Lock()
	gotDogSwitchMSHA := lastSwitchMSHA
	mu.Unlock()
	if gotDogSwitchMSHA != wantDogMSHA || srv.cfgStore.Get().Detection.ActiveModelManifestSHA256 != wantDogMSHA {
		t.Fatalf("F06 failed: expected dog msha %s, got ipc=%s cfg=%s", wantDogMSHA, gotDogSwitchMSHA, srv.cfgStore.Get().Detection.ActiveModelManifestSHA256)
	}

	// 2. F05: 模拟“写完 B(dog) 的 confirmed_manifest.json 与 manifest.json 后，未写 config.json 即崩溃”
	// 把 config.json 设回 person(A)（代表最后一次完整提交），启动恢复 reconcileActiveModelOnStartup 必须把磁盘修复回 person！
	cfgBackA := srv.cfgStore.Get()
	cfgBackA.Detection.ActiveModelManifestSHA256 = mshaPerson
	if _, err := srv.cfgStore.UpdateAtomic(cfgBackA); err != nil {
		t.Fatalf("reset config to person: %v", err)
	}
	if err := srv.reconcileActiveModelOnStartup(); err != nil {
		t.Fatalf("F05 reconcileActiveModelOnStartup failed: %v", err)
	}
	recovered, _, err := srv.modelStore.VerifyConfirmedActive("demo320")
	if err != nil || recovered.ManifestSHA256 != mshaPerson || len(recovered.Classes) != 1 || recovered.Classes[0] != "person" {
		t.Fatalf("F05 failed: crash recovery did not restore last complete commit person: %+v err=%v", recovered, err)
	}
}

func TestF08_CrossRestartNetworkTxIDRejectedAndBaselinePreserved(t *testing.T) {
	srv1, mux1 := newTestServer(t, false, "", "", "")
	srv2, mux2 := newTestServer(t, false, "", "", "")
	srv1.applyEthFn = func(_ config.NetworkConfig) error { return nil }
	srv2.applyEthFn = func(_ config.NetworkConfig) error { return nil }

	// 实例 1（重启前）发起第一笔变更：host-before-restart
	c1 := srv1.cfgStore.Get()
	c1.Network.Hostname = "host-before-restart"
	_, _ = srv1.cfgStore.UpdateAtomic(c1)
	recApp1 := httptest.NewRecorder()
	mux1.ServeHTTP(recApp1, httptest.NewRequest(http.MethodPost, "/api/v1/network/apply", nil))
	if recApp1.Code != http.StatusOK {
		t.Fatalf("inst1 apply expected 200, got %d", recApp1.Code)
	}
	var st1 network.PendingState
	_ = json.Unmarshal(recApp1.Body.Bytes(), &st1)

	// 实例 2（重启后）发起第一笔不同变更：host-after-restart
	origBaseline2 := srv2.cfgStore.ConfirmedNetwork().Hostname
	c2 := srv2.cfgStore.Get()
	c2.Network.Hostname = "host-after-restart"
	_, _ = srv2.cfgStore.UpdateAtomic(c2)
	recApp2 := httptest.NewRecorder()
	mux2.ServeHTTP(recApp2, httptest.NewRequest(http.MethodPost, "/api/v1/network/apply", nil))
	if recApp2.Code != http.StatusOK {
		t.Fatalf("inst2 apply expected 200, got %d", recApp2.Code)
	}
	var st2 network.PendingState
	_ = json.Unmarshal(recApp2.Body.Bytes(), &st2)

	if st1.TxID == st2.TxID {
		t.Fatalf("F08 failed: restarted server reused first tx_id %q", st1.TxID)
	}

	// 向实例 2 提交实例 1 的旧 tx_id -> 必须 409 拒绝，绝不改实例 2 基线且保持倒计时 pending！
	recCross := httptest.NewRecorder()
	mux2.ServeHTTP(recCross, httptest.NewRequest(http.MethodPost, "/api/v1/network/confirm", strings.NewReader(`{"tx_id":"`+st1.TxID+`"}`)))
	if recCross.Code != http.StatusConflict {
		t.Fatalf("F08 failed: old instance tx_id %q accepted by new instance with HTTP %d: %s", st1.TxID, recCross.Code, recCross.Body.String())
	}
	if srv2.cfgStore.ConfirmedNetwork().Hostname != origBaseline2 {
		t.Fatalf("F08 failed: inst2 confirmed baseline changed to %q after rejecting old tx_id", srv2.cfgStore.ConfirmedNetwork().Hostname)
	}
	if !srv2.netGuard.Status().Pending || srv2.netGuard.Status().TxID != st2.TxID {
		t.Fatalf("F08 failed: inst2 guard countdown disturbed after rejecting old tx_id: %+v", srv2.netGuard.Status())
	}
}

func makeTinyTestJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode test jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestG01_ModelsConfirmedVsCandidateDiagnosticsTestImageAnd3TupleSwitchConflict(t *testing.T) {
	wA := []byte("RKNN_G01_CONFIRMED_A_320_RGB")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])
	wB := []byte("RKNN_G01_CANDIDATE_B_640_BGR")
	sB := sha256.Sum256(wB)
	shaB := hex.EncodeToString(sB[:])
	wC := []byte("RKNN_G01_CANDIDATE_C_320_CAT")
	sC := sha256.Sum256(wC)
	shaC := hex.EncodeToString(sC[:])

	var mu sync.Mutex
	runID, runSHA, runMSHA := "", "", ""
	runW, runH := 0, 0
	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "STATUS" {
			mu.Lock()
			id, sha, msha, w, h := runID, runSHA, runMSHA, runW, runH
			mu.Unlock()
			return map[string]any{
				"running": true, "vision_instance_id": "vis-g01", "model_loaded": id != "",
				"active_model_id": id, "active_model_sha256": sha, "active_model_manifest_sha256": msha,
				"model_input_width": float64(w), "model_input_height": float64(h),
			}
		}
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			reqID, reqSHA, reqMSHA, reqOp := parts[1], parts[2], parts[3], parts[4]
			mu.Lock()
			runID, runSHA, runMSHA = reqID, reqSHA, reqMSHA
			if strings.EqualFold(reqSHA, shaB) {
				runW, runH = 640, 640
			} else {
				runW, runH = 320, 320
			}
			mu.Unlock()
			return map[string]any{
				"ok": true, "status": "active", "model_loaded": true, "op_id": reqOp,
				"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")

	// 1. 激活并确认 A (demo320, 320x320 RGB, ["person"])
	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "demo320", Name: "DemoA-320", Arch: "yolov8",
		ModelFile: "demo320.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	regA, _ := srv.modelStore.RegisterManifest(mA)
	_, _ = srv.modelStore.SaveWeightsStream("demo320", bytes.NewReader(wA))
	mshaA := regA.ManifestSHA256
	recSwA := httptest.NewRecorder()
	mux.ServeHTTP(recSwA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch",
		strings.NewReader(`{"model_id":"demo320","sha256":"`+shaA+`","manifest_sha256":"`+mshaA+`"}`)))
	if recSwA.Code != http.StatusOK {
		t.Fatalf("G01 switch A expected 200, got %d: %s", recSwA.Code, recSwA.Body.String())
	}

	// 2. 同 ID 登记未切换候选 B (640x640 BGR, ["dog"])
	mB := mA
	mB.Name = "DemoB-640"
	mB.SHA256 = shaB
	mB.Input.Width = 640
	mB.Input.Height = 640
	mB.Input.ColorOrder = "BGR"
	mB.Classes = []string{"dog"}
	regB, _ := srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("demo320", bytes.NewReader(wB))
	mshaB := regB.ManifestSHA256

	// 2a. GET /api/v1/models 必须把已确认生效 A 放在 active_model，把候选 B 标为 is_active_version=false
	recModels := httptest.NewRecorder()
	mux.ServeHTTP(recModels, httptest.NewRequest(http.MethodGet, "/api/v1/models", nil))
	if recModels.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/models expected 200, got %d", recModels.Code)
	}
	var modelsResp struct {
		ActiveModel     *models.Manifest `json:"active_model"`
		ActiveModelID   string           `json:"active_model_id"`
		ActiveModelSHA  string           `json:"active_model_sha256"`
		ActiveModelMSHA string           `json:"active_model_manifest_sha256"`
		Models          []struct {
			models.Manifest
			IsActiveVersion bool `json:"is_active_version"`
		} `json:"models"`
	}
	if err := json.Unmarshal(recModels.Body.Bytes(), &modelsResp); err != nil {
		t.Fatalf("decode /api/v1/models: %v", err)
	}
	if modelsResp.ActiveModel == nil || modelsResp.ActiveModel.Input.Width != 320 || modelsResp.ActiveModel.Input.ColorOrder != "RGB" ||
		len(modelsResp.ActiveModel.Classes) != 1 || modelsResp.ActiveModel.Classes[0] != "person" ||
		!strings.EqualFold(modelsResp.ActiveModel.SHA256, shaA) || modelsResp.ActiveModel.ManifestSHA256 != mshaA {
		t.Fatalf("G01 failed: active_model did not return confirmed A (320 RGB person): %+v", modelsResp.ActiveModel)
	}
	if len(modelsResp.Models) != 1 || modelsResp.Models[0].IsActiveVersion ||
		modelsResp.Models[0].Input.Width != 640 || modelsResp.Models[0].ManifestSHA256 != mshaB {
		t.Fatalf("G01 failed: candidate B in models list must have is_active_version=false and B metadata: %+v", modelsResp.Models)
	}

	// 2b. POST /api/v1/models/test-image 必须报告已确认 A (320x320 RGB)，绝不可泄露未切换候选 B (640x640 BGR)！
	recImg := httptest.NewRecorder()
	mux.ServeHTTP(recImg, httptest.NewRequest(http.MethodPost, "/api/v1/models/test-image", bytes.NewReader(makeTinyTestJPEG(t))))
	if recImg.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/models/test-image expected 200, got %d: %s", recImg.Code, recImg.Body.String())
	}
	var imgResp struct {
		Model map[string]any `json:"model"`
	}
	_ = json.Unmarshal(recImg.Body.Bytes(), &imgResp)
	if imgResp.Model["input"] != "320x320 RGB" || imgResp.Model["active_model_manifest_sha256"] != mshaA {
		t.Fatalf("G01 failed: /models/test-image leaked candidate B instead of confirmed A: %+v", imgResp.Model)
	}

	// 2c. GET /api/v1/feedback/diagnostic-bundle 必须报告已确认 A (320x320 RGB uint8)！
	recDiag := httptest.NewRecorder()
	mux.ServeHTTP(recDiag, httptest.NewRequest(http.MethodGet, "/api/v1/feedback/diagnostic-bundle", nil))
	if recDiag.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/feedback/diagnostic-bundle expected 200, got %d", recDiag.Code)
	}
	var diagResp struct {
		Diagnostics map[string]any `json:"diagnostics"`
	}
	_ = json.Unmarshal(recDiag.Body.Bytes(), &diagResp)
	if diagResp.Diagnostics["model_input"] != "320x320 RGB uint8" || diagResp.Diagnostics["active_model_manifest_sha256"] != mshaA {
		t.Fatalf("G01 failed: diagnostic-bundle leaked candidate B instead of confirmed A: %+v", diagResp.Diagnostics)
	}

	// 3. 页面 B 把同 ID 候选更新为 C，随后页面 A 仍提交 B 的三元组 -> 必须 409 Conflict，绝不可静默切换到 C！
	mC := mA
	mC.Name = "DemoC-Cat"
	mC.SHA256 = shaC
	mC.Classes = []string{"cat"}
	regC, _ := srv.modelStore.RegisterManifest(mC)
	_, _ = srv.modelStore.SaveWeightsStream("demo320", bytes.NewReader(wC))
	mshaC := regC.ManifestSHA256

	recConflict := httptest.NewRecorder()
	mux.ServeHTTP(recConflict, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch",
		strings.NewReader(`{"model_id":"demo320","sha256":"`+shaB+`","manifest_sha256":"`+mshaB+`"}`)))
	if recConflict.Code != http.StatusConflict {
		t.Fatalf("G01 failed: stale candidate B switch after C upload expected 409, got %d: %s", recConflict.Code, recConflict.Body.String())
	}
	if srv.cfgStore.Get().Detection.ActiveModelManifestSHA256 != mshaA {
		t.Fatalf("G01 failed: config silently switched away from A after 409 conflict")
	}

	// 仅传 sha256 缺 manifest_sha256 -> 必须 400（绝不静默忽略版本约束）
	recPartial := httptest.NewRecorder()
	mux.ServeHTTP(recPartial, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch",
		strings.NewReader(`{"model_id":"demo320","sha256":"`+shaC+`"}`)))
	if recPartial.Code != http.StatusBadRequest {
		t.Fatalf("G01 failed: partial version spec expected 400, got %d: %s", recPartial.Code, recPartial.Body.String())
	}

	// 携带 C 的完整三元组切换 -> 200 成功
	recSwC := httptest.NewRecorder()
	mux.ServeHTTP(recSwC, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch",
		strings.NewReader(`{"model_id":"demo320","sha256":"`+shaC+`","manifest_sha256":"`+mshaC+`"}`)))
	if recSwC.Code != http.StatusOK || srv.cfgStore.Get().Detection.ActiveModelManifestSHA256 != mshaC {
		t.Fatalf("G01 switch C expected 200, got %d: %s", recSwC.Code, recSwC.Body.String())
	}

	// 4. 同权重、同 320x320，仅改类别 cat -> bird -> GET /models 仍把 bird 标为非生效版本并允许精确切换！
	mBird := mC
	mBird.Name = "DemoC-Bird"
	mBird.Classes = []string{"bird"}
	regBird, _ := srv.modelStore.RegisterManifest(mBird)
	mshaBird := regBird.ManifestSHA256
	recModels2 := httptest.NewRecorder()
	mux.ServeHTTP(recModels2, httptest.NewRequest(http.MethodGet, "/api/v1/models", nil))
	var mResp2 struct {
		ActiveModel *models.Manifest `json:"active_model"`
		Models      []struct {
			models.Manifest
			IsActiveVersion bool `json:"is_active_version"`
		} `json:"models"`
	}
	_ = json.Unmarshal(recModels2.Body.Bytes(), &mResp2)
	if mResp2.ActiveModel == nil || mResp2.ActiveModel.Classes[0] != "cat" ||
		len(mResp2.Models) != 1 || mResp2.Models[0].IsActiveVersion || mResp2.Models[0].Classes[0] != "bird" {
		t.Fatalf("G01 same-weight class change not separated: active=%+v list=%+v", mResp2.ActiveModel, mResp2.Models)
	}
	recSwBird := httptest.NewRecorder()
	mux.ServeHTTP(recSwBird, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch",
		strings.NewReader(`{"model_id":"demo320","sha256":"`+shaC+`","manifest_sha256":"`+mshaBird+`"}`)))
	if recSwBird.Code != http.StatusOK || srv.cfgStore.Get().Detection.ActiveModelManifestSHA256 != mshaBird {
		t.Fatalf("G01 same-weight class upgrade bird expected 200, got %d: %s", recSwBird.Code, recSwBird.Body.String())
	}
}

func TestG02_StageRevisionFailBeforeTrialAndPostTrialRollbackNoStuckSwitching(t *testing.T) {
	wA := []byte("RKNN_G02_VERSION_A")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])
	wB := []byte("RKNN_G02_VERSION_B")
	sB := sha256.Sum256(wB)
	shaB := hex.EncodeToString(sB[:])

	var mu sync.Mutex
	runID, runSHA, runMSHA := "", "", ""
	switchBCalls := 0
	failNextRollbackA := false

	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "STATUS" {
			mu.Lock()
			id, sha, msha := runID, runSHA, runMSHA
			mu.Unlock()
			return map[string]any{
				"running": true, "vision_instance_id": "vis-g02", "model_loaded": id != "",
				"active_model_id": id, "active_model_sha256": sha, "active_model_manifest_sha256": msha,
			}
		}
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			reqID, reqSHA, reqMSHA, reqOp := parts[1], parts[2], parts[3], parts[4]
			mu.Lock()
			if strings.EqualFold(reqSHA, shaB) {
				switchBCalls++
			}
			if strings.EqualFold(reqSHA, shaA) && failNextRollbackA {
				failNextRollbackA = false
				mu.Unlock()
				return map[string]any{"ok": false, "op_id": reqOp, "error": "transient rollback ipc failure"}
			}
			runID, runSHA, runMSHA = reqID, reqSHA, reqMSHA
			mu.Unlock()
			return map[string]any{
				"ok": true, "status": "active", "model_loaded": true, "op_id": reqOp,
				"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")
	srv.reconcilePollMs = 25

	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "g02-model", Name: "G02-A", Arch: "yolov8",
		ModelFile: "model.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	regA, _ := srv.modelStore.RegisterManifest(mA)
	_, _ = srv.modelStore.SaveWeightsStream("g02-model", bytes.NewReader(wA))
	mshaA := regA.ManifestSHA256
	recA := httptest.NewRecorder()
	mux.ServeHTTP(recA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g02-model"}`)))
	if recA.Code != http.StatusOK {
		t.Fatalf("G02 activate A expected 200, got %d: %s", recA.Code, recA.Body.String())
	}

	mB := mA
	mB.Name = "G02-B"
	mB.SHA256 = shaB
	_, _ = srv.modelStore.RegisterManifest(mB)
	_, _ = srv.modelStore.SaveWeightsStream("g02-model", bytes.NewReader(wB))

	// 子场景 1（精确复现 G02）：把 revisions/<mshaA>/manifest.json.tmp 置为目录 -> StageConfirmedRevision 在试跑 B 前失败！
	revTmpDir := filepath.Join(srv.modelStore.Dir(), "g02-model", "revisions", mshaA, "manifest.json.tmp")
	if err := os.MkdirAll(revTmpDir, 0o750); err != nil {
		t.Fatalf("mkdir revTmpDir: %v", err)
	}
	recStageFail := httptest.NewRecorder()
	mux.ServeHTTP(recStageFail, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g02-model"}`)))
	if recStageFail.Code != http.StatusInternalServerError {
		t.Fatalf("G02 StageConfirmedRevision failure expected 500, got %d: %s", recStageFail.Code, recStageFail.Body.String())
	}
	var stageResp map[string]any
	_ = json.Unmarshal(recStageFail.Body.Bytes(), &stageResp)
	if stageResp["rollback_status"] != "not_started_preserved" || stageResp["runtime_rollback_ok"] != true {
		t.Fatalf("G02 expected not_started_preserved & runtime_rollback_ok=true, got %+v", stageResp)
	}
	mu.Lock()
	bCalls := switchBCalls
	curSHA1 := runSHA
	mu.Unlock()
	if bCalls != 0 || !strings.EqualFold(curSHA1, shaA) {
		t.Fatalf("G02 failed: B should NOT have been sent to vision when pre-trial staging failed (bCalls=%d runSHA=%s)", bCalls, curSHA1)
	}
	// /api/v1/status 与 /api/v1/models 绝不可残留 switching！
	for _, ep := range []string{"/api/v1/status", "/api/v1/models"} {
		recChk := httptest.NewRecorder()
		mux.ServeHTTP(recChk, httptest.NewRequest(http.MethodGet, ep, nil))
		var body struct {
			ModelSwitch ModelSwitchState `json:"model_switch"`
		}
		_ = json.Unmarshal(recChk.Body.Bytes(), &body)
		if body.ModelSwitch.Status != "idle" || body.ModelSwitch.ReconcilerActive {
			t.Fatalf("G02 failed: %s left residual model_switch=%+v", ep, body.ModelSwitch)
		}
	}
	_ = os.RemoveAll(revTmpDir)

	// 子场景 2：试跑 B 成功后 CommitConfirmedManifest 失败 + 首次补偿回退 A 也失败 -> 必须转入 unconfirmed_reconciling 并真正启动对账器把视觉拉回 A，绝不卡在 switching！
	confPath := filepath.Join(srv.modelStore.Dir(), "g02-model", "confirmed_manifest.json")
	origConf, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read confirmed_manifest: %v", err)
	}
	_ = os.Remove(confPath)
	if err := os.Mkdir(confPath, 0o750); err != nil {
		t.Fatalf("mkdir blocking confirmed_manifest: %v", err)
	}
	mu.Lock()
	failNextRollbackA = true
	mu.Unlock()
	recPostFail := httptest.NewRecorder()
	mux.ServeHTTP(recPostFail, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g02-model"}`)))
	if recPostFail.Code != http.StatusInternalServerError {
		t.Fatalf("G02 post-trial commit fail expected 500, got %d: %s", recPostFail.Code, recPostFail.Body.String())
	}
	var pfBody map[string]any
	_ = json.Unmarshal(recPostFail.Body.Bytes(), &pfBody)
	if pfBody["rollback_status"] != "unconfirmed_reconciling" || pfBody["runtime_rollback_ok"] != false {
		t.Fatalf("G02 post-trial rollback-fail expected unconfirmed_reconciling & runtime_rollback_ok=false, got %+v", pfBody)
	}
	if curSt := srv.getModelSwitchState(); curSt.Status == "switching" {
		t.Fatalf("G02 failed: model_switch stuck in switching after post-trial failure: %+v", curSt)
	}
	// 等待后台对账器在下一轮把视觉端从 B 拉回 A 并收敛为 reconciled_rolled_back
	deadline := time.Now().Add(2 * time.Second)
	recovered := false
	for time.Now().Before(deadline) {
		st := srv.getModelSwitchState()
		mu.Lock()
		cSHA := runSHA
		mu.Unlock()
		if st.Status == "reconciled_rolled_back" && st.RuntimeRollbackOK && !st.ReconcilerActive && strings.EqualFold(cSHA, shaA) {
			recovered = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !recovered {
		t.Fatalf("G02 failed: reconciler did not recover vision to A after transient rollback failure: state=%+v", srv.getModelSwitchState())
	}
	_ = os.RemoveAll(confPath)
	_ = os.WriteFile(confPath, origConf, 0o640)
}

func TestG03_LateSwitch1280msWithoutInProg4200msPastWindowRestartAndSerialStatusTimeout(t *testing.T) {
	wA := []byte("RKNN_G03_VERSION_A")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])
	wB := []byte("RKNN_G03_VERSION_B_SLOW")
	sB := sha256.Sum256(wB)
	shaB := hex.EncodeToString(sB[:])

	makeManifest := func(name, sha string) models.Manifest {
		return models.Manifest{
			SchemaVersion: "1.0", ID: "g03-model", Name: name, Arch: "yolov8",
			ModelFile: "model.rknn", SHA256: sha, TargetPlatform: "rk3588",
			Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
			Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
			DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
		}
	}

	// 子场景 1: 1280ms 迟到成功，且期间 STATUS 仅回报旧 A + 旧 op_id + switch_in_progress=false（验证彻底移除 800ms 宽限早退！）
	t.Run("1280ms_without_in_prog_no_800ms_grace_exit", func(t *testing.T) {
		var mu sync.Mutex
		runID, runSHA, runMSHA, lastOp := "", "", "", ""
		vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
			if cmd == "STATUS" {
				mu.Lock()
				id, sha, msha, lop := runID, runSHA, runMSHA, lastOp
				mu.Unlock()
				return map[string]any{
					"running": true, "vision_instance_id": "vis-g03-1", "model_loaded": id != "",
					"switch_in_progress": false, "last_switch_op_id": lop, "last_switch_outcome": "succeeded",
					"active_model_id": id, "active_model_sha256": sha, "active_model_manifest_sha256": msha,
				}
			}
			if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
				parts := strings.Fields(cmd)
				reqID, reqSHA, reqMSHA, reqOp := parts[1], parts[2], parts[3], parts[4]
				if strings.EqualFold(reqSHA, shaB) {
					// 模拟耗时 1280ms（跨越旧版 800ms 宽限窗！）且期间不设置 switch_in_progress=true
					time.Sleep(1280 * time.Millisecond)
					mu.Lock()
					runID, runSHA, runMSHA, lastOp = reqID, reqSHA, reqMSHA, reqOp
					mu.Unlock()
					return map[string]any{
						"ok": true, "model_loaded": true, "op_id": reqOp,
						"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
					}
				}
				mu.Lock()
				runID, runSHA, runMSHA, lastOp = reqID, reqSHA, reqMSHA, reqOp
				mu.Unlock()
				return map[string]any{
					"ok": true, "status": "active", "model_loaded": true, "op_id": reqOp,
					"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
				}
			}
			return map[string]any{"ok": true}
		})
		defer stopV()

		srv, mux := newTestServer(t, false, "", vSock, "")
		srv.switchTimeout = 100 * time.Millisecond
		srv.reconcilePollMs = 30
		srv.reconcileSlowMs = 60

		_, _ = srv.modelStore.RegisterManifest(makeManifest("vA", shaA))
		_, _ = srv.modelStore.SaveWeightsStream("g03-model", bytes.NewReader(wA))
		recA := httptest.NewRecorder()
		mux.ServeHTTP(recA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g03-model"}`)))
		if recA.Code != http.StatusOK {
			t.Fatalf("activate A: %d %s", recA.Code, recA.Body.String())
		}

		_, _ = srv.modelStore.RegisterManifest(makeManifest("vB", shaB))
		_, _ = srv.modelStore.SaveWeightsStream("g03-model", bytes.NewReader(wB))
		recB := httptest.NewRecorder()
		mux.ServeHTTP(recB, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g03-model"}`)))
		if recB.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 on slow B timeout, got %d", recB.Code)
		}

		// 在 950ms 时刻（超过旧版 800ms 宽限窗，B 尚未完成）：对账器必须仍在 unconfirmed_reconciling，绝不可提前收敛！
		time.Sleep(850 * time.Millisecond)
		midSt := srv.getModelSwitchState()
		if midSt.Status != "unconfirmed_reconciling" || !midSt.ReconcilerActive {
			t.Fatalf("G03 failed: reconciler exited prematurely before 1280ms late B finished: %+v", midSt)
		}

		deadline := time.Now().Add(2500 * time.Millisecond)
		ok := false
		for time.Now().Before(deadline) {
			st := srv.getModelSwitchState()
			mu.Lock()
			cSHA := runSHA
			mu.Unlock()
			if st.Status == "reconciled_rolled_back" && st.LateSuccessCaught && st.RuntimeRollbackOK && strings.EqualFold(cSHA, shaA) {
				ok = true
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		if !ok {
			mu.Lock()
			cSHA := runSHA
			mu.Unlock()
			t.Fatalf("G03 failed: 1280ms late B without switch_in_progress took over vision! runSHA=%s state=%+v", cSHA, srv.getModelSwitchState())
		}
	})

	// 子场景 2: 4200ms 迟到成功（超过 3s 高频窗！验证切入低频持久对账后绝不放弃，仍把 B 拉回 A！）
	t.Run("4200ms_past_3s_window_low_freq_still_catches", func(t *testing.T) {
		var mu sync.Mutex
		runID, runSHA, runMSHA, lastOp := "", "", "", ""
		inProg := false
		vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
			if cmd == "STATUS" {
				mu.Lock()
				id, sha, msha, lop, prog := runID, runSHA, runMSHA, lastOp, inProg
				mu.Unlock()
				return map[string]any{
					"running": true, "vision_instance_id": "vis-g03-2", "model_loaded": id != "",
					"switch_in_progress": prog, "last_switch_op_id": lop,
					"active_model_id": id, "active_model_sha256": sha, "active_model_manifest_sha256": msha,
				}
			}
			if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
				parts := strings.Fields(cmd)
				reqID, reqSHA, reqMSHA, reqOp := parts[1], parts[2], parts[3], parts[4]
				if strings.EqualFold(reqSHA, shaB) {
					mu.Lock()
					inProg = true
					lastOp = reqOp
					mu.Unlock()
					time.Sleep(4200 * time.Millisecond)
					mu.Lock()
					runID, runSHA, runMSHA, inProg = reqID, reqSHA, reqMSHA, false
					mu.Unlock()
					return map[string]any{
						"ok": true, "model_loaded": true, "op_id": reqOp,
						"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
					}
				}
				mu.Lock()
				runID, runSHA, runMSHA, lastOp, inProg = reqID, reqSHA, reqMSHA, reqOp, false
				mu.Unlock()
				return map[string]any{
					"ok": true, "status": "active", "model_loaded": true, "op_id": reqOp,
					"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
				}
			}
			return map[string]any{"ok": true}
		})
		defer stopV()

		srv, mux := newTestServer(t, false, "", vSock, "")
		srv.switchTimeout = 100 * time.Millisecond
		srv.reconcilePollMs = 40
		srv.reconcileSlowMs = 80

		_, _ = srv.modelStore.RegisterManifest(makeManifest("vA", shaA))
		_, _ = srv.modelStore.SaveWeightsStream("g03-model", bytes.NewReader(wA))
		recA := httptest.NewRecorder()
		mux.ServeHTTP(recA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g03-model"}`)))
		if recA.Code != http.StatusOK {
			t.Fatalf("activate A: %d", recA.Code)
		}
		_, _ = srv.modelStore.RegisterManifest(makeManifest("vB", shaB))
		_, _ = srv.modelStore.SaveWeightsStream("g03-model", bytes.NewReader(wB))
		recB := httptest.NewRecorder()
		mux.ServeHTTP(recB, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g03-model"}`)))
		if recB.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", recB.Code)
		}

		// 在 3.2s 后检查应已转入 low_freq 持久对账，绝不退出；同时并发发起新切换应被 409 拒绝并保持对账器
		time.Sleep(3250 * time.Millisecond)
		slowSt := srv.getModelSwitchState()
		if slowSt.Status != "unconfirmed_reconciling" || !slowSt.ReconcilerActive || slowSt.ReconcilePhase != "low_freq" {
			t.Fatalf("G03 failed: expected active low_freq reconciler after 3s window, got %+v", slowSt)
		}
		recBusy := httptest.NewRecorder()
		mux.ServeHTTP(recBusy, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g03-model"}`)))
		if recBusy.Code != http.StatusConflict {
			t.Fatalf("G03 failed: concurrent switch while switch_in_progress=true expected 409, got %d: %s", recBusy.Code, recBusy.Body.String())
		}

		deadline := time.Now().Add(3 * time.Second)
		ok := false
		for time.Now().Before(deadline) {
			st := srv.getModelSwitchState()
			mu.Lock()
			cSHA := runSHA
			mu.Unlock()
			if st.Status == "reconciled_rolled_back" && st.LateSuccessCaught && st.RuntimeRollbackOK && strings.EqualFold(cSHA, shaA) {
				ok = true
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
		if !ok {
			mu.Lock()
			cSHA := runSHA
			mu.Unlock()
			t.Fatalf("G03 failed: 4200ms late B past 3s window was NOT caught! runSHA=%s state=%+v", cSHA, srv.getModelSwitchState())
		}
	})

	// 子场景 3: 视觉重启换实例收敛 + 控制面重启后通过 pending_model_switch.json 恢复对账 + 串行 IPC STATUS 超时不早退
	t.Run("vision_restart_control_restart_and_serial_status_timeout", func(t *testing.T) {
		var mu sync.Mutex
		runID, runSHA, runMSHA, lastOp := "", "", "", ""
		visInst := "vis-g03-inst-1"
		inProg := false
		blockStatus := false
		releaseLateB := make(chan struct{})

		vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
			if cmd == "STATUS" {
				mu.Lock()
				blk := blockStatus
				mu.Unlock()
				if blk {
					// 模拟串行单线程 IPC 在 B 试跑期间阻塞 STATUS 超过 350ms 导致控制面查询超时
					time.Sleep(420 * time.Millisecond)
				}
				mu.Lock()
				id, sha, msha, lop, prog, inst := runID, runSHA, runMSHA, lastOp, inProg, visInst
				mu.Unlock()
				return map[string]any{
					"running": true, "vision_instance_id": inst, "model_loaded": id != "",
					"switch_in_progress": prog, "last_switch_op_id": lop,
					"active_model_id": id, "active_model_sha256": sha, "active_model_manifest_sha256": msha,
				}
			}
			if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
				parts := strings.Fields(cmd)
				reqID, reqSHA, reqMSHA, reqOp := parts[1], parts[2], parts[3], parts[4]
				if strings.EqualFold(reqSHA, shaB) {
					mu.Lock()
					inProg = true
					lastOp = reqOp
					mu.Unlock()
					<-releaseLateB
					mu.Lock()
					runID, runSHA, runMSHA, inProg, blockStatus = reqID, reqSHA, reqMSHA, false, false
					mu.Unlock()
					return map[string]any{
						"ok": true, "model_loaded": true, "op_id": reqOp,
						"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
					}
				}
				mu.Lock()
				runID, runSHA, runMSHA, lastOp, inProg = reqID, reqSHA, reqMSHA, reqOp, false
				mu.Unlock()
				return map[string]any{
					"ok": true, "status": "active", "model_loaded": true, "op_id": reqOp,
					"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
				}
			}
			return map[string]any{"ok": true}
		})
		defer stopV()

		srv1, mux1 := newTestServer(t, false, "", vSock, "")
		srv1.switchTimeout = 100 * time.Millisecond
		srv1.reconcilePollMs = 30
		srv1.reconcileSlowMs = 60

		_, _ = srv1.modelStore.RegisterManifest(makeManifest("vA", shaA))
		_, _ = srv1.modelStore.SaveWeightsStream("g03-model", bytes.NewReader(wA))
		recA := httptest.NewRecorder()
		mux1.ServeHTTP(recA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g03-model"}`)))
		if recA.Code != http.StatusOK {
			t.Fatalf("activate A: %d", recA.Code)
		}

		// 3a: 触发超时且串行 IPC STATUS 超时，然后模拟控制面重启 (关闭 srv1 -> 新建 srv2 共享配置与模型目录)
		_, _ = srv1.modelStore.RegisterManifest(makeManifest("vB", shaB))
		_, _ = srv1.modelStore.SaveWeightsStream("g03-model", bytes.NewReader(wB))
		mu.Lock()
		blockStatus = true
		mu.Unlock()
		recB := httptest.NewRecorder()
		mux1.ServeHTTP(recB, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g03-model"}`)))
		if recB.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", recB.Code)
		}
		if _, err := os.Stat(srv1.pendingSwitchPath()); err != nil {
			t.Fatalf("G03 failed: pending_model_switch.json not persisted on unconfirmed timeout: %v", err)
		}
		srv1.Close()

		// 重启后的新控制实例 srv2 继承相同持久化目录，调用 reconcileActiveModelOnStartup()
		srv2 := &Server{
			cfgStore:        srv1.cfgStore,
			authMgr:         srv1.authMgr,
			modelStore:      srv1.modelStore,
			logBuf:          srv1.logBuf,
			visionSock:      vSock,
			switchTimeout:   100 * time.Millisecond,
			reconcilePollMs: 30,
			reconcileSlowMs: 60,
			startTime:       time.Now(),
		}
		t.Cleanup(srv2.Close)
		if err := srv2.reconcileActiveModelOnStartup(); err != nil {
			t.Fatalf("srv2 reconcileActiveModelOnStartup: %v", err)
		}
		// 放行迟到 B -> 重启后的 srv2 必须捕获迟到 B、拉回 A 并清理 pending_model_switch.json！
		close(releaseLateB)
		deadline := time.Now().Add(3 * time.Second)
		recovered := false
		for time.Now().Before(deadline) {
			st := srv2.getModelSwitchState()
			mu.Lock()
			cSHA := runSHA
			mu.Unlock()
			if st.Status == "reconciled_rolled_back" && st.LateSuccessCaught && st.RuntimeRollbackOK && strings.EqualFold(cSHA, shaA) {
				recovered = true
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		if !recovered {
			t.Fatalf("G03 failed: restarted control-api did not catch late B via pending_model_switch.json: state=%+v", srv2.getModelSwitchState())
		}
		if _, err := os.Stat(srv2.pendingSwitchPath()); !os.IsNotExist(err) {
			t.Fatalf("G03 failed: pending_model_switch.json not cleared after convergence")
		}

		// 3b: 视觉进程重启（vision_instance_id 变更且已对齐 A）-> 对账器自动收敛
		stRestart := ModelSwitchState{
			Status:                  "unconfirmed_reconciling",
			OpID:                    srv2.newSwitchOpID(),
			TargetModelID:           "g03-model",
			TargetSHA256:            shaB,
			ExpectedModelID:         "g03-model",
			ExpectedSHA256:          shaA,
			InitialVisionInstanceID: "vis-g03-inst-1",
			ReconcilerActive:        true,
			ReconcilePhase:          "fast",
		}
		srv2.setModelSwitchState(stRestart)
		go srv2.startSwitchReconciler(stRestart.OpID)
		time.Sleep(80 * time.Millisecond)
		mu.Lock()
		visInst = "vis-g03-inst-2-restarted"
		inProg = false
		mu.Unlock()
		deadline2 := time.Now().Add(2 * time.Second)
		convInst := false
		for time.Now().Before(deadline2) {
			st := srv2.getModelSwitchState()
			if st.Status == "reconciled_rolled_back" && st.RuntimeRollbackOK && !st.ReconcilerActive {
				convInst = true
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		if !convInst {
			t.Fatalf("G03 failed: vision restart (new vision_instance_id on A) did not converge reconciler: %+v", srv2.getModelSwitchState())
		}
	})
}

func TestG04_RejectsContradictoryMalformedSwitchAndBadCompensationReceipts(t *testing.T) {
	wA := []byte("RKNN_G04_VERSION_A")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])
	wB := []byte("RKNN_G04_VERSION_B")
	sB := sha256.Sum256(wB)
	shaB := hex.EncodeToString(sB[:])

	var mu sync.Mutex
	runID, runSHA, runMSHA := "", "", ""
	caseMode := "normal" // normal | loaded_false | wrong_op | wrong_type | drift_bad_comp_op_once
	compCalls := 0
	badCompOnce := false

	vSock, stopV := startMockUnixIPC(t, func(cmd string) map[string]any {
		if cmd == "STATUS" {
			mu.Lock()
			id, sha, msha := runID, runSHA, runMSHA
			mu.Unlock()
			return map[string]any{
				"running": true, "vision_instance_id": "vis-g04", "model_loaded": id != "",
				"active_model_id": id, "active_model_sha256": sha, "active_model_manifest_sha256": msha,
			}
		}
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			reqID, reqSHA, reqMSHA, reqOp := parts[1], parts[2], parts[3], parts[4]
			mu.Lock()
			cm := caseMode
			if strings.EqualFold(reqSHA, shaA) && runSHA != "" {
				compCalls++
				if badCompOnce {
					badCompOnce = false
					mu.Unlock()
					// 补偿回退返回错配 op_id -> 控制面绝不可误报 runtime_rollback_ok=true！
					return map[string]any{
						"ok": true, "model_loaded": true, "op_id": "stale-comp-op",
						"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
					}
				}
			}
			mu.Unlock()

			if strings.EqualFold(reqSHA, shaB) {
				switch cm {
				case "loaded_false":
					// 矛盾回执：ok=true 但 model_loaded=false，同时运行态仍保持 A！
					return map[string]any{
						"ok": true, "model_loaded": false, "op_id": reqOp,
						"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
					}
				case "wrong_op":
					return map[string]any{
						"ok": true, "model_loaded": true, "op_id": "mismatched-op-id",
						"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
					}
				case "wrong_type":
					return map[string]any{
						"ok": true, "model_loaded": "true", "op_id": reqOp,
						"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
					}
				case "drift_bad_comp_op_once":
					// 视觉端实际切到了 B，却回传缺 model_loaded 的残缺 ok=true 回执
					mu.Lock()
					runID, runSHA, runMSHA = reqID, reqSHA, reqMSHA
					badCompOnce = true
					mu.Unlock()
					return map[string]any{
						"ok": true, "op_id": reqOp,
						"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
					}
				}
			}
			mu.Lock()
			runID, runSHA, runMSHA = reqID, reqSHA, reqMSHA
			mu.Unlock()
			return map[string]any{
				"ok": true, "status": "active", "model_loaded": true, "op_id": reqOp,
				"active_model_id": reqID, "active_model_sha256": reqSHA, "active_model_manifest_sha256": reqMSHA,
			}
		}
		return map[string]any{"ok": true}
	})
	defer stopV()

	srv, mux := newTestServer(t, false, "", vSock, "")
	srv.reconcilePollMs = 25

	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "g04-model", Name: "G04-A", Arch: "yolov8",
		ModelFile: "model.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	_, _ = srv.modelStore.RegisterManifest(mA)
	_, _ = srv.modelStore.SaveWeightsStream("g04-model", bytes.NewReader(wA))
	recA := httptest.NewRecorder()
	mux.ServeHTTP(recA, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g04-model"}`)))
	if recA.Code != http.StatusOK {
		t.Fatalf("G04 activate A expected 200, got %d: %s", recA.Code, recA.Body.String())
	}

	mB := mA
	mB.Name = "G04-B"
	mB.SHA256 = shaB
	registerB := func() {
		_, _ = srv.modelStore.RegisterManifest(mB)
		_, _ = srv.modelStore.SaveWeightsStream("g04-model", bytes.NewReader(wB))
	}

	// 1. ok=true 但 model_loaded=false，STATUS 证实仍在 A -> 拒绝 (400)、不盲目覆盖 (compCalls==0)、标记 verified_preserved
	registerB()
	mu.Lock()
	caseMode = "loaded_false"
	compCalls = 0
	mu.Unlock()
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g04-model"}`)))
	if rec1.Code != http.StatusBadRequest {
		t.Fatalf("G04 loaded_false expected 400, got %d: %s", rec1.Code, rec1.Body.String())
	}
	var b1 map[string]any
	_ = json.Unmarshal(rec1.Body.Bytes(), &b1)
	mu.Lock()
	c1 := compCalls
	mu.Unlock()
	if b1["rollback_status"] != "verified_preserved" || c1 != 0 || srv.cfgStore.Get().Detection.ActiveModelSHA256 != shaA {
		t.Fatalf("G04 loaded_false expected verified_preserved without blind rollback: body=%+v compCalls=%d", b1, c1)
	}

	// 2. wrong op_id -> 400 拒绝
	registerB()
	mu.Lock()
	caseMode = "wrong_op"
	mu.Unlock()
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g04-model"}`)))
	if rec2.Code != http.StatusBadRequest || srv.cfgStore.Get().Detection.ActiveModelSHA256 != shaA {
		t.Fatalf("G04 wrong_op expected 400 keeping A, got %d: %s", rec2.Code, rec2.Body.String())
	}

	// 3. wrong type (model_loaded: "true" string) -> 400 拒绝
	registerB()
	mu.Lock()
	caseMode = "wrong_type"
	mu.Unlock()
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g04-model"}`)))
	if rec3.Code != http.StatusBadRequest || srv.cfgStore.Get().Detection.ActiveModelSHA256 != shaA {
		t.Fatalf("G04 wrong_type expected 400 keeping A, got %d: %s", rec3.Code, rec3.Body.String())
	}

	// 4. 残缺回执且运行态已漂移到 B，且首次补偿回退返回错误 op_id -> 拒绝误报 runtime_rollback_ok=true，由后台对账器重试拉回 A！
	registerB()
	mu.Lock()
	caseMode = "drift_bad_comp_op_once"
	mu.Unlock()
	rec4 := httptest.NewRecorder()
	mux.ServeHTTP(rec4, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g04-model"}`)))
	if rec4.Code != http.StatusBadRequest {
		t.Fatalf("G04 drift_bad_comp_op_once expected 400, got %d: %s", rec4.Code, rec4.Body.String())
	}
	var b4 map[string]any
	_ = json.Unmarshal(rec4.Body.Bytes(), &b4)
	if b4["runtime_rollback_ok"] != false || b4["rollback_status"] != "unconfirmed_reconciling" {
		t.Fatalf("G04 bad compensation op_id must NOT report runtime_rollback_ok=true: %+v", b4)
	}
	deadline := time.Now().Add(2 * time.Second)
	ok4 := false
	for time.Now().Before(deadline) {
		st := srv.getModelSwitchState()
		mu.Lock()
		cSHA := runSHA
		mu.Unlock()
		if st.Status == "reconciled_rolled_back" && st.RuntimeRollbackOK && strings.EqualFold(cSHA, shaA) {
			ok4 = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !ok4 {
		t.Fatalf("G04 reconciler did not finish compensation rollback to A: state=%+v", srv.getModelSwitchState())
	}

	// 5. 完整合法回执 -> 200 通过
	registerB()
	mu.Lock()
	caseMode = "normal"
	mu.Unlock()
	rec5 := httptest.NewRecorder()
	mux.ServeHTTP(rec5, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch", strings.NewReader(`{"model_id":"g04-model"}`)))
	if rec5.Code != http.StatusOK || srv.cfgStore.Get().Detection.ActiveModelSHA256 != shaB {
		t.Fatalf("G04 valid receipt expected 200 activating B, got %d: %s", rec5.Code, rec5.Body.String())
	}
}

func TestH02_StartupProbeConvergesWhenVisionNaturallyLoadsConfirmedA(t *testing.T) {
	wA := []byte("RKNN_H02_CONFIRMED_A_320")
	sA := sha256.Sum256(wA)
	shaA := hex.EncodeToString(sA[:])

	// 先构建共享已确认 A 目录与配置（无 pending_model_switch.json，无外部切换请求）
	initSock, stopInit := startMockUnixIPC(t, func(cmd string) map[string]any {
		if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
			parts := strings.Fields(cmd)
			return map[string]any{
				"ok": true, "status": "active", "model_loaded": true, "op_id": parts[4],
				"active_model_id": parts[1], "active_model_sha256": parts[2], "active_model_manifest_sha256": parts[3],
			}
		}
		return map[string]any{"ok": true}
	})
	seedSrv, seedMux := newTestServer(t, false, "", initSock, "")
	mA := models.Manifest{
		SchemaVersion: "1.0", ID: "demo320", Name: "H02-A", Arch: "yolov8",
		ModelFile: "demo320.rknn", SHA256: shaA, TargetPlatform: "rk3588",
		Input: models.InputSpec{Width: 320, Height: 320, Channels: 3, ColorOrder: "RGB", Dtype: "uint8"},
		Quantization: models.QuantSpec{Mode: "int8"}, OutputLayout: "yolov8_dfl_3branch",
		DecoderVersion: "yolov8_dfl_v1", Classes: []string{"person"},
	}
	regA, _ := seedSrv.modelStore.RegisterManifest(mA)
	_, _ = seedSrv.modelStore.SaveWeightsStream("demo320", bytes.NewReader(wA))
	mshaA := regA.ManifestSHA256
	recInit := httptest.NewRecorder()
	seedMux.ServeHTTP(recInit, httptest.NewRequest(http.MethodPost, "/api/v1/models/switch",
		strings.NewReader(`{"model_id":"demo320","sha256":"`+shaA+`","manifest_sha256":"`+mshaA+`"}`)))
	if recInit.Code != http.StatusOK {
		t.Fatalf("H02 seed switch A expected 200, got %d: %s", recInit.Code, recInit.Body.String())
	}
	stopInit()
	seedSrv.Close()

	makeReusedServer := func(t *testing.T, sock string) (*Server, *http.ServeMux) {
		t.Helper()
		s := &Server{
			cfgStore:        seedSrv.cfgStore,
			authMgr:         seedSrv.authMgr,
			modelStore:      seedSrv.modelStore,
			converter:       seedSrv.converter,
			otaMgr:          seedSrv.otaMgr,
			netGuard:        seedSrv.netGuard,
			wifiMgr:         seedSrv.wifiMgr,
			fbStore:         seedSrv.fbStore,
			debugCapMgr:     seedSrv.debugCapMgr,
			edidMgr:         seedSrv.edidMgr,
			logBuf:          seedSrv.logBuf,
			visionSock:      sock,
			reconcilePollMs: 25,
			reconcileSlowMs: 60,
			startTime:       time.Now(),
		}
		t.Cleanup(s.Close)
		return s, s.routes()
	}

	// 场景 1：第一次 STATUS 即已准确加载 A -> 0 次切换、idle、无待处理文件
	t.Run("first_status_already_loaded_A", func(t *testing.T) {
		var mu sync.Mutex
		switchCalls := 0
		sock, stopSock := startMockUnixIPC(t, func(cmd string) map[string]any {
			if cmd == "STATUS" {
				return map[string]any{
					"running": true, "vision_instance_id": "vis-h02-1", "model_loaded": true,
					"switch_in_progress": false, "last_switch_op_id": "", "last_switch_outcome": "idle",
					"active_model_id": "demo320", "active_model_sha256": shaA, "active_model_manifest_sha256": mshaA,
					"model_input_width": float64(320), "model_input_height": float64(320),
				}
			}
			if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
				mu.Lock()
				switchCalls++
				mu.Unlock()
			}
			return map[string]any{"ok": true}
		})
		defer stopSock()

		srv, _ := makeReusedServer(t, sock)
		if err := srv.reconcileActiveModelOnStartup(); err != nil {
			t.Fatalf("reconcileActiveModelOnStartup: %v", err)
		}
		mu.Lock()
		sc := switchCalls
		mu.Unlock()
		st := srv.getModelSwitchState()
		if sc != 0 || st.Status != "idle" || st.ReconcilerActive {
			t.Fatalf("H02 case1 expected 0 switches & idle, got switches=%d state=%+v", sc, st)
		}
		if _, err := os.Stat(srv.pendingSwitchPath()); !os.IsNotExist(err) {
			t.Fatalf("H02 case1 unexpected pending_model_switch.json")
		}
	})

	// 场景 2（精确复现 H02）：第 1 次 STATUS 未载入，第 2 次起同一实例已自然加载 A（switch_in_progress=false, last_switch_op_id="", outcome="idle"）
	// 必须：0 次 SWITCH_MODEL、无 pending_model_switch.json、对账器已停、/status 与 /models 返回 idle 且 runtime_model.matches_confirmed=true！
	t.Run("first_unloaded_second_naturally_loaded_A_converges_idle", func(t *testing.T) {
		var mu sync.Mutex
		statusCalls := 0
		switchCalls := 0
		sock, stopSock := startMockUnixIPC(t, func(cmd string) map[string]any {
			if cmd == "STATUS" {
				mu.Lock()
				statusCalls++
				c := statusCalls
				mu.Unlock()
				if c == 1 {
					return map[string]any{
						"running": true, "vision_instance_id": "vis-h02-2", "model_loaded": false,
						"switch_in_progress": false, "last_switch_op_id": "", "last_switch_outcome": "idle",
						"active_model_id": "", "active_model_sha256": "", "active_model_manifest_sha256": "",
					}
				}
				return map[string]any{
					"running": true, "vision_instance_id": "vis-h02-2", "model_loaded": true,
					"switch_in_progress": false, "last_switch_op_id": "", "last_switch_outcome": "idle",
					"active_model_id": "demo320", "active_model_sha256": shaA, "active_model_manifest_sha256": mshaA,
					"model_input_width": float64(320), "model_input_height": float64(320),
				}
			}
			if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
				mu.Lock()
				switchCalls++
				mu.Unlock()
			}
			return map[string]any{"ok": true}
		})
		defer stopSock()

		srv, mux := makeReusedServer(t, sock)
		if err := srv.reconcileActiveModelOnStartup(); err != nil {
			t.Fatalf("reconcileActiveModelOnStartup: %v", err)
		}
		mu.Lock()
		sc := switchCalls
		mu.Unlock()
		if sc != 0 {
			t.Fatalf("H02 failed: expected 0 SWITCH_MODEL calls when vision naturally loaded A, got %d", sc)
		}
		if _, err := os.Stat(srv.pendingSwitchPath()); !os.IsNotExist(err) {
			t.Fatalf("H02 failed: pending_model_switch.json remained on disk")
		}
		st := srv.getModelSwitchState()
		if st.Status != "idle" || st.ReconcilerActive || !st.RuntimeRollbackOK {
			t.Fatalf("H02 failed: expected converged idle without active reconciler, got %+v", st)
		}
		// 核对 /api/v1/status 与 /api/v1/models 供前端检测页放行 320 帧
		recSt := httptest.NewRecorder()
		mux.ServeHTTP(recSt, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))
		var stPayload struct {
			ModelSwitch ModelSwitchState `json:"model_switch"`
		}
		_ = json.Unmarshal(recSt.Body.Bytes(), &stPayload)
		if stPayload.ModelSwitch.Status != "idle" || stPayload.ModelSwitch.ReconcilerActive {
			t.Fatalf("H02 failed: /api/v1/status reported non-idle model_switch: %+v", stPayload.ModelSwitch)
		}
		recMod := httptest.NewRecorder()
		mux.ServeHTTP(recMod, httptest.NewRequest(http.MethodGet, "/api/v1/models", nil))
		var modPayload struct {
			ModelSwitch  ModelSwitchState `json:"model_switch"`
			RuntimeModel map[string]any   `json:"runtime_model"`
		}
		_ = json.Unmarshal(recMod.Body.Bytes(), &modPayload)
		if modPayload.ModelSwitch.Status != "idle" || modPayload.ModelSwitch.ReconcilerActive || modPayload.RuntimeModel["matches_confirmed"] != true {
			t.Fatalf("H02 failed: /api/v1/models inconsistent: switch=%+v runtime=%+v", modPayload.ModelSwitch, modPayload.RuntimeModel)
		}
	})

	// 场景 3：前两次 STATUS 都未载入，控制端主动发 1 次 SWITCH_MODEL 加载 A 成功 -> 收敛为 reconciled_rolled_back 且无待处理文件
	t.Run("first_and_second_unloaded_triggers_single_load", func(t *testing.T) {
		var mu sync.Mutex
		loaded := false
		switchCalls := 0
		sock, stopSock := startMockUnixIPC(t, func(cmd string) map[string]any {
			if cmd == "STATUS" {
				mu.Lock()
				ld := loaded
				mu.Unlock()
				if !ld {
					return map[string]any{
						"running": true, "vision_instance_id": "vis-h02-3", "model_loaded": false,
						"switch_in_progress": false, "last_switch_op_id": "", "last_switch_outcome": "idle",
						"active_model_id": "", "active_model_sha256": "", "active_model_manifest_sha256": "",
					}
				}
				return map[string]any{
					"running": true, "vision_instance_id": "vis-h02-3", "model_loaded": true,
					"switch_in_progress": false, "last_switch_op_id": "", "last_switch_outcome": "succeeded",
					"active_model_id": "demo320", "active_model_sha256": shaA, "active_model_manifest_sha256": mshaA,
				}
			}
			if strings.HasPrefix(cmd, "SWITCH_MODEL ") {
				parts := strings.Fields(cmd)
				mu.Lock()
				switchCalls++
				loaded = true
				mu.Unlock()
				return map[string]any{
					"ok": true, "status": "active", "model_loaded": true, "op_id": parts[4],
					"active_model_id": parts[1], "active_model_sha256": parts[2], "active_model_manifest_sha256": parts[3],
				}
			}
			return map[string]any{"ok": true}
		})
		defer stopSock()

		srv, _ := makeReusedServer(t, sock)
		if err := srv.reconcileActiveModelOnStartup(); err != nil {
			t.Fatalf("reconcileActiveModelOnStartup: %v", err)
		}
		mu.Lock()
		sc := switchCalls
		mu.Unlock()
		st := srv.getModelSwitchState()
		if sc != 1 || st.Status != "reconciled_rolled_back" || st.ReconcilerActive || !st.RuntimeRollbackOK {
			t.Fatalf("H02 case3 expected 1 switch & reconciled_rolled_back, got switches=%d state=%+v", sc, st)
		}
		if _, err := os.Stat(srv.pendingSwitchPath()); !os.IsNotExist(err) {
			t.Fatalf("H02 case3 unexpected pending_model_switch.json")
		}
	})
}
