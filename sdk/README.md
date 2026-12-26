# MTKMBOX · AIyolo 本地扩展 SDK v1

客户可以用 JSON 编写规则插件，或在自己的电脑上用 Python、AI Agent 生成规则草稿。识别与规则执行留在盒子。此包包含接口客户端、规则格式和示例，未提供系统内部实现。

## 不写代码也能试用

1. 在管理页打开「插件」，选择「导入插件」，导入 `examples/center-event.json`。核对名称、检测条件与动作，确认安装。安装不影响其他规则，新增规则全部停用。
2. 到「自动化」先选择「试运行」，再启用示例，确认检测已开启。中心 320 × 320 区域内，连续 3 个有效采样帧出现至少一个置信度 ≥ 0.6 的目标时，查看事件日志。这个示例只记录事件。
3. 编辑后可在插件页导出 JSON。卸载只删除这组规则，建议先导出。插件名称和 ID 由作者填写，当前没有作者签名验证。

## 让 Agent 帮忙

先给 Agent 一个明确的任务，例如「参考示例，把置信度改为 0.8，连续 5 帧才记录，输出新 ID 的插件 JSON」。离线生成文件无需令牌。请人工检查文件再导入。

如需在盒子上校验或提交草稿，使用可信隔离局域网。当前 HTTP 链路没有加密，勿映射到公网。仅在本机配置进程环境变量。请勿把口令、令牌、日志或真实环境信息放进提示词和插件。

- `AIYOLO_HOST` 填盒子的局域网 IPv4 地址，客户端访问默认 HTTP 端口。
- `AIYOLO_TOKEN` 在「自动化 → 规则 JSON 与 AI Agent」按需勾选权限后生成。有效期 1 小时。撤销、重新生成或重启管理服务会让旧令牌失效。只查询能力无需令牌。
- MCP 客户端使用 stdio 启动 `python3`，参数为解压后的 `aiyolo_agent.py` 绝对路径。工具名见下表。无需安装第三方包。只向可信的本地 Agent 授权日志读取，日志内容应当作数据处理。

| 工具 | HTTP 接口 | 所需权限 |
| --- | --- | --- |
| capabilities | GET /api/v1/sdk/capabilities | 无 |
| validate | POST /api/v1/automation/agent | validate |
| propose | POST /api/v1/automation/agent | propose |
| events | GET /api/v1/automation/agent | events |

受限接口使用 `Authorization: Bearer <临时令牌>`。POST 使用 `application/json`，字段为 `op`（工具名）和 `rules`（规则数组）。仅传规则，不传插件外层字段。401 表示需要有效令牌，403 表示权限不足，400 表示请求或规则校验失败。

在解压目录中运行以下 Python 代码，需要校验和草稿两项权限。

```python
import json
from pathlib import Path
from aiyolo_agent import request

print(request("capabilities"))
rules = json.loads(Path("examples/center-event.json").read_text(encoding="utf-8"))["rules"]
print(request("validate", rules))
print(request("propose", rules))
```

提交会覆盖上一份待审草稿，草稿只保存在内存中。在网页查看并追加为停用规则，确认后手动启用。Agent 令牌不具有安装、保存、启用、升级、执行脚本或直接发送串口命令的权限。

## 插件格式

使用 UTF-8 JSON，导入文件最多 24,000 字节，`schema` 固定为 1。填写唯一的分段小写 ID（如 `sample.office`）、展示名和三段数字版本。每个插件含 1 至 16 条规则，盒子总计最多 32 条。同一 ID 升级需先导出并卸载旧版。禁止嵌套或添加未知字段。字段类型与基础范围见 `plugin.schema.json`，跨字段条件以板端校验为准。

- `button` 选 none、left、middle、right、side1 或 side2。仅按键模式必须选择物理按键。选用按键时需先松开再按住。
- `when` 选 present、absent 或 button。消失需先检测到目标。断流不算消失。
- `class_id` 为 -1 时匹配全部类别。`score` 为置信度下限。`roi` 为以 HDMI 画面中心为基准的正方形边长，0 表示整个检测区域，按检测框中心判断。
- `count` 为最低目标数，`frames` 为连续采样帧数，`cooldown_ms` 为冷却毫秒数。
- `action` 支持 event 记录事件、start_detection 启动检测（仅按键条件）、stop_detection 暂停检测、circle_test 固定转圈测试（会移动真实指针，必须按住物理键，不能由消失触发）。同时按住多个移动键会暂停移动。

### 按住跟随移动目标

先在 capabilities 的 actions 中确认包含 `follow_target`。将规则的 action 设为 `follow_target`，when 设为 `present`，button 指定一个实体按键，`radius_px` 设为 0 至 32 的整数。省略或设为 0 时取框中心，建议从 4 开始。启用前请先试运行。同一按键只能启用一条控制动作，纯日志可以共用。分配不同按键可以分别启用，自动执行模式下启用即生效，服务重启自动加载。全部暂停和试运行会保留至手动恢复。

使用 3D 固定准星。命中时在目标框内抽取一个偏移并保持，每个有效新帧都计算当前落点相对裁剪区中心的偏差（320 × 320 时中心为 160, 160），逐轴乘以倍率并取整。偏差换算后为零时不发送位移，松键或丢失目标即停止发送。带跟踪 ID 时只跟随原 ID，无 ID 时取最近的同类目标。此模式不适用于自由移动的桌面指针。按实际输入帧间隔调整采样。跟随规则支持可选布尔字段 `anti_overshoot`，默认关闭，收到写入确认后按随后采集的有效新帧计算。设为 `true` 后额外等待一个输入帧周期，核对画面变化与落点修正，快速反向时降低倍率。默认单轴容差为 2 px，保持按住时持续观察同一目标，确认新偏移后自动修正，无需重新按键。忽略重复帧和过期画面，时限为三个输入帧周期，最低 20 ms、最高 100 ms。冷却仅限制重新触发。

跟踪目标规则支持以下近中心减速参数。开启后，每轴按距离单独计算，不增加等待。省略新增参数可保持原有减速行为。可通过 capabilities 核对支持范围。

| 字段 | 取值 | 默认值 | 作用 |
|---|---|---|---|
| `slowdown_px` | 0 或 5～8192 的整数 | 0 | 0 关闭，非零为减速起始距离，单位 px |
| `stop_px` | 0～32 的整数，须小于起始距离 | 4 | 单轴偏差不超过此值时停止 |
| `slowdown_power` | 0.5～2 | 1 | 减速强度，越大越慢 |
| `reverse_damping_pct` | 0～100 的整数 | 50 | 快速反向时的额外减速上限，单位 % |

关闭时请省略后三项。开启时，停止范围以外的常规倍率为 `scale * min(1, abs(offset) / slowdown_px) ** slowdown_power`。100 ms 内反向时额外衰减，越接近中心衰减越大。启用 `anti_overshoot` 时沿用其反向修正逻辑。

跟随规则支持可选数字字段 `scale_x` 和 `scale_y`，分别控制水平和垂直位移。每轴默认 1，范围 0.01 至 4。请先检查 capabilities 的 `move_scale`，旧版本可能不接受这两个字段。逐轴换算公式为新倍率 = 测试时倍率 × 目标距离 ÷ 实际移动距离。效果受电脑指针加速影响。
