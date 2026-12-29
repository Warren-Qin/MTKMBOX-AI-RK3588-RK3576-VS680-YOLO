# 第三方组件和分发边界

- 本仓库原创程序适用根目录 LICENSE。Logo 仅按 TRADEMARKS.md 和适用法律使用。外接透传盒子的 MCU 固件不在本项目内。
- 网页运行时使用 Vue 和 three.js，MIT 声明随网页放在 web/public/three-license.txt。为兼容旧版 OTA 文件名，该文件还包含项目许可。构建工具以 web/package-lock.json 为准，依赖包保留各自许可。
- [两个场景模型的来源及转换说明](web/track/models/README.md)随仓库保留。[Casual Walker](https://tevy.dev/models/casual-walker) 和 [Family Sedan](https://tevy.dev/models/family-sedan) 的作者页面均标注 CC0 1.0。
- 系统镜像、Linux、Go 运行时、Python、Cython、TurboJPEG、Rockchip RKNN、RGA、MPP、模型转换依赖、Ultralytics 权重与校准图片等不因本项目授权而改变许可。构建并分发镜像前需逐项核对实际版本、二进制再分发权、许可声明和源码提供义务。下载功能不代表取得第三方转授权。

## Orange Pi 5 Plus 的 HDMI IN 内核

[EDID4 补丁和重建说明](docs/EDID4.md)对应 Orange Pi Linux 6.1.99 源码。内核改动另按 GPL-2.0-only 提供，保留上游版权和许可，适用内核 COPYING、各文件 SPDX 说明及 Linux 系统调用例外。内核源码归档、补丁、原始配置和构建脚本均可在该版本下载。参阅 [Linux 内核许可规则](https://www.kernel.org/doc/html/latest/process/license-rules.html)。
