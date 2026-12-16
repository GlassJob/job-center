# Job Center 接口文档

统一入口。联调集合：`docs/bruno/`（Admin HMAC 自动签名；executor 含 **WS** 请求 `executor/ws.bru`）、`docs/postman/`（Admin 子集）。

| 通道 | 路径 / 文档 | 状态 |
|------|-------------|------|
| Health | `GET /health/live` · `GET /health/ready` | 可用 |
| Admin HTTP | `/v1/admin/*` | Phase A 可用 |
| Executor **WS 1.1** | `GET /v1/executor/ws` | **主路径**，见 [protocol-websocket-v1.1.md](./protocol-websocket-v1.1.md) |
| Admin executions | `GET /executions` · `GET /executions/stats` · `GET|POST .../jobs/:id/executions` · `GET .../logs` · `POST .../cancel` | 列表 / 统计 / 触发 / 详情 / 日志 / 取消 |
| Admin overview / jobs / instances | `GET /overview` · `GET /jobs` · `GET /jobs/stats` · `GET /instances` | 概览 · 全局任务 · 任务统计 · 全局实例 |
| Go SDK | 仓库根目录 `job-executor-go/` | 协议 1.1 + cancel |

冒烟：`scripts/ws_smoke.py`。

---

## 通用约定

- 时间：UTC；JSON 时间多为 RFC3339 / 协议 `TimeFormat`
- Admin 响应信封：`{ "code": 0, "message": "ok", "data": ... }`；业务错误 `code ≠ 0`
- Admin 鉴权头：`X-JC-Client-Id` / `X-JC-Timestamp` / `X-JC-Nonce` / `X-JC-Operator-Id` / `X-JC-Operator-Name` / `X-JC-Signature`
- Canonical：`METHOD\nPATH\nQUERY\nClient-Id\nTimestamp\nNonce\nOperator-Id\nOperator-Name\nhex(sha256(body))`
- 服务业务编码字段名：`code`（表列与 JSON 均已统一，不再使用 `service_code`）

---

## Admin：服务凭据（与 Executor 相关）

| 方法 | 路径 | 权限 |
|------|------|------|
| GET | `/v1/admin/services/:serviceId/credentials` | `job.credential.view` |
| POST | `/v1/admin/services/:serviceId/credentials` | `job.credential.manage` |
| GET | `/v1/admin/services/:serviceId/credentials/:credentialId` | `job.credential.view` |
| PATCH | `/v1/admin/services/:serviceId/credentials/:credentialId` | `job.credential.manage` |
| POST | `.../credentials/:credentialId/rotate` | `job.credential.manage` |
| DELETE | `.../credentials/:credentialId`（`?hard=true` 硬删） | `job.credential.manage` |

### Create body

```json
{
  "name": "executor-default",
  "allowed_job_codes": ["demo.*"],
  "allowed_ips": ["127.0.0.1", "10.0.0.0/8"],
  "expires_at": null
}
```

- `allowed_job_codes`：`null`=本服务全部 Job；数组可含前缀通配
- `allowed_ips`：`null`/省略=不限制；否则 IP 或 CIDR，用于 **WS HMAC 鉴权**
- 响应 `data` 含一次性 `secret`（WS 签名用）及兼容字段 `token`；视图字段含 `allowed_ips`，**不含** `secret_hash` / `secret_enc`

### Patch body

```json
{
  "name": "executor-default",
  "allowed_job_codes": ["demo.*"],
  "clear_allowed_job_codes": false,
  "allowed_ips": ["127.0.0.1"],
  "clear_allowed_ips": false,
  "expires_at": null,
  "clear_expires_at": true
}
```

`clear_allowed_*` / `clear_expires_at` 用于显式清空。

Rotate 会重新生成 `secret`/`secret_enc`/`secret_hash`；旧行无 `secret_enc` 的凭据需 Rotate 或重建后才能走 WS HMAC。

其余 Admin 资源（services / jobs / states / schedules / audits）见 Bruno 目录；行为与 Phase A 一致。

---

## Admin：API 客户端（HMAC 调用方）

| 方法 | 路径 | 权限 |
|------|------|------|
| GET | `/v1/admin/clients` | `job.client.view` |
| GET | `/v1/admin/clients/:clientId` | `job.client.view` |
| POST | `/v1/admin/clients` | `job.client.manage` |
| PATCH | `/v1/admin/clients/:clientId` | `job.client.manage` |
| POST | `/v1/admin/clients/:clientId/rotate` | `job.client.manage` |
| POST | `/v1/admin/clients/:clientId/revoke` | `job.client.manage` |
| DELETE | `/v1/admin/clients/:clientId` | `job.client.manage` |

### scopes

白名单：`job.service.{view,manage}`、`job.job.{view,manage}`、`job.execution.{trigger,cancel}`、`job.schedule.{view,manage}`、`job.state.{view,manage}`、`job.credential.{view,manage}`、`job.instance.view`、`job.client.{view,manage}`、`job.audit.view`。普通 Create/Patch **不能**写入 `*`（仅 bootstrap/存量）。

### allowed_jobs（任务级资源绑定）

- 字段 `null`（默认）：不限制服务/任务
- 非空数组：仅列出的 `service_id`；未列出的服务一律拒绝
- 条目 `job_codes: null`：该服务全部任务，允许服务级写（凭据/服务 manage，仍需对应 scope）
- 条目 `job_codes: []` 或非空 codes：有限任务；**禁止**该服务 credential/service manage；codes 支持精确 / `prefix.*` / `*`
- 字段空数组 `[]` 非法
- Patch 清空为不限制：`clear_allowed_jobs: true`

受限客户端（`allowed_jobs != null`）额外规则：

- `GET /overview`、`POST /scheduler/regenerate` → 403
- 列表/stats 按绑定过滤；`:serviceId` / `:jobId` 路由硬拦截
- Create job 时 body.`code` 须通过绑定

Create 示例：

```json
{
  "name": "ci-trigger",
  "scopes": ["job.job.view", "job.execution.trigger"],
  "allowed_jobs": [
    { "service_id": "<uuid>", "job_codes": ["demo.*"] }
  ]
}
```

---

## Admin：执行器实例（只读）

| 方法 | 路径 | 权限 |
|------|------|------|
| GET | `/v1/admin/instances` | `job.instance.view` |
| GET | `/v1/admin/services/:serviceId/instances` | `job.instance.view` |
| GET | `/v1/admin/services/:serviceId/instances/:instanceId` | `job.instance.view` |

List query：`page` / `limit` / `status`（`ONLINE`\|`OFFLINE`\|`DRAINING`\|`SUSPECT`\|`REGISTERING`）/ `keyword`（匹配 id、instance_key、hostname、ip）/ 全局列表另支持 `service_id`。

响应字段要点：`instance_key`、`status`、`running_count` / `max_concurrency`（`0` 表示不限制）、`last_heartbeat_at`、`jobs[]`（`job_id` / `job_code` / `job_name` / `handler_version` / `declared_cron` / `declared_timezone` / `declared_data_scope` / `declared_compensation` / `declared_cancellable` / `declared_timeout_seconds`）。未声明时范围、补偿、时区为空字符串，可取消和超时为 `null`；超时 `0` 表示不超时。全局列表含 `service_code` / `service_name`。  
实例由 Executor WS 自注册，本轮不提供创建/踢线等写接口。

---

## Admin：目录

服务目录是全局一棵树。任务目录属于某一个服务。执行器注册不修改目录。

| 方法 | 路径 | 权限 |
|------|------|------|
| GET | `/v1/admin/directories` | `job.service.view` |
| POST | `/v1/admin/directories` | `job.service.manage` |
| PATCH | `/v1/admin/directories/:directoryId` | `job.service.manage` |
| DELETE | `/v1/admin/directories/:directoryId` | `job.service.manage` |
| GET | `/v1/admin/services/:serviceId/directories` | `job.job.view` |
| POST | `/v1/admin/services/:serviceId/directories` | `job.job.manage` |
| PATCH | `/v1/admin/services/:serviceId/directories/:directoryId` | `job.job.manage` |
| DELETE | `/v1/admin/services/:serviceId/directories/:directoryId` | `job.job.manage` |

创建 body：`name`、可选 `parent_id`。名称不能为空，也不能包含 `/`。同一父目录下名称唯一。修改可改 `name` 和 `parent_id`；`parent_id` 为空表示移到根。不能把目录移动到自身或子孙。目录下还有子目录、服务或任务时删除返回 409。

节点字段：`id`、`name`、`parent_id`、`service_id`（服务目录为空）、`path`（如 `京东/海外仓`）。

服务和任务的列表、详情增加 `directory_id` 与 `directory_path`。列表 query `directory_id`：不传表示全部；空字符串表示未归类；传目录 ID 只返回直接挂在该目录下的记录。创建和修改时 `directory_id` 为空表示未归类。

---

## Admin：全局任务 / 概览 / 服务列表

| 方法 | 路径 | 权限 |
|------|------|------|
| GET | `/v1/admin/jobs` | `job.job.view` |
| GET | `/v1/admin/jobs/stats` | `job.job.view` |
| GET | `/v1/admin/overview` | `job.service.view` |
| GET | `/v1/admin/scheduler` | `job.schedule.view` |
| POST | `/v1/admin/scheduler/regenerate` | `job.schedule.manage` |
| GET | `/v1/admin/triggers` | `job.schedule.view` |
| GET | `/v1/admin/triggers/stats` | `job.schedule.view` |
| GET | `/v1/admin/schedules/stats` | `job.schedule.view` |
| GET | `/v1/admin/schedules` | `job.schedule.view` |
| GET | `/v1/admin/services` | `job.service.view` |

- `GET /jobs` query：`keyword` / `service_id` / `status` / `enabled` / `directory_id` / `page` / `limit`。列表项在 `JobView` 上含 `service_code`/`service_name`、`directory_id`/`directory_path`、`data_scope`、`compensation`、`default_timeout_seconds`、`supports_cancel`、`schedules[]` 摘要（含 `timeout_seconds` / `max_retries` / `misfire_policy` / `concurrency_policy`）、`last_execution_id/status/at`。未声明时 `data_scope` 与 `compensation` 为空字符串。
- `GET /jobs/stats` query：与 `GET /jobs` 相同的 `keyword` / `service_id` / `status` / `enabled` / `directory_id`，另加 `schedule`（`on`：有启用中的调度；`off`：没有启用调度。列表接口不接受这个参数）以及 `from` / `to`（RFC3339，对应执行 `created_at`；缺省近 7×24h，最长 90 天，超出则截到结束时间前 90 天）。在数据库内聚合，不返回任务明细。`by_status` 是任务注册状态计数；`by_last_execution_status` 是每条任务最近一次执行的状态计数（按 `created_at`、`id` 取最新一条），没有执行记为 `NONE`。`days[]` 是这些任务在该时间范围内的执行趋势（上海自然日，字段同 `GET /executions/stats` 的 `days`：`date`/`total`/`success`/`failed`/`canceled`/`running`）。受 ACL 过滤。
- `GET /overview` query：`from` / `to`（RFC3339，含时分秒；缺省近 7×24h，最长 90 天）。返回 `service_count` / `job_count` / `enabled_job_count` / `instance_counts` / `execution_today`（上海时区「今天」，与筛选范围独立）/ `execution_days[]`（Asia/Shanghai 自然日分桶，补齐空日，含 `total`/`success`/`failed`/`canceled`/`running`）/ `upcoming[]` / `recent_failed[]` / `unhealthy_instances[]`。
- `GET /scheduler`：三循环工作状态 `claim` / `generate` / `queued`（`phase`：`IDLE`\|`RUNNING`\|`SLEEPING`\|`DISABLED`\|`STOPPED`，含 `detail` / 最近起止时间）。当前无 Prometheus metrics。
- `POST /scheduler/regenerate`：全平台仍会自动排期的排班**先删再插**（同步）。条件是调度启用且有 cron，所属任务启用，所属服务未停用。返回 `total` / `succeeded` / `failed` / `errors[]`。服务或任务停用时会删除其未到期的 `PENDING` 触点并清空 `horizon_at` / `next_fire_at`，取消仍在 `QUEUED` 的执行，不改各条调度的 `enabled`；重新启用后只给仍启用的调度重新生成。到期认领时服务已停用记 `SERVICE_DISABLED`。
- `GET /triggers` query：`schedule_id` / `job_id` / `service_id` / `status`（触点状态：`PENDING` / `CLAIMED` / `FIRED` / `SKIPPED` / `CANCELLED`）/ `execution_status` / `fire_from` / `fire_to` / `fire_slot`（`HH:MM`，上海时刻，在时间范围内再按时分过滤）/ `page` / `limit`。`execution_status` 取对应执行的状态（`PENDING` / `QUEUED` / `DISPATCHING` / `RUNNING` / `RETRY_WAIT` / `SUCCEEDED` / `FAILED` / `CANCELLED` / `TIMED_OUT` / `SKIPPED` / `UNKNOWN`），或 `NONE`（尚未生成执行，或执行记录已不存在；与 `FAILED` 不同）。默认按 `fire_at ASC`；列表项含 schedule/job/service 摘要，以及 `execution_id` / `execution_status`（无执行时后者为空）。
- `GET /triggers/stats` query：`from` / `to`（必填，对应 `fire_at`，RFC3339）/ 可选 `service_id` / `job_id` / `schedule_id` / `status` / `execution_status` / `fire_slot`（与列表同义）；最长 90 天。返回触点 `days[]`（上海自然日：`date`/`total`/`pending`/`claimed`/`fired`/`skipped`/`cancelled`）与 `by_status`。另返回 `execution_days[]`（`date`/`total`/`counts`，`counts` 的键为执行状态或 `NONE`）与 `by_execution_status`。`heat_grain` / `heat_days[]` / `heatmap[]` 是同一筛选下按 `fire_at` 的热力图：范围不超过 7 天为 `minute`（横轴每天的小时，纵轴分钟），更长为 `hour`（横轴日期，纵轴小时）；格子 `date`/`hour`/`minute`/`count`，只返回 count>0。统计范围与上述筛选一致。
- `GET /schedules` query：`service_id` / `job_id` / `enabled` / `keyword`（匹配排班 id/code/name/cron 与任务 code/name）/ `focus`（`missing_next_fire`：已启用有 cron 但无下次触发；`next_24h`：已启用且下次触发在 24h 内；`overdue`：已启用有 cron 且下次触发已过期；`later`：已启用有 cron 且下次触发在 24h 之后；`no_cron`：已启用但无 cron）/ `fire_slot`（`HH:MM`，上海时刻。只保留未来 7 天内、该时分有 `PENDING`/`CLAIMED` 触点的排班）/ `fire_date`（`YYYY-MM-DD`，与 `fire_slot` 一起用时再限定上海日期）/ `page` / `limit`。默认按 `next_fire_at ASC`（空值靠后）；列表项为 `ScheduleView`，含 `service_*` / `job_code` / `job_name` 摘要。受 `allowed_jobs` ACL 过滤。
- `GET /schedules/stats` query：可选 `service_id` / `job_id` / `history_days`（`7` / `30` / `90` / `180`，缺省 30）。返回 `total` / `enabled` / `disabled` / `missing_next_fire` / `next_fire_within_24h`，以及已启用排班的 `next_fire_buckets[]`（`overdue` / `within_1h` / `within_24h`（1h–24h，与前一档不重叠）/ `later` / `missing` / `no_cron`）。另有已生成触点：`upcoming_hours[]`（从当前上海时区整点起 24 小时，`at`/`end`/`count`，只计 `PENDING`/`CLAIMED`）。`fire_grain=minute`、`fire_heat_days[]`、`fire_heatmap[]` 是未来 7 天待触发的分钟图（横轴每天的小时，纵轴分钟，格子含 `date`/`hour`/`minute`/`count`，只返回 count>0）。`history_days`≤7 时 `history_grain=minute`，更长为 `hour`（横轴日期、纵轴小时，格子无 `minute`）。`history_heat_days[]` 与 `history_heatmap[]` 是过去这段时间里状态为 `FIRED` 的热力图。受 ACL 过滤。
- `GET /services` 每条直接带 `job_count` / `instance_count` / `online_instance_count` / `credential_count`（与详情一致）。

---

## Executor WebSocket（主路径）

详见 **[protocol-websocket-v1.1.md](./protocol-websocket-v1.1.md)**。

摘要：

1. `GET /v1/executor/ws`，子协议 `jobcenter.v1`
2. `auth.request` HMAC（secret 不进帧）+ 可选凭据 `allowed_ips`
3. `service.register` → jobs + 调度策略 C（`default_cron`）
4. `service.heartbeat` / `service.unregister`
5. 断连 → `OFFLINE`；同 `instance_key` 顶号 → close `4003`

---

## Admin：手动执行

| 方法 | 路径 | 权限 |
|------|------|------|
| GET | `/v1/admin/execution-logs/stats` | `job.job.view` |
| GET | `/v1/admin/execution-logs` | `job.job.view` |
| GET | `/v1/admin/executions` | `job.job.view` |
| GET | `/v1/admin/executions/stats` | `job.job.view` |
| GET | `/v1/admin/services/:serviceId/jobs/:jobId/executions` | `job.job.view` |
| POST | `/v1/admin/services/:serviceId/jobs/:jobId/executions` | `job.execution.trigger`（兼容 `job.job.manage`） |
| GET | `/v1/admin/services/:serviceId/jobs/:jobId/executions/:executionId` | `job.job.view` |
| GET | `/v1/admin/services/:serviceId/jobs/:jobId/executions/:executionId/logs` | `job.job.view` |
| POST | `/v1/admin/services/:serviceId/jobs/:jobId/executions/:executionId/cancel` | `job.execution.cancel`（兼容 `job.job.manage`） |

执行列表 query：`keyword` / `service_id` / `job_id` / `status` / `instance_id` / `created_from` / `created_to` / `page` / `limit`。  
`GET /executions/stats` query：`from` / `to`（必填，RFC3339，对应 `created_at`）/ 可选 `service_id` / `job_id`；最长 90 天。返回 `days[]`（上海自然日分桶：`date`/`total`/`success`/`failed`/`canceled`/`running`）与 `by_status`（`STATUS -> count`）。另返回 `heat_grain` / `heat_days[]` / `heatmap[]`：范围不超过 7 天为分钟图，更长为小时图，计数是执行条数。  
列表项在 `ExecutionView` 上含 `job_name` / `service_code` / `service_name`（列表省略大体量 `params`/`result`）。  
日志 query：`after`（sequence 游标）/ `limit` / `attempt_id`；Executor `task.log` 写入 `execution_logs`。  
`GET /execution-logs` 与 `GET /execution-logs/stats` query：`from` / `to`（必填，RFC3339，对应 `created_at` 入库时间，最长 7 天）/ `level`（空=DEBUG+INFO+WARN+ERROR，或单选其一）/ 可选 `service_id` / `job_id` / `keyword`（匹配正文）。列表按入库时间倒序。stats 在跨度 ≤48h 时按上海时区小时分桶，否则按自然日，返回 `granularity`（`hour`|`day`）、`buckets[]`（`key`/`debug`/`info`/`warn`/`error`）与 `by_level`。受 ACL 过滤。  
执行详情中的 `attempt` 含日志统计：物理列 `log_{info,warn,error}_{collected,dropped}`；虚拟列 `log_warn_count` / `log_error_count`（= collected + dropped）。也含这次尝试的游标：`state_before` / `state_version` 是派发时的 `job_states.default`，`state_after` 是本次 checkpoint 或 `next_state` 写回的值。列表省略这两段 JSON。

Create body：

```json
{
  "params": { "name": "x" },
  "idempotency_key": "optional-unique-key",
  "instance_id": "optional-prefer-instance"
}
```

`idempotency_key` 只给接口调用方。同一个任务下，相同的值再次调用会返回已有执行，不新建。管理端触发不收集这个字段。

响应：`execution_id` / `status`（`DISPATCHING` / `QUEUED` / `FAILED`）/ `attempt_id` / `instance_id`。  
有 ONLINE 且已 register 该 job、有容量的实例时同步下发 `task.execute`；有 ONLINE 但暂无空位 → `QUEUED`（QueuedScanner 补派）；**无 ONLINE** → 手动触发直接 `FAILED`（`NO_ONLINE_INSTANCE`）；到期 cron 不创建 execution，触点保持 `PENDING`，实例重新 ONLINE 后再继续（逾期走 misfire 策略）。

### Scheduler / Triggers

配置项 `scheduler.*`（默认开启）：`generate_interval=24h` / `horizon=168h`（7 天）/ `claim_lead=1s` / `queue_interval` / `claim_batch` / `queue_batch`。

| 循环 | 行为 |
|------|------|
| Generate | 日扫：**增量**从 `horizon_at`（或 now）补到 `now+horizon`；Create/改 cron·时区/启用/手动 regenerate 走**先删再插** |
| Claim | 有 PENDING：睡到最早 `fire_at`（提前 `claim_lead`）；无 PENDING：只等 `WakeClaim`（不扫库）；due 时 `SKIP LOCKED` → `CronTrigger` |
| QueuedScanner | 扫 `executions.status=QUEUED`，有容量则 `dispatch` |

单排班触点：

| 方法 | 路径 | 权限 |
|------|------|------|
| GET | `/v1/admin/services/:serviceId/jobs/:jobId/schedules/:scheduleId/triggers` | `job.schedule.view` |
| POST | `/v1/admin/services/:serviceId/jobs/:jobId/schedules/:scheduleId/regenerate` | `job.schedule.manage` |

- 单排班 triggers query 同全局（无 `schedule_id`/`job_id`/`service_id`，由路径固定），含 `status` 与 `execution_status`。
- `POST .../regenerate`：该排班先删再插；未启用/无 cron → 400。

手工验收：启 cron schedule → triggers 立刻出现 → 到期建 execution；无 ONLINE 手动触发 → FAILED；有 ONLINE 打满并发 → QUEUED → 腾空位后被扫走；`POST /scheduler/regenerate` 后近端 PENDING 重新对齐。

Cancel body 可选：`{ "reason": "..." }`。

| 状态 | 取消行为 |
|------|----------|
| `QUEUED` / `PENDING` | 直接 `CANCELLED` |
| `DISPATCHING` / `RUNNING` | `cancel_state` → `REQUESTED`/`SENT`，下发 `task.cancel`；收到 `cancelled` 后终态 |
| 已终态 | HTTP 409 |
| 重复取消 | 幂等 OK |

---

## 相关配置

```yaml
security:
  timestamp_skew_seconds: 300
websocket:
  auth_timeout: 10s
  ping_timeout: 60s
  max_message_bytes: 1048576
  send_queue_size: 64
  heartbeat_interval: 10s
  lease_ttl: 30s
scheduler:
  enabled: true
  generate_interval: 24h
  claim_lead: 1s
  queue_interval: 2s
  horizon: 168h
  claim_batch: 50
  queue_batch: 50
```
