# 任务续作与过程记录边界设计

> **状态说明（2026-12-10）**：旧的 `ai-plan/public/**` 活跃主题目录、`Work Intake` / `Work Contract` 建档链路、`catalog.json` 机器索引与 `graft-multi-agent-loop` 恢复编排体系已正式停用。本文件保留为仓库级任务续作与过程记录边界的长期权威说明。

## 1. 目标

明确长期工程知识与短期任务过程的边界：

- 仓库只提交有持续维护价值的源码、测试、契约与长期工程文档（`engineering/**`、`docs/**`）。
- 避免在 Git 中堆积与当前源码脱节的 tracking/trace、startup-prompt、恢复点编号与多轮执行流水。
- 让任意贡献者或新会话都能直接基于当前代码与真实 diff 可靠续作。

## 2. 续作原则（Source + Diff 优先）

1. **先完成根启动预检**：阅读根 [AGENTS.md](../../../../AGENTS.md) 与 `.ai/environment/tools.ai.yaml`，再按变更域阅读 `server/AGENTS.md`、`web/AGENTS.md` 或 `engineering/AGENTS.md`。
2. **从当前事实重建上下文**：检查当前分支、HEAD、`git status`、`git diff`、受影响源码与测试，以及 [engineering/README.md](../../../README.md) 索引到的相关设计与路线图。
3. **不继承过期历史状态**：不把旧分支、旧 PR 评论、旧勾选清单或历史测试通过数自动当作当前任务状态；状态变化必须以当前源码和实测验证为准。
4. **普通任务与多步骤任务均不要求建计划/恢复文件**：路线图（`engineering/roadmap/`）只在重要目标、依赖、验收条件或状态发生实质变化时复用更新。

## 3. 目录与记录边界

| 内容类型 | 存放位置 | 是否提交 |
| --- | --- | --- |
| 长期架构、领域设计、治理规范、ADR | `engineering/design/**` | 是 |
| 重要目标、依赖、验收与简洁状态 | `engineering/roadmap/**` | 是 |
| 跨任务可复用的稳定教训 | `engineering/lessons/**` | 是 |
| 临时原始探针、命令日志、本地交接笔记 | `.local/**`（Git 忽略） | 否（严禁强加） |
| 历史 `ai-plan/**`（含 `public/`、tracking/trace） | 已停用（`.gitignore` + CI 禁止） | 严禁重建或提交 |

## 4. 禁止事项

- 严禁重建、维护或强制提交 `ai-plan/` 目录。
- 严禁以新文件名或新目录（包括 `engineering/**` 内）提交成对计划/追踪、tracking/trace、恢复文档、startup-prompt、恢复点编号、逐轮验证清单或 agent 交接记录。
- 严禁引入隐藏的外部记忆库（如 `memory` MCP）作为仓库事实或恢复真相。
- 不在 `engineering/**` 或任何受控文档中写入凭据、绝对路径、本机用户名、私有 IP 或个人客户端配置。

## 5. 多代理委派与收口

- 委派边界、子代理模型上限与所有权约束归根 [AGENTS.md](../../../../AGENTS.md) 的 `Delegation` 章节；原 `graft-work-intake`、`graft-ai-plan-governance`、`graft-boot`、`graft-multi-agent-loop`、`graft-multi-agent-batch`、`graft-multi-agent-task` 技能已停用。
- 验证命令、实测结果与未验证缺口在 PR 描述或当前对话中如实报告；Git 历史只记录代码与必要的长期文档变更。
