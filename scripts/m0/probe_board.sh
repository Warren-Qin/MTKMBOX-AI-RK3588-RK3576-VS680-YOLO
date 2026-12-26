#!/usr/bin/env bash
# SPDX-License-Identifier: CPAL-1.0
# The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
# “License”); you may not use this file except in compliance with the License. You may obtain a copy
# of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
# Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
# computer network and provide for limited attribution for the Original Developer. In addition,
# Exhibit A has been modified to be consistent with Exhibit B.
# Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
# KIND, either express or implied. See the License for the specific language governing rights and
# limitations under the License.
# The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
# The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
# Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

# AIyolo M0 只读板端环境探测脚本（香橙派 5 Plus / RK3588）
# 设计原则：
#   1. 严格只读，不修改启动配置、设备树、UDC 或服务状态。
#   2. 按能力发现 HDMI RX / V4L2 节点，不假设 /dev/video0。
#   3. 输出结构化 JSON 与人类可读 Markdown 摘要（脱敏，不输出序列号原文）。
set -euo pipefail

OUT_DIR="${1:-./m0_probe_$(date +%Y%m%d_%H%M%S)}"
mkdir -p "$OUT_DIR"

JSON_OUT="$OUT_DIR/probe_report.json"
MD_OUT="$OUT_DIR/probe_summary.md"

has_cmd() { command -v "$1" >/dev/null 2>&1; }

safe_read() {
  local path="$1"
  if [[ -r "$path" ]]; then
    tr -d '\0' <"$path" 2>/dev/null | head -c 4096 || true
  fi
}

echo "[AIyolo M0] 开始只读探测，输出目录: $OUT_DIR"

# 1. 系统与板卡基础信息
{
  echo "=== TIMESTAMP ==="
  date -u +"%Y-%m-%dT%H:%M:%SZ"
  echo "=== UNAME ==="
  uname -a
  echo "=== OS_RELEASE ==="
  cat /etc/os-release 2>/dev/null || echo "N/A"
  echo "=== DT_MODEL ==="
  safe_read /proc/device-tree/model; echo
  echo "=== DT_COMPATIBLE ==="
  tr '\0' ' ' </proc/device-tree/compatible 2>/dev/null || echo "N/A"; echo
  echo "=== CMDLINE ==="
  cat /proc/cmdline 2>/dev/null || echo "N/A"
  echo "=== ORANGPI_ENV ==="
  if [[ -r /boot/orangepiEnv.txt ]]; then
    cat /boot/orangepiEnv.txt
  else
    echo "NOT_FOUND: /boot/orangepiEnv.txt"
  fi
  echo "=== EXTLINUX ==="
  if [[ -r /boot/extlinux/extlinux.conf ]]; then
    cat /boot/extlinux/extlinux.conf
  else
    echo "NOT_FOUND: /boot/extlinux/extlinux.conf"
  fi
  echo "=== OVERLAYS_LIST ==="
  find /boot -maxdepth 4 -iname '*hdmirx*' 2>/dev/null || true
} >"$OUT_DIR/01_system.txt"

# 2. V4L2 与 HDMI RX 能力发现（不写死 /dev/video0）
{
  echo "=== VIDEO_NODES ==="
  ls -la /dev/video* /dev/media* 2>/dev/null || echo "NO_VIDEO_NODES"
  echo "=== SYSFS_VIDEO_INDEX ==="
  for dev in /sys/class/video4linux/video*; do
    [[ -e "$dev" ]] || continue
    name="$(safe_read "$dev/name")"
    drv="$(readlink -f "$dev/device/driver" 2>/dev/null || echo "unknown")"
    echo "$(basename "$dev") | name=$name | driver=$(basename "$drv")"
  done
  if has_cmd v4l2-ctl; then
    echo "=== V4L2_LIST_DEVICES ==="
    v4l2-ctl --list-devices 2>&1 || true
    for dev in /dev/video*; do
      [[ -e "$dev" ]] || continue
      echo "=== V4L2_INFO $dev ==="
      v4l2-ctl -d "$dev" --all 2>&1 || true
      echo "=== V4L2_DV_TIMINGS $dev ==="
      v4l2-ctl -d "$dev" --query-dv-timings 2>&1 || true
      echo "=== V4L2_FORMATS $dev ==="
      v4l2-ctl -d "$dev" --list-formats-ext 2>&1 || true
    done
  else
    echo "MISSING_TOOL: v4l2-ctl (建议安装 v4l-utils)"
  fi
  echo "=== DMESG_HDMIRX ==="
  dmesg 2>/dev/null | grep -iE 'hdmirx|hdmi_rx|rk_hdmirx' | tail -n 80 || echo "DMESG_UNAVAILABLE_OR_EMPTY"
} >"$OUT_DIR/02_hdmi_v4l2.txt"

# 3. RGA / RKNPU / RKNN Runtime / MPP
{
  echo "=== RGA_DEVICE ==="
  ls -la /dev/rga 2>/dev/null || echo "NO_DEV_RGA"
  safe_read /sys/kernel/debug/rkrga/driver_version; echo
  echo "=== RKNPU_DEVICE ==="
  ls -la /dev/dri/* /dev/rknpu* 2>/dev/null || echo "NO_DRI_OR_RKNPU"
  safe_read /sys/kernel/debug/rknpu/version; echo
  safe_read /sys/kernel/debug/rknpu/driver_version; echo
  echo "=== LIBS_CHECK ==="
  ldconfig -p 2>/dev/null | grep -iE 'rknn|rga|rockchip_mpp|mpp|v4l2' || echo "LDCONFIG_NO_MATCH"
  find /usr/lib /usr/local/lib -maxdepth 3 \( -iname '*librknn*' -o -iname '*librga*' -o -iname '*librockchip_mpp*' \) 2>/dev/null || true
  echo "=== MPP_DEVICE ==="
  ls -la /dev/mpp_service /dev/vpu_service 2>/dev/null || echo "NO_MPP_DEVICE"
  echo "=== DMESG_NPU_RGA ==="
  dmesg 2>/dev/null | grep -iE 'rknpu|rga|mpp' | tail -n 80 || echo "DMESG_UNAVAILABLE_OR_EMPTY"
} >"$OUT_DIR/03_npu_rga_mpp.txt"

# 4. USB Host / OTG / UDC / Gadget / hidraw
{
  echo "=== LSUSB_T ==="
  if has_cmd lsusb; then
    lsusb -t 2>&1 || true
    # 不记录原始 iSerial，只列 Bus/Device/VID:PID/描述
    lsusb 2>&1 || true
  else
    echo "MISSING_TOOL: lsusb (建议安装 usbutils)"
  fi
  echo "=== UDC ==="
  ls -la /sys/class/udc 2>/dev/null || echo "NO_UDC"
  for u in /sys/class/udc/*; do
    [[ -e "$u" ]] || continue
    echo "UDC $(basename "$u"): state=$(safe_read "$u/state") speed=$(safe_read "$u/current_speed") max_speed=$(safe_read "$u/maximum_speed") func=$(safe_read "$u/function")"
  done
  echo "=== USB_ROLES ==="
  for r in /sys/class/usb_role/*; do
    [[ -e "$r" ]] || continue
    echo "ROLE $(basename "$r"): $(safe_read "$r/role")"
  done
  echo "=== CONFIGFS_GADGET ==="
  if [[ -d /sys/kernel/config/usb_gadget ]]; then
    ls -la /sys/kernel/config/usb_gadget 2>&1 || true
    find /sys/kernel/config/usb_gadget -maxdepth 3 2>/dev/null || true
  else
    echo "CONFIGFS_GADGET_NOT_MOUNTED"
  fi
  echo "=== HIDRAW ==="
  ls -la /dev/hidraw* 2>/dev/null || echo "NO_HIDRAW"
  for h in /sys/class/hidraw/hidraw*; do
    [[ -e "$h" ]] || continue
    echo "HIDRAW $(basename "$h"): $(grep -E '^(DRIVER|HID_NAME|HID_ID)=' "$h/device/uevent" 2>/dev/null | tr '\n' ' ' || true)"
  done
  echo "=== KERNEL_USB_CONFIG_HINTS ==="
  if [[ -r /proc/config.gz ]]; then
    zgrep -E 'CONFIG_USB_(GADGET|CONFIGFS|CONFIGFS_F_HID|CONFIGFS_F_FS|DWC3|ROLE_SWITCH|HID)|CONFIG_VIDEO_ROCKCHIP_HDMIRX|CONFIG_ROCKCHIP_RKNPU|CONFIG_ROCKCHIP_RGA' /proc/config.gz 2>/dev/null || true
  elif [[ -r "/boot/config-$(uname -r)" ]]; then
    grep -E 'CONFIG_USB_(GADGET|CONFIGFS|CONFIGFS_F_HID|CONFIGFS_F_FS|DWC3|ROLE_SWITCH|HID)|CONFIG_VIDEO_ROCKCHIP_HDMIRX|CONFIG_ROCKCHIP_RKNPU|CONFIG_ROCKCHIP_RGA' "/boot/config-$(uname -r)" 2>/dev/null || true
  else
    echo "KERNEL_CONFIG_NOT_READABLE"
  fi
} >"$OUT_DIR/04_usb_otg.txt"

# 5. 网络、散热、内存、存储与工具链
{
  echo "=== NETWORK ==="
  ip -br addr 2>/dev/null || true
  echo "=== THERMAL ==="
  for z in /sys/class/thermal/thermal_zone*; do
    [[ -e "$z" ]] || continue
    echo "$(basename "$z"): type=$(safe_read "$z/type") temp_mc=$(safe_read "$z/temp")"
  done
  echo "=== MEMORY_DISK ==="
  free -h 2>/dev/null || true
  df -h / /boot 2>/dev/null || true
  echo "=== TOOLCHAIN ==="
  for t in gcc g++ cmake python3 go node npm ffmpeg gst-launch-1.0; do
    if has_cmd "$t"; then
      echo "$t: $(command -v "$t")"
    else
      echo "$t: NOT_FOUND"
    fi
  done
} >"$OUT_DIR/05_resources_tools.txt"

# 6. 生成摘要 JSON 与 Markdown（使用 python3 保证格式合法）
if has_cmd python3; then
  python3 - "$OUT_DIR" "$JSON_OUT" "$MD_OUT" <<'PYEOF'
import json
import os
import re
import sys
from datetime import datetime, timezone

out_dir, json_out, md_out = sys.argv[1], sys.argv[2], sys.argv[3]

def read_txt(name):
    p = os.path.join(out_dir, name)
    if not os.path.exists(p):
        return ""
    with open(p, "r", encoding="utf-8", errors="replace") as f:
        return f.read()

sys_txt = read_txt("01_system.txt")
hdmi_txt = read_txt("02_hdmi_v4l2.txt")
npu_txt = read_txt("03_npu_rga_mpp.txt")
usb_txt = read_txt("04_usb_otg.txt")

def section(txt, marker):
    m = re.search(rf"=== {re.escape(marker)} ===\n(.*?)(?=\n=== |\Z)", txt, re.S)
    return m.group(1).strip() if m else ""

hdmirx_nodes = []
for line in section(hdmi_txt, "SYSFS_VIDEO_INDEX").splitlines():
    if "hdmirx" in line.lower():
        hdmirx_nodes.append(line.strip())

udc_entries = [
    ln.strip() for ln in section(usb_txt, "UDC").splitlines()
    if ln.startswith("UDC ")
]

usb_roles = [
    ln.strip() for ln in section(usb_txt, "USB_ROLES").splitlines()
    if ln.startswith("ROLE ")
]

hidraw_entries = [
    ln.strip() for ln in section(usb_txt, "HIDRAW").splitlines()
    if ln.startswith("HIDRAW ")
]

report = {
    "schema_version": "1.0",
    "generated_at": datetime.now(timezone.utc).isoformat(),
    "data_source": "board_live",
    "read_only": True,
    "uname": section(sys_txt, "UNAME"),
    "dt_model": section(sys_txt, "DT_MODEL"),
    "hdmirx_nodes_by_capability": hdmirx_nodes,
    "has_dev_rga": "NO_DEV_RGA" not in section(npu_txt, "RGA_DEVICE"),
    "has_rknpu_node": "NO_DRI_OR_RKNPU" not in section(npu_txt, "RKNPU_DEVICE"),
    "has_mpp_device": "NO_MPP_DEVICE" not in section(npu_txt, "MPP_DEVICE"),
    "has_librknnrt": "librknnrt" in section(npu_txt, "LIBS_CHECK").lower(),
    "has_librga": "librga" in section(npu_txt, "LIBS_CHECK").lower(),
    "udc_entries": udc_entries,
    "usb_roles": usb_roles,
    "hidraw_count": len(hidraw_entries),
    "configfs_gadget_mounted": "CONFIGFS_GADGET_NOT_MOUNTED" not in section(usb_txt, "CONFIGFS_GADGET"),
    "raw_logs_dir": os.path.basename(out_dir),
}

with open(json_out, "w", encoding="utf-8") as f:
    json.dump(report, f, ensure_ascii=False, indent=2)

lines = [
    "# AIyolo M0 板端只读探测摘要",
    "",
    f"- 采集时间（UTC）：`{report['generated_at']}`",
    f"- 数据来源：`board_live`（只读脚本采集）",
    f"- 内核：`{report['uname'] or '未采集'}`",
    f"- 设备树型号：`{report['dt_model'] or '未采集'}`",
    "",
    "## 关键硬件接口判定",
    "",
    f"- HDMI RX 视频节点（按能力发现）：{len(hdmirx_nodes)} 个 {hdmirx_nodes if hdmirx_nodes else '（未发现，请检查 DT overlay 与 dmesg）'}",
    f"- `/dev/rga`：{'存在' if report['has_dev_rga'] else '未发现'}；`librga`：{'已发现' if report['has_librga'] else '未发现'}",
    f"- RKNPU 设备节点：{'存在' if report['has_rknpu_node'] else '未发现'}；`librknnrt`：{'已发现' if report['has_librknnrt'] else '未发现'}",
    f"- MPP 设备节点：{'存在' if report['has_mpp_device'] else '未发现'}",
    f"- UDC 控制器：{len(udc_entries)} 个 {udc_entries if udc_entries else '（未发现，请检查 USB-C 数据线/角色切换/DT）'}",
    f"- USB 角色：{usb_roles if usb_roles else '未发现'}",
    f"- ConfigFS Gadget：{'已挂载' if report['configfs_gadget_mounted'] else '未挂载'}",
    f"- `hidraw` 设备数量：{report['hidraw_count']}",
    "",
    "> 完整只读原始文本见同目录 `01_system.txt` ~ `05_resources_tools.txt`。",
]
with open(md_out, "w", encoding="utf-8") as f:
    f.write("\n".join(lines) + "\n")
PYEOF
fi

echo "[AIyolo M0] 探测完成。"
echo "  - 摘要: $MD_OUT"
echo "  - JSON: $JSON_OUT"
echo "  - 原始日志: $OUT_DIR/0*.txt"
