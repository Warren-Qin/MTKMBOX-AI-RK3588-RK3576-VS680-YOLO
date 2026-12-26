#!/usr/bin/env python3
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

"""AIyolo M0 第 5 项并发与故障隔离验证矩阵生成/检查脚本。

说明：
- `--mode plan` 输出可执行的板端人工/自动化复测清单与判定标准（无实板时也可验证契约）。
- `--mode board` 在 Linux 板端检查 systemd 服务隔离状态（确认 mouse-bridge 不依赖 vision/control/network），
  不自动拔线或切断生产网口，仅生成实板验证记录模板。
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
from datetime import datetime, timezone
from typing import List, Optional


SCENARIOS = [
    {
        "id": "F01",
        "action": "停止预览 / 关闭全部浏览器客户端",
        "expected_mouse": "鼠标持续正常移动/按键/滚轮，无断连",
        "expected_vision": "采集与推理持续运行，预览编码停止以降低负载",
        "board_command": "关闭浏览器后观察 systemctl status aiyolo-mouse-bridge",
    },
    {
        "id": "F02",
        "action": "停止/重启视觉检测服务",
        "expected_mouse": "实体鼠标与原厂软件不受影响，无重启或粘键",
        "expected_vision": "重启后重新发现 HDMI RX 并恢复出帧与检测",
        "board_command": "sudo systemctl restart aiyolo-vision && systemctl is-active aiyolo-mouse-bridge",
    },
    {
        "id": "F03",
        "action": "断开 HDMI 输入线再插回（重复 20 次）",
        "expected_mouse": "实体鼠标不受影响",
        "expected_vision": "失锁立即清空旧画面与框，signal_generation 自增；插回后自动重建流",
        "board_command": "观察 /api/v1/status 中 signal_generation 与 locked 状态",
    },
    {
        "id": "F04",
        "action": "断开局域网网线或停止管理服务",
        "expected_mouse": "实体鼠标不受影响",
        "expected_vision": "按本地保存配置继续或独立运行，重连网络后恢复访问",
        "board_command": "sudo systemctl stop aiyolo-control && systemctl is-active aiyolo-mouse-bridge",
    },
    {
        "id": "F05",
        "action": "导入损坏/不匹配 RKNN 模型",
        "expected_mouse": "实体鼠标不受影响",
        "expected_vision": "拒绝切换并保留上一个有效模型，界面给出具体缺失适配项",
        "board_command": "python3 scripts/m0/rknn_model_check.py validate --manifest <bad.json>",
    },
    {
        "id": "F06",
        "action": "按住鼠标按键时拔出并更换另一款鼠标",
        "expected_mouse": "拔出立即清空按下状态并解除上游；新鼠标重新枚举，不残留旧身份",
        "expected_vision": "视觉服务持续运行，无崩溃",
        "board_command": "人工执行并检查 mouse-bridge 日志与主机设备管理器",
    },
]


def check_systemd_unit_isolation(unit_dir: str) -> List[str]:
    """检查 mouse-bridge systemd unit 文件未引入对视觉、管理或网络的强依赖。"""
    issues: List[str] = []
    path = os.path.join(unit_dir, "aiyolo-mouse-bridge.service")
    if not os.path.isfile(path):
        return [f"找不到 {path}"]
    with open(path, "r", encoding="utf-8") as f:
        txt = f.read()
    forbidden = ("aiyolo-vision", "aiyolo-control", "network-online.target")
    for line in txt.splitlines():
        s = line.strip()
        if s.startswith(("Requires=", "BindsTo=", "PartOf=", "Requisite=")):
            for tok in forbidden:
                if tok in s:
                    issues.append(f"mouse-bridge 不应强依赖 {tok}: {s}")
    return issues


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="AIyolo M0 并发与故障隔离验证矩阵工具")
    parser.add_argument("--mode", choices=["plan", "check-units"], default="plan")
    parser.add_argument("--unit-dir", default="deploy/systemd")
    args = parser.parse_args(argv)

    if args.mode == "check-units":
        issues = check_systemd_unit_isolation(args.unit_dir)
        print(json.dumps({"unit_dir": args.unit_dir, "isolation_ok": len(issues) == 0, "issues": issues}, ensure_ascii=False, indent=2))
        return 0 if not issues else 2

    out = {
        "schema_version": "1.0",
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "data_source": "plan_template",
        "note": "所有场景当前均未在实板执行，结果为 未验证。",
        "scenarios": [{**s, "result": "未验证", "recovery_ms": None, "evidence": ""} for s in SCENARIOS],
    }
    print(json.dumps(out, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
