# 只读 CLI 诊断与预检（`diagnose` / `preflight`）约定

本文档定义 Graft 服务端 CLI 只读诊断与预检子命令的统一模式，避免排障脚本散落或引入隐蔽的写入副作用。

## 核心约束

所有新增在 `graft diagnose`（及遵循本模式的新 `preflight`）下的子命令必须同时满足以下四项约束：

1. **显式配置输入**：
   - 必须通过显式 CLI 参数传入输入来源（如 `--env-file`、`--compose-file`、`--set` 或显式开启 `--allow-process-env`）。
   - 禁止静默自动发现当前目录或父目录中的 `.env` 文件（`input.discover_env_file` 固定为 `false`）。
   - 敏感配置值（如密钥、密码、Token）不得写入标准输出、错误输出或结构化报告。
2. **严格只读**：
   - 不得创建、修改、删除或重命名任何本地文件或目录。
   - 涉及数据库查询的检查必须在只读事务（`sql.TxOptions{ReadOnly: true}`）中执行并始终 `Rollback()`。
   - 不得触发迁移、启动后台守护进程或修改外部运行时状态。
3. **禁止自动修复**：
   - 诊断输出固定声明 `auto_repair: false`。
   - 发现配置缺失、契约冲突或状态异常时仅报告事实与诊断码，不得尝试原地补写、修正或恢复状态。
4. **显式完整性判定与失败关闭（fail-closed）**：
   - 每次运行必须在输出中显式给出 `completeness` 判定（包含 `complete`、`expected_checks`、`executed_checks`、`passed_checks`、`failed_checks`、`incomplete_checks`、`skipped_checks` 与 `incomplete_reasons`）。
   - 扫描过程中任何检查未执行、被取消、因输入不可读而无法判定，或未注册任何检查项，均判定为 `complete: false`、`status: "incomplete"`，并以非零退出码结束。
   - 退出码语义：
     - `0`：全部预期检查均完整执行且全部通过（`complete == true && status == "ok"`）。
     - `1`：全部预期检查完整执行，但至少一项检出失败（`complete == true && status == "failed"`）。
     - `2`：扫描不完整（`complete == false`）或命令参数/输入错误。

## 统一输出契约

所有 `graft diagnose <subcommand>` 支持 `--format text|json`，结构化 JSON 顶层字段由 `server/internal/cli/diagnose.go` 的 `DiagnosticReport` 统一持有：

```json
{
  "schema_version": 1,
  "command": "graft diagnose preflight",
  "read_only": true,
  "auto_repair": false,
  "input": {
    "env_file": ".env",
    "compose_file": "compose.yml",
    "override_count": 0,
    "allow_process_env": false,
    "discover_env_file": false
  },
  "status": "ok",
  "completeness": {
    "complete": true,
    "expected_checks": 2,
    "executed_checks": 2,
    "passed_checks": 2,
    "failed_checks": 0,
    "incomplete_checks": 0,
    "skipped_checks": 0
  },
  "checks": [
    {
      "name": "compose-contract",
      "status": "passed",
      "summary": "compose topology and contract rules passed"
    },
    {
      "name": "config-contract",
      "status": "passed",
      "summary": "configuration contract passed (12 resolved keys)"
    }
  ]
}
```

## 现有命令与边界

- `graft diagnose preflight`：离线检查显式指定的 `--env-file`、`--compose-file`、`--set` 或 `--allow-process-env` 配置与 Compose 契约，不连接数据库或 Docker daemon。
- `graft migrate preflight --manifest <path>`：在只读 PostgreSQL 事务中执行迁移 sidecar 声明的只读前置校验，保持现有参数与 Compose 启动集成兼容。
- `graft runtime mode preflight --mode <local|agent> --format <text|json>`：只读查询未结算任务/提交/租约以判定执行模式切换是否就绪，保持现有参数与 Compose 启动集成兼容。

## 新增诊断子命令清单

按需在 `server/internal/cli/` 新增具体领域诊断子命令时，必须：

1. 将检查项封装为 `DiagnosticCheckSpec`，通过 `RunReadOnlyDiagnostics`、`WriteDiagnosticReport` 与 `DiagnosticReportExitError` 统一编排。
2. 编写单元测试覆盖：
   - 显式输入校验与非法格式拒绝；
   - 完整通过（退出码 `0`）、完整失败（退出码 `1`）与扫描不完整/上下文取消（退出码 `2`）；
   - **无写副作用测试**：对比执行前后目标目录/只读目录的文件清单与 SHA-256 摘要（或数据库只读事务与回滚断言），确保失败场景下同样零写入、零自动修复；
   - 敏感值防泄漏测试。
