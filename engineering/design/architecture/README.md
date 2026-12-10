# Architecture

This directory is for repository-wide structural design truth.

## Use This Directory For

- backend/module baseline architecture
- frontend shell and module structure
- cross-repository structural design that explains how major layers fit together
- navigation and resource-route information architecture

## Do Not Use This Directory For

- capability-specific product design
- topic-local migration notes
- long-lived guardrails that fit better under `../governance/`

## Current Scope Note

The baseline architecture authorities now live in this directory. Keep new repository-wide structural design documents
here instead of restoring them to the `engineering/design/` root.

## Navigation And Routes

- [导航与资源路由信息架构规范.md](导航与资源路由信息架构规范.md) is the authority for Graft's visible navigation domains,
  resource-oriented UI routes, global entries, and runtime/source placement rules.
- [项目文件组织与扩展点设计.md](项目文件组织与扩展点设计.md) is the authority for the target server layout, Provider/
  Adapter/Integration boundaries, independent Agents, runners, deployments, and conformance fixtures.
- [运行时组合与资源治理设计.md](运行时组合与资源治理设计.md) is the authority for runtime resource ownership,
  bounded capability visibility, and composition-unit lifecycle/cleanup declarations across Runtime, Module, Provider,
  Agent, Runner, Task Runtime, event, and realtime boundaries.

## Document Index

- [Queue Adoption Audit](<Queue Adoption Audit.md>)
- [Build Domain v2](build-domain-v2.md)
- [Build Domain v2 Credential and Telemetry Authority](build-domain-v2-credential-and-telemetry-authority.md)
- [Build Domain v2 Provider SDK SPI](build-domain-v2-provider-sdk-spi.md)
- [Credential Vault and Runtime Target Agent Protocol](credential-vault-and-runtime-target-agent-protocol.md)
- [Docker Build Center](docker-build-center.md)
- [任务执行运行时设计](任务执行运行时设计.md)
- [前端架构设计](前端架构设计.md)
- [模块与依赖注入设计](模块与依赖注入设计.md)
- [运行目标与基础设施信息架构设计](运行目标与基础设施信息架构设计.md)
- [项目设计](项目设计.md)
- [首页工作台与 Dashboard 贡献设计](首页工作台与Dashboard贡献设计.md)
