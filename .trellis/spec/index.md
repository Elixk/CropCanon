# CropCanon 工程规范索引

本目录维护 `CropCanon` 仓库的长期不变工程约束与模块契约。确认生效的新边界通过 `mini-trellis-update-spec` 晋升至此。

## 基线约束

- **上游与许可证**：基于 `Tencent/WeKnora v0.9.0`（`upstream`，`pushurl=no_push`）二开并独立维护 `CropCanon`；沿用 `LICENSE`（MIT）并保留上游版权与 `THIRD_PARTY_NOTICES.md`。
- **隐私与脱敏**：源码、注释、文档与提交信息严禁出现本机私有用户路径、主机明文口令或 API Key；仓库本地 Git 作者固定使用匿名标识。
- **工作流与交付**：遵循 [三工具共存说明](../../docs/workflows/THREE_TOOL_WORKFLOW.md) 与 [辅助能力与治理详解](../../docs/workflows/AUXILIARY_AND_HARNESS_GUIDE.md)。
