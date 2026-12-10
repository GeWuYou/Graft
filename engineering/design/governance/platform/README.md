# Platform Governance

This directory is for cross-cutting platform governance that does not fit one single product domain.

## Use This Directory For

- cache and configuration governance
- localization and shared-asset governance
- logging or other platform-level operating rules
- cross-cutting authority notes that are neither purely backend nor purely frontend

Configuration Schema、`.env`/Compose 校验、启动 preflight 和配置升级诊断由
[配置治理与迁移规范](配置治理与迁移规范.md) 定义；配置值属于部署配置还是 System Config 仍由
[部署配置与运行时策略治理规范](部署配置与运行时策略治理规范.md) 决定。

## Boundaries

- Use `../backend/` or `../frontend/` when authority is clearly concentrated on one side.
- Use `../../domains/` when the document is mainly about one bounded capability area.

## Document Index

- [共享资产复用治理规范](共享资产复用治理规范.md)
- [契约治理与魔法值治理规范](契约治理与魔法值治理规范.md)
- [服务端 Locale 资源归属与迁移设计](服务端Locale资源归属与迁移设计.md)
- [本地化与 i18n 治理规范](本地化与i18n治理规范.md)
- [系统配置模型与渲染设计](系统配置模型与渲染设计.md)
- [缓存治理与系统配置读取加速规范](缓存治理与系统配置读取加速规范.md)
- [跨边界契约投影设计](跨边界契约投影设计.md)
- [部署配置与运行时策略治理规范](部署配置与运行时策略治理规范.md)
- [配置治理与迁移规范](配置治理与迁移规范.md)
