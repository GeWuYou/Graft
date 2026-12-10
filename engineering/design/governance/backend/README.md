# Backend Governance

This directory is for server-authority and backend-led engineering guardrails.

## Use This Directory For

- API boundary and compatibility governance
- backend security and trust-boundary rules
- database, query, and test-maintainability governance
- backend-side contract and magic-value governance

## Boundaries

- Use `../../domains/` when a design note mainly belongs to one capability area.
- Use `../platform/` when the rule is cross-cutting platform governance rather than backend-authority engineering
  discipline.

## Document Index

- [后端安全与信任边界治理规范](后端安全与信任边界治理规范.md)
- [后端查询与数据库访问治理规范](后端查询与数据库访问治理规范.md)
- [后端测试与可维护性治理规范](后端测试与可维护性治理规范.md)
- [数据库表设计与迁移规范](数据库表设计与迁移规范.md)
- [服务端 API 边界与兼容治理规范](服务端API边界与兼容治理规范.md)
- [队列采用与任务异步化治理规范](队列采用与任务异步化治理规范.md)
