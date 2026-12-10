# Graft 工程文档

`engineering/` 存放 `Graft` 具有持续维护价值的架构设计、治理规范、架构决策（ADR）、实施路线与稳定经验。源码、OpenAPI 契约与测试定义当前行为；用户面向文档位于 [docs/](../docs/)。

`engineering/AGENTS.md` 是 `engineering/**` 的维护规范，根 [AGENTS.md](../AGENTS.md) 是仓库唯一的启动、授权、验证与交付权威。

## 目录结构

- [AGENTS.md](AGENTS.md)：`engineering/**` 维护与文档边界规则。
- [design/](design/README.md)：仓库级长期架构、领域设计、治理规范与架构决策（`design/decisions/ADR-XXX-*.md`）。
- [roadmap/](roadmap/README.md)：仓库级分阶段实施路线与[保留的后续事项](roadmap/retained-followups.md)。
- [lessons/](lessons/README.md)：跨任务可复用的稳定经验（后端、前端、迁移、治理）。
- [templates/](templates/README.md)：新建 ADR 等长期工程文档的最小起始模板。

## 与其他目录的边界

- `.ai/environment/`：由脚本生成的本机工具与能力清单，不属于手写工程文档。
- `.local/`：被 Git 忽略的临时探针、原始日志与本地草稿空间，按需使用，永不提交。
- `ai-plan/`：**已停用**，由 `.gitignore` 与 `scripts/validate_ai_governance.py` 禁止重建或跟踪；历史任务追踪与归档留存于 Git 历史，不再维护。
