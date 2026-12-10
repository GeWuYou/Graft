# engineering/AGENTS.md

本文件只拥有 `engineering/**` 长期工程文档的组织与维护规则。根 [AGENTS.md](../AGENTS.md) 是唯一启动、授权、验证归属、提交和 closeout authority；复用本轮回执，不重新启动。同时影响 AI 工具、skills、脚本时配合 `graft-ai-governance-audit`，仅覆盖必要 owner。

## Authority and Directory Map

- `design/**`：跨模块长期架构、领域设计与治理规范真相；`design/decisions/ADR-XXX-*.md` 记录影响后续演进的架构决策。
- `roadmap/**`：仓库级分阶段实施路线与[保留的后续事项](roadmap/retained-followups.md)，仅维护目标、依赖、验收与简洁状态。
- `lessons/**`：跨任务可复用的稳定经验与纠错（如迁移、后端、前端、治理）；仅沉淀长期有效教训。
- `templates/adr/**`：新 ADR 最小起始模板，使用后必须去除占位并适配。
- `README.md`：工程文档总索引；新增、移动或删除文档时同步索引与受影响入链。

规则冲突先修最高错误 owner，并同步下游消费方；源码、契约、测试与打包元数据优先于文字说明。

## 过程记录边界与已停用目录

- `ai-plan/` 已停用且被 `.gitignore` 与 CI 门禁禁止跟踪。**严禁重建、维护或强制提交 `ai-plan/`**。
- 严禁在 `engineering/**` 或仓库任何位置提交任务计划、tracking/trace、恢复文档、startup-prompt、恢复点编号、命令流水、逐轮验证清单或 agent 交接记录；改名或换目录同样禁止。
- 多步骤工作和继续历史任务不以生成恢复文档为前提；直接从当前源码、diff 与必要的 `engineering/**` 长期文档重建上下文。
- 临时原始探针、命令日志与工作树私有笔记仅允许放入被忽略的 `.local/`，不强制生成且不得提交。

## Editing Hygiene

- 文档面向长期维护者，使用普通 Markdown 和仓库相对路径；不得包含秘密、凭据、本机绝对路径、用户名、私有地址或个人客户端配置。
- 区分当前事实与目标设计；旧 ADR 若被新方案取代，保留历史正文并显式标记 `Superseded` 指向新权威，不重写历史。
- 变更架构、边界、生命周期或治理规范时，同步核对 `AGENTS.md`、`server/AGENTS.md`、`web/AGENTS.md`、相关 `docs/**` 和校验脚本，避免规则漂移。

## Validation and Closeout

- 纯文档修改运行 `git diff --check`。
- 影响治理规范、skills、AI 工具规范或脚本时运行 `python3 scripts/validate_ai_governance.py` 及受影响的脚本单测。
- 修改数据库迁移治理规范或迁移经验（`design/governance/backend/数据库表设计与迁移规范.md`、`lessons/migrations.md`）时，确认对 live migration preflight 摘要门禁的影响。
- 复用有效检查，遵守根提交门槛与 hooks。规模预算 4096 UTF-8 bytes。
