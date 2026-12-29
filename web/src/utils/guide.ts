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

import type { NavTab } from '../types'

export const navigation: { id: NavTab; title: string; sub: string; tips: string[] }[] = [
  { id: 'overview', title: '总览', sub: '查看实时画面，控制检测和鼠标连接。', tips: [
    '首次使用先连接网线。在同一局域网打开管理页，按提示配对。',
    '暂不接源电脑。将显示器接到 HDMI OUT，按提示读取并写入显示器信息（EDID）。',
    '核验通过并放行采集后，默认将主屏接回电脑，电脑另一路 HDMI 输出接盒子 HDMI IN，选择复制显示。',
    '试用软件环出时，保留一台显示器接在 HDMI OUT，电脑接 HDMI IN，在「硬件 → HDMI 输入」开启环出。',
    '在模型库选择模型，打开视觉检测。按一下鼠标按键，确认对应指示灯亮起。',
  ] },
  { id: 'detection', title: '检测', sub: '选择要识别的区域和类别，减少无关目标。', tips: [
    '先用全画面确认能识别，再拖框缩小检测区域。居中裁剪按输入信号的实际像素计算。',
    '类别留空表示识别全部。误检多时提高置信度，漏检时适当调低。',
    '改完后点保存。画面卡顿时可在采集与性能里调低预览帧率，预览上限不代表 HDMI 刷新率。',
  ] },
  { id: 'automation', title: '自动化', sub: '将识别结果与按键关联。建议先试运行，核对日志再执行。', tips: [
    '先在总览确认能检测到目标，按键指示灯有响应，再添加规则。',
    '选择实体按键和动作。中心筛选边长只限制哪些目标能触发规则，不改变采集范围。冷却时间是两次触发的最短间隔。',
    '试运行只写日志。确认无冲突后恢复执行，松开按键再按。新建跟踪规则默认开启近中心减速。若仍有绕圈，可在高级设置中调低移动倍率。',
    '全部暂停只影响本页规则。硬件页设置的按键规则需单独停用。',
  ] },
  { id: 'hardware', title: '硬件', sub: '检查透传盒子、按键、HDMI 输入和软件环出。', tips: [
    '将鼠标接入透传盒子，串口接到算力盒子。优先使用自动识别，握手成功后查看实际波特率。',
    '普通曲线与个人模板在曲线设置中管理。功能取决于所接盒子的固件支持。',
    '在 HDMI 输入里查看实际分辨率和刷新率。若 Windows 显示的值不同，请检查高级显示中的活动信号模式及复制显示限制。',
  ] },
  { id: 'models', title: '模型库', sub: '模型决定能识别哪些目标。先选已有模型，或从本机导入。', tips: [
    '选择与设备兼容的模型并切换，确认当前模型名称已更新。',
    '导入前确认文件来源可信。转换期间保持供电，在任务列表查看进度。',
    '没有视频输入时可用静态图片验证模型。切换模型后请再次核对检测类别和自动化规则。',
  ] },
  { id: 'plugins', title: '插件中心', sub: '导入规则插件，查看它会添加哪些动作。', tips: [
    '只导入来自可信来源的插件，预览规则与权限后再安装。',
    '安装后在自动化中检查按键冲突和启用状态。先试运行，再根据日志决定是否启用。',
  ] },
  { id: 'system', title: '网络与系统', sub: '连接网络、备份设置或检查软件更新。', tips: [
    '首次设置无线网络时先保留网线。确认新地址能打开管理页，再按倒计时提示确认网络更改。',
    '让本地 AI Agent 连接设备时，进入“系统”，点“初始化 SSH”并复制指引。核对指纹后用鼠标确认。不再使用时可关闭并撤销授权。',
    '升级前导出配置并保管好备份。更新期间保持供电，等待服务重新连接。',
    '连接异常时先运行自检。分享诊断结果前请检查是否含有隐私信息。',
  ] },
  { id: 'feedback', title: '问题反馈', sub: '直接写邮件，或填写问题后预览邮件。', tips: [
    '写明操作步骤、预期结果和实际现象。请勿填写密码、密钥或个人信息。',
    '需要排查画面时再开启抓拍。导出前检查画面和日志，排查后删除不再需要的内容。',
    '邮件会带入问题原文，不会自动脱敏。请在邮件应用中核对后自行发送。',
  ] },
]
