# 符号级代码锚点与双维验收流水线

## 一、Code-Anchor 机制

在 Note 中使用 `Code-Anchor: path/to/file#symbol[@hash]` 关联核心实现符号。
代码发生实质变更后，运行 `threel anchor refresh` 自动比对 AST/函数体并刷新内容哈希。

## 二、双维验收

运行 `threel verify` 顺序执行：
1. Agent Notes 格式与生命周期目录检查；
2. Markdown 跨文档链接与死链检查；
3. 符号级锚点有效性与代码复杂度检查；
4. Mancode 本地脱敏与私有凭据泄漏扫描；
5. 工作流自动化回归测试套件。

可在 `.threel/config.json` 中配置 `sanitization`（"warn"/"error"）及 `legacyNotes` 历史 Note 豁免列表；准备公开的项目应将脱敏级别设为 `"error"`。
