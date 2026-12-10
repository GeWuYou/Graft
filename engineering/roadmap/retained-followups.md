# 保留的后续事项

核对日期：2026-12-10。依据当前 `main` 源码与旧 `ai-plan/public/` 主题的目标、约束和未闭环验收筛选；不继承历史 PR 编号、分支名、恢复点编号或命令流水。各项状态与启动条件在条目中独立维护。

## 首页工作台人工视觉验收与开发预览清理

状态：blocked（等待主检出区人工视觉确认）。

- 生产首页 `/` 与开发预览 `/mock/dashboard-preview` 均已切换为统一工作台布局并通过自动化/机器浏览器检查，但仍需维护者在主检出区实机预览确认主观视觉与信息层级。
- 人工确认通过后，删除开发预览路由 `/mock/dashboard-preview` 及其隔离边界内的固定场景数据。
- 增量类型化 Attention 契约（additive typed attention contract）保持 `deferred`，待出现明确跨模块告警展示需求时再单独立项。
- 依据：`web/src/modules/dashboard/`、`server/internal/dashboard/`、`engineering/design/architecture/首页工作台与Dashboard贡献设计.md`。

## 校验与交付工具主检出区实测

状态：planned。

- 校验证据复用（`scripts/local_validation.py`）、分组检查（`scripts/check_suite.py`）、保守 CI 影响分析（`scripts/ci_impact.py`）、浏览器验收 harness（`scripts/browser_acceptance.py`）、Preview 生命周期与部署一致性检查（`scripts/preview.py`、`scripts/preview_recovery.py`、`scripts/check_deployment_consistency.py`）和 `release-candidate.yml` 已合入主线并通过单测。
- 待主检出区按需补跑：Preview 生命周期冒烟、部署一致性实测、Chromium `local` tier 浏览器验收实跑，以及首次真实 `release-candidate.yml` 手动触发观察。
- 基于 `ci_impact.py` 裁剪 PR workflow job 路径保持 `deferred`，另行立项。
- 依据：`docs/development/validation.md`、`docs/development/preview-lifecycle.md`、`docs/development/browser-acceptance.md`、`docs/operations/release-deployment-consistency.md`。

## GitHub 仓库 Ruleset 与流水线维护清单

状态：blocked（需仓库管理员确认）。

- PR 过期运行取消、超时收口、OpenAPI 破坏性变更门禁与审批台账、可丢弃 PostgreSQL 迁移引导重试和 SSE 竞态修复已落地。
- 仓库管理员仍需按需核对 GitHub branch protection / ruleset 中的必需检查清单。
- 依据：`.github/workflows/pull-request-validation.yml`、`.github/workflows/migration-check.yml`、`scripts/openapi-breaking.mjs`、`openapi/approved-breaking.json`。

## OpenAPI 契约漂移尾项（Strict Server 迁移遗留）

状态：deferred。

- 全部 19 个业务模块（295 个业务操作）已完成 oapi-codegen Strict Server 接口绑定；以下两处已记录漂移待契约 owner 按需收口：
  - Audit 批量删除路径：运行路由挂载 `POST /api/audit/logs/batch-delete`，OpenAPI 声明 `POST /api/audit/logs/deletions`。
  - `trend-range-query` 参数描述声明宽松回退，而 schema 枚举做了严格限定。
- 依据：`server/modules/audit/`、`openapi/`、`engineering/design/governance/backend/服务端API边界与兼容治理规范.md`。

## 响应式布局主检出区视觉复核

状态：planned。

- 共享响应式基础设施、Primitives、Docker 四列表页统一骨架与卡片/表格列定义收敛已全部落地并通过前端门禁。
- 待后续前端主检出区调试时顺带核验四宽度、窄容器、页面切换和网络表单焦点交互。
- 依据：`web/src/shared/responsive/`、`web/src/shared/components/responsive/`、`web/docs/responsive-manifest.md`、`engineering/design/governance/frontend/Graft响应式架构治理规范.md`。

## 中长期演进方向（按需独立评估）

以下方向在旧主题中仍有远期阶段，均标记为 `deferred`，不作为默认活跃队列；未来出现真实业务需求时直接对照当前源码与对应设计/路线图重新立项：

- **Build Domain v2 远期阶段**：Phase 4（制品晋升、OCI 供应链证据、远端/分布式构建器）、Phase 9C/9D（Kubernetes/BuildKit/Kaniko provider 适配器与独立凭证权威）。依据：`engineering/design/architecture/build-domain-v2.md`、`engineering/roadmap/build-domain-v2.md`。
- **Compose 项目管理与远端宿主边界**：多主机/远端宿主边界决策、项目活动归属与草稿/发布/克隆生命周期收口。依据：`server/modules/project/`、`server/modules/deployment/`。
- **破坏性操作外部任务与收口**：存量外部销毁任务按需逐步接入统一销毁回执契约。依据：`engineering/roadmap/消除性操作契约收敛实施计划.md`。
- **RBAC 后续扩展与手写注释存量巡检**：按具体模块需求分批推进，不把旧盘点清单当成默认待办。依据：`server/modules/rbac/`、`engineering/design/governance/ai/代码注释与模块文档规范.md`。
- **自更新中断恢复与跨边界验证**：以 ADR-009（runner 持有活跃态卷，server 仅校验与投影）为准按需补验。依据：`engineering/design/decisions/ADR-009-self-update-controller-state-authority.md`、`engineering/roadmap/platform-self-update.md`。

## 已落地约束与不再续作的旧事务

- **运行时诊断投影与有界自动恢复**：已在主线完成全部实现与隔离探针验收（含 agent 恢复续跑与预算耗尽收敛）；拆分出的过期租约续租/取材/结果/日志状态码缺陷由独立 Issue `#393` 跟踪，不重启旧主题。
- **本地化权威、主题预设治理、任务提交原子化、网络连通性诊断、配置治理、迁移治理、运行时组合治理、跨边界契约投影、TanStack Query 迁移、保存视图与平台能力健康**：均已落地主线；其长期约束保留在对应源码、测试与 `engineering/design/` 规范中，不再维护独立任务追踪目录。
- **历史任务留痕**：旧 `ai-plan/public/**` 归档与过程记录保留在 Git 历史中，不再作为当前任务队列或治理真值。
