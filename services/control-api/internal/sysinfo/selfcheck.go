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

package sysinfo

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type CheckItem struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"` // ok | warn | error
	Detail string `json:"detail"`
}

type SelfCheckReport struct {
	Simulated bool        `json:"simulated"`
	CheckedAt string      `json:"checked_at"`
	Platform  string      `json:"platform"`
	Overall   string      `json:"overall"` // ok | warn | error
	Items     []CheckItem `json:"items"`
}

// ExternalProbe 由拥有实际设备访问权限的 aiyolo-vision / aiyolo-mtkmbox 守护进程通过 IPC 上报（R16）。
// aiyolo-ctl 保持 PrivateDevices=true 隔离，不直接探测 /dev/rknpu、/dev/rga 或 /dev/ttyACM*。
type ExternalProbe struct {
	VisionOnline  bool
	VisionStatus  map[string]any
	MtkmboxOnline bool
	MtkmboxStatus map[string]any
}

func systemdActive(unit string) (bool, string) {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false, "无 systemctl"
	}
	out, err := exec.Command("systemctl", "is-active", unit).Output()
	st := strings.TrimSpace(string(out))
	if err == nil && st == "active" {
		return true, "active"
	}
	if st == "" {
		st = "inactive"
	}
	return false, st
}

func mapField(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if sub, ok := m[key].(map[string]any); ok {
		return sub
	}
	return nil
}

func boolField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, _ := m[key].(bool)
	return v
}

func boolFieldDefault(m map[string]any, key string, def bool) bool {
	if m == nil {
		return def
	}
	v, ok := m[key].(bool)
	if !ok {
		return def
	}
	return v
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

func floatField(m map[string]any, key string) float64 {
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

func intField(m map[string]any, key string) int {
	return int(floatField(m, key))
}

// RunSelfCheck 执行板端环境与核心硬件/服务红绿灯自检（全只读，经 IPC 聚合设备状态，兼容 PrivateDevices=true）。
func RunSelfCheck(otaPubKeyHex string, probe ExternalProbe) SelfCheckReport {
	items := make([]CheckItem, 0, 8)
	vhw := mapField(probe.VisionStatus, "hardware")
	mhw := mapField(probe.MtkmboxStatus, "hardware")

	// 1. RK3588 NPU 驱动与运行状态（由 aiyolo-vision 上报）
	if !probe.VisionOnline {
		items = append(items, CheckItem{
			ID:     "npu",
			Label:  "RK3588 NPU 驱动",
			Status: "warn",
			Detail: "aiyolo-vision 离线，无法确认 NPU 设备权限与运行状态（控制服务保持 PrivateDevices 隔离）",
		})
	} else if !boolField(vhw, "rknpu_present") {
		items = append(items, CheckItem{
			ID:     "npu",
			Label:  "RK3588 NPU 驱动",
			Status: "error",
			Detail: "驱动缺失：aiyolo-vision 未发现 /dev/rknpu（请确认使用 Rockchip BSP 内核）",
		})
	} else if !boolField(vhw, "rknpu_accessible") {
		items = append(items, CheckItem{
			ID:     "npu",
			Label:  "RK3588 NPU 驱动",
			Status: "error",
			Detail: "权限不足：检测到 /dev/rknpu 但 aiyolo-vision 无读写权限（请检查 udev 规则与所属组）",
		})
	} else if boolField(probe.VisionStatus, "model_loaded") && floatField(probe.VisionStatus, "infer_fps") > 0 {
		items = append(items, CheckItem{
			ID:     "npu",
			Label:  "RK3588 NPU 驱动",
			Status: "ok",
			Detail: fmt.Sprintf("已完成运行验证：/dev/rknpu 正常推理中（%.1f FPS）", floatField(probe.VisionStatus, "infer_fps")),
		})
	} else if boolField(probe.VisionStatus, "model_loaded") {
		items = append(items, CheckItem{
			ID:     "npu",
			Label:  "RK3588 NPU 驱动",
			Status: "ok",
			Detail: "设备权限正常且模型试跑通过，等待 HDMI 画面输入完成持续运行验证",
		})
	} else {
		items = append(items, CheckItem{
			ID:     "npu",
			Label:  "RK3588 NPU 驱动",
			Status: "warn",
			Detail: "已发现并可访问 /dev/rknpu，但尚未加载有效 RKNN 模型（待模型加载与运行验证）",
		})
	}

	// 2. RGA 硬件预处理设备（由 aiyolo-vision 上报）
	if !probe.VisionOnline {
		items = append(items, CheckItem{
			ID:     "rga",
			Label:  "RGA 硬件预处理",
			Status: "warn",
			Detail: "aiyolo-vision 离线，无法确认 /dev/rga 权限与预处理路径",
		})
	} else if !boolField(vhw, "rga_present") {
		items = append(items, CheckItem{
			ID:     "rga",
			Label:  "RGA 硬件预处理",
			Status: "warn",
			Detail: "驱动缺失：未发现 /dev/rga，已自动回落 CPU 预处理",
		})
	} else if !boolField(vhw, "rga_accessible") {
		items = append(items, CheckItem{
			ID:     "rga",
			Label:  "RGA 硬件预处理",
			Status: "warn",
			Detail: "权限不足：发现 /dev/rga 但 aiyolo-vision 无访问权限，已回落 CPU 预处理",
		})
	} else {
		prep := strField(probe.VisionStatus, "preprocess_path")
		if strings.Contains(strings.ToLower(prep), "rga") {
			items = append(items, CheckItem{
				ID:     "rga",
				Label:  "RGA 硬件预处理",
				Status: "ok",
				Detail: "已完成运行验证：RGA 硬件预处理已接通（" + prep + "）",
			})
		} else {
			items = append(items, CheckItem{
				ID:     "rga",
				Label:  "RGA 硬件预处理",
				Status: "ok",
				Detail: fmt.Sprintf("可访问 /dev/rga（当前预处理路径：%s）", prep),
			})
		}
	}

	// 3. HDMI RX 采集节点与首次 EDID 门控状态（由 aiyolo-vision 上报，R16/E07 区分门控阻止与无信号）
	if !probe.VisionOnline {
		items = append(items, CheckItem{
			ID:     "hdmirx",
			Label:  "HDMI IN 采集节点",
			Status: "warn",
			Detail: "aiyolo-vision 离线，无法探测 hdmirx V4L2 设备",
		})
	} else if intField(vhw, "hdmirx_node_count") <= 0 {
		items = append(items, CheckItem{
			ID:     "hdmirx",
			Label:  "HDMI IN 采集节点",
			Status: "error",
			Detail: "驱动缺失：aiyolo-vision 未发现 hdmirx 采集节点（请检查内核驱动或 DT overlay）",
		})
	} else if boolField(probe.VisionStatus, "signal_locked") {
		items = append(items, CheckItem{
			ID:     "hdmirx",
			Label:  "HDMI IN 采集节点",
			Status: "ok",
			Detail: fmt.Sprintf("已完成运行验证：%s 已锁定信号（%s）", strField(vhw, "hdmirx_first"), strField(probe.VisionStatus, "input_timing")),
		})
	} else if edidGate := strField(probe.VisionStatus, "edid_gate_state"); !boolFieldDefault(probe.VisionStatus, "capture_allowed", true) ||
		edidGate == "waiting_hdmi_out_monitor" || edidGate == "restored_waiting_manual_rebind" ||
		edidGate == "write_failed" || edidGate == "busy_writing" || edidGate == "deviated_not_first_boot_bound" ||
		edidGate == "corrupt_binding" || edidGate == "legacy_migration_required" {
		detail := fmt.Sprintf("被首绑 EDID 门控阻止：已发现 %s，但尚未通过真实显示器 1:1 EDID 采集与回读校验（状态：%s）", strField(vhw, "hdmirx_first"), edidGate)
		st := "warn"
		if edidGate == "restored_waiting_manual_rebind" {
			detail = fmt.Sprintf("已恢复原厂 EDID，暂停自动重绑：%s 等待手动重新绑定真实显示器后放行采集", strField(vhw, "hdmirx_first"))
		} else if edidGate == "corrupt_binding" {
			st = "error"
			detail = fmt.Sprintf("EDID 绑定记录损坏，已暂停 %s 采集且禁止自动换绑：%s", strField(vhw, "hdmirx_first"), strField(probe.VisionStatus, "edid_last_error"))
		} else if edidGate == "legacy_migration_required" {
			detail = fmt.Sprintf("检测到旧版 EDID 文件且缺少完整来源证明，已暂停 %s 采集等待人工重新确认", strField(vhw, "hdmirx_first"))
		} else if edidGate == "write_failed" {
			st = "error"
			detail = fmt.Sprintf("EDID 写入或回读校验失败，已暂停 %s 采集：%s", strField(vhw, "hdmirx_first"), strField(probe.VisionStatus, "edid_last_error"))
		} else if edidGate == "deviated_not_first_boot_bound" {
			detail = fmt.Sprintf("当前 EDID 偏离真实显示器 1:1 首绑要求，已阻止 %s 采集", strField(vhw, "hdmirx_first"))
		}
		items = append(items, CheckItem{
			ID:     "hdmirx",
			Label:  "HDMI IN 采集节点",
			Status: st,
			Detail: detail,
		})
	} else {
		items = append(items, CheckItem{
			ID:     "hdmirx",
			Label:  "HDMI IN 采集节点",
			Status: "warn",
			Detail: fmt.Sprintf("未连接信号：已发现 %s 且采集已放行，但当前未锁定有效 HDMI 输入", strField(vhw, "hdmirx_first")),
		})
	}

	// 3b. 首次 EDID 所需系统工具（v4l2-ctl / python3，R02/E07 明确暴露缺工具原因）
	if probe.VisionOnline && vhw != nil {
		_, hasPy := vhw["python3_present"]
		_, hasV4l := vhw["v4l2_ctl_present"]
		if hasPy || hasV4l {
			pyOK := boolFieldDefault(vhw, "python3_present", true)
			v4lOK := boolFieldDefault(vhw, "v4l2_ctl_present", true)
			if pyOK && v4lOK {
				items = append(items, CheckItem{
					ID:     "edid_tools",
					Label:  "EDID 采集与回读工具",
					Status: "ok",
					Detail: "python3 与 v4l2-ctl 均已就绪",
				})
			} else {
				missing := []string{}
				if !pyOK {
					missing = append(missing, "python3")
				}
				if !v4lOK {
					missing = append(missing, "v4l2-ctl (v4l-utils)")
				}
				items = append(items, CheckItem{
					ID:     "edid_tools",
					Label:  "EDID 采集与回读工具",
					Status: "error",
					Detail: "缺少必需工具：" + strings.Join(missing, ", ") + "，将导致首次 1:1 EDID 采集写入与回读校验无法完成",
				})
			}
		}
	}

	// 4. CH343 串口设备（由 aiyolo-mtkmbox 上报）
	if !probe.MtkmboxOnline {
		items = append(items, CheckItem{
			ID:     "ch343",
			Label:  "MT血手 CH343 串口",
			Status: "warn",
			Detail: "aiyolo-mtkmbox 离线，无法读取外接 CH343 串口状态",
		})
	} else if !boolFieldDefault(probe.MtkmboxStatus, "enabled", true) {
		items = append(items, CheckItem{
			ID:     "ch343",
			Label:  "MT血手 CH343 串口",
			Status: "ok",
			Detail: "已在配置中关闭外接串口监听（mtkmbox.enabled=false）",
		})
	} else if boolField(probe.MtkmboxStatus, "connected") && boolField(probe.MtkmboxStatus, "handshake_ok") {
		items = append(items, CheckItem{
			ID:     "ch343",
			Label:  "MT血手 CH343 串口",
			Status: "ok",
			Detail: fmt.Sprintf("已完成运行验证：%s 握手通过（%s）", strField(probe.MtkmboxStatus, "port_path"), strField(probe.MtkmboxStatus, "detected_protocol")),
		})
	} else if ch343Cnt := intField(mhw, "ch343_count"); ch343Cnt > 1 {
		items = append(items, CheckItem{
			ID:     "ch343",
			Label:  "MT血手 CH343 串口",
			Status: "warn",
			Detail: fmt.Sprintf("检测到 %d 个 CH343 串口，为防误写请在硬件页显式指定端口", ch343Cnt),
		})
	} else if ch343Cnt == 1 {
		errTxt := strField(probe.MtkmboxStatus, "last_error")
		if errTxt == "" {
			errTxt = "握手未通过或无读写权限"
		}
		items = append(items, CheckItem{
			ID:     "ch343",
			Label:  "MT血手 CH343 串口",
			Status: "warn",
			Detail: "发现 CH343 串口但未握手成功：" + errTxt,
		})
	} else {
		items = append(items, CheckItem{
			ID:     "ch343",
			Label:  "MT血手 CH343 串口",
			Status: "warn",
			Detail: "未连接：未检测到 VID=1A86 CH343 串口（已屏蔽无关串口避免误发指令）",
		})
	}

	// 5. 固定网址 Avahi 与 Wi-Fi (nmcli)
	avahiOk, avahiSt := systemdActive("avahi-daemon")
	_, nmErr := exec.LookPath("nmcli")
	if avahiOk && nmErr == nil {
		items = append(items, CheckItem{ID: "network", Label: "固定网址与 Wi-Fi 配网", Status: "ok", Detail: "avahi-daemon 运行中，nmcli 就绪"})
	} else {
		items = append(items, CheckItem{ID: "network", Label: "固定网址与 Wi-Fi 配网", Status: "warn", Detail: fmt.Sprintf("avahi=%s, nmcli=%v", avahiSt, nmErr == nil)})
	}

	// 6. 视觉与串口常驻服务
	_, vSt := systemdActive("aiyolo-vision")
	_, mSt := systemdActive("aiyolo-mtkmbox")
	if probe.VisionOnline && probe.MtkmboxOnline {
		items = append(items, CheckItem{ID: "services", Label: "视觉与串口守护进程", Status: "ok", Detail: "aiyolo-vision / aiyolo-mtkmbox IPC 均已连通"})
	} else {
		items = append(items, CheckItem{
			ID:     "services",
			Label:  "视觉与串口守护进程",
			Status: "warn",
			Detail: fmt.Sprintf("IPC: vision=%v, mtkmbox=%v (systemd: vision=%s, mtkmbox=%s)", probe.VisionOnline, probe.MtkmboxOnline, vSt, mSt),
		})
	}

	// 7. 4GB 内存裕量（/proc/meminfo 在 PrivateDevices=true 下同样可读）
	res := Sample()
	if res.MemTotalMB != nil && res.MemUsedMB != nil {
		freeMB := *res.MemTotalMB - *res.MemUsedMB
		st := "ok"
		if freeMB < 600 {
			st = "warn"
		}
		items = append(items, CheckItem{
			ID:     "memory",
			Label:  "内存运行裕量",
			Status: st,
			Detail: fmt.Sprintf("已用 %d / %d MB（剩余 %d MB）", *res.MemUsedMB, *res.MemTotalMB, freeMB),
		})
	} else {
		items = append(items, CheckItem{ID: "memory", Label: "内存运行裕量", Status: "warn", Detail: "非 Linux 环境未采样 /proc/meminfo"})
	}

	// 8. OTA 公钥验签状态（R08）
	if strings.TrimSpace(otaPubKeyHex) != "" {
		items = append(items, CheckItem{ID: "ota_sig", Label: "OTA Ed25519 公钥验签", Status: "ok", Detail: "已加载只读可信公钥，强制 HTTPS + Ed25519 验签"})
	} else {
		items = append(items, CheckItem{ID: "ota_sig", Label: "OTA Ed25519 公钥验签", Status: "warn", Detail: "未配置可信公钥文件：远程在线更新已按默认拒绝策略禁用"})
	}

	overall := "ok"
	for _, it := range items {
		if it.Status == "error" {
			overall = "error"
			break
		}
		if it.Status == "warn" && overall == "ok" {
			overall = "warn"
		}
	}

	return SelfCheckReport{
		Simulated: false,
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
		Overall:   overall,
		Items:     items,
	}
}
