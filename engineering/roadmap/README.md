# 实施路线图

路线图记录仓库级重要目标、依赖、验收条件和简洁当前状态，不替代源码契约、架构决策或 Issue 追踪。

- [保留的后续事项](retained-followups.md)：从已停用任务目录中筛选保留的有效后续项与长期约束。

## 专项实施路线

- [MVP 实施计划](MVP实施计划.md)
- [Build Center](build-center.md) 与 [Build Domain v2](build-domain-v2.md)
- [Task 执行运行时实施计划](Task执行运行时实施计划.md) 与 [Task 提交生命周期实施计划](Task提交生命周期实施计划.md)
- [MCP 运行时实施计划](MCP运行时实施计划.md)
- [Platform Self-Update](platform-self-update.md)
- [Graft 响应式架构迁移路线](Graft响应式架构迁移路线.md)
- [运行时组合与资源治理实施路线](运行时组合与资源治理实施路线.md)
- [配置治理实施路线](配置治理实施路线.md)
- [网络连通性诊断实施计划](网络连通性诊断实施计划.md)
- [消除性操作契约收敛实施计划](消除性操作契约收敛实施计划.md)
- [跨边界契约投影实施计划](跨边界契约投影实施计划.md)

## 状态与维护规则

- 状态使用 `planned`、`in_progress`、`blocked`、`done`、`deferred`。状态变化必须基于当前源码与实测证据，不继承历史勾选或旧 PR/分支状态。
- 复用已有条目，仅在目标、依赖、验收边界或状态发生实质变化时更新。
- 禁止为任务、会话或执行轮次新增恢复文档、tracking/trace 文件、命令流水或 agent 交接记录；具体验证过程留在 PR 或对话中，源码与长期文档变更由 Git 保存。
