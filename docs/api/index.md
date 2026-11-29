---
title: API overview
---

# API overview

The REST API serves the operator console, external management systems, and compatible clients. Agent and SDK communication is a separate session protocol; see [Architecture](/architecture/) and SDK Wire protocol.

## Basics

| Item                   | Value                |
| ---------------------- | -------------------- |
| Base path              | `/api/v1/`           |
| Transport              | HTTP or HTTPS        |
| Authentication         | JWT bearer token     |
| Business scope headers | `X-Game-ID`, `X-Env` |
| Control payload        | Protobuf envelopes   |
| Business payload       | UTF-8 JSON           |

Most management operations require an authenticated user and a permission check. Risky function execution may also require an approval and is recorded in the audit stream.

## Primary domains

| Domain                  | Purpose                                                                                                          |
| ----------------------- | ---------------------------------------------------------------------------------------------------------------- |
| Auth and profile        | Local login, external identity providers, permission checks, user profile, and administrator management.         |
| Functions and resources | Register, inspect, invoke, and manage functions; review resource semantics and page proposals.                   |
| Pages and console       | Draft, validate, publish, diff, and roll back operator pages and dynamic menus.                                  |
| Approvals and audit     | Review risky operations and retain administrative evidence.                                                      |
| Operations              | Agents, nodes, registry, monitoring, notifications, backups, certificates, rate limits, and platform operations. |
| Analytics               | Metric queries, behavior, retention, payment, and game-performance reporting.                                    |
| Site settings           | Branding, notification, security, outbound integration, and login-provider configuration.                        |

## Contract discipline

The effective route registration is the source of truth for endpoint existence. A domain should have one canonical page; compatibility pages must be marked as compatibility rather than extended with new semantics. When documentation and code disagree, update the documentation before adding another endpoint.

When a registered endpoint family does not yet have a standalone page, document its handler path in this overview and use the handler as the implementation reference.

### Endpoint families without a standalone page

The route table in `internal/handler/routes.go` is the source of truth. The families below are registered but do not yet have their own API page; the route line is the implementation reference.

| Family              | Registered routes                                                                                                                                                                                                                    | Purpose                                              |
| ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------- |
| Ops - provision     | `POST/GET /api/v1/ops/provision`, `GET /api/v1/ops/provision/:runId`, `POST /api/v1/ops/provision/:runId/{resume,destroy}`, `PUT /api/v1/ops/provision/:runId/protection`, `DELETE /api/v1/ops/provision/:runId` (routes_task.go:223-229) | Provision-engine run lifecycle (terraform/tofu)      |
| Ops - deployments   | `POST/GET /api/v1/ops/deployments`, `GET /api/v1/ops/deployments/:id`, `POST /api/v1/ops/deployments/:id/{start,rollback}` (routes_task.go:254-258)                                                                                  | Deployment engine                                    |
| Ops - agent logs    | `GET /api/v1/ops/agents/:agentId/logs/search` (routes_task.go:143)                                                                                                                                                                   | Agent log tailing/search                             |
| Ops - agent metrics | `GET /api/v1/ops/agent/metrics/history` (routes_task.go:176)                                                                                                                                                                         | Agent metrics history                                |
| Ops - supervisor    | `GET /api/v1/ops/agents/:agentId/supervisor`, `.../supervisor/events`, `.../supervisor/logs` (routes_task.go:84-87)                                                                                                                  | Managed-process supervision                          |
| Ops - alerts        | `GET /api/v1/ops/alerts`, `POST /api/v1/ops/alerts/silence`, `POST /api/v1/ops/alerts/:id/handle` (routes_task.go:100-103; the bare `/alerts` family at routes.go:111 belongs to the flag-guarded protected group)                    | Alert list / silence / handle                        |
| Ops - capture gates | `GET/PUT /api/v1/ops/capture/gates`, `GET /api/v1/ops/capture/gates/versions`, `POST /api/v1/ops/capture/gates/{rollback,validate}` (routes_task.go:181-186)                                                                         | CDC capture policy gates                             |
| Ops - cost control  | `POST /api/v1/ops/cost/estimate`, `GET /api/v1/ops/cost/{summary,idle,budget}`, `PUT /api/v1/ops/cost/budget` (routes_task.go:244-248)                                                                                               | Cost estimation, node cost, idle reclaim, budget     |
| Ops - runbooks      | `POST/GET /api/v1/ops/runbooks`, `GET/DELETE /api/v1/ops/runbooks/:id`, `POST /api/v1/ops/runbooks/:id/run`, `GET /api/v1/ops/runbook-runs`, `GET /api/v1/ops/runbook-runs/:runId` (routes_task.go:150-156)                          | Runbook automation (parameterized OPS-004/006 steps) |
| Approvals           | `GET /api/v1/approvals`, `GET /api/v1/approvals/:id`, `POST /api/v1/approvals/:id/{approve,reject}` (mount routes.go:171, handlers routes_business.go:42-47); list filters `page`/`pageSize`/`status`/`actor`/`functionId`/`mine` (internal/api/approval/dto.go:43-52) | Two-person-rule approval |
| Audit               | `GET/POST /api/v1/audit`, `GET /api/v1/audit/export`, `GET /api/v1/audit/chain/verify` (routes_storage.go:48-51, mounted routes.go:151)                                                                                              | Audit chain query / export / integrity verify        |
| Execution logs      | `/api/v1/execution-logs` family (routes.go:172, `internal/api/executionlog/`)                                                                                                                                                        | Invocation execution-log query                       |
| Config explorer     | `/api/v1/config-explorer` family (routes.go:177, `internal/api/configexplorer/`)                                                                                                                                                     | Read-only config browsing + guarded source editing   |
| Resource catalog    | `/api/v1/resource-catalog` family (routes.go:179, `internal/api/resourcecatalog/`)                                                                                                                                                   | Resource semantic catalog                            |
| DB monitor          | `/api/v1/dbmon` family (routes.go:110, `internal/api/dbmon/`)                                                                                                                                                                        | Database monitoring                                  |
| Terms               | `/api/v1/terms` family (routes.go:141, `internal/api/terms/`)                                                                                                                                                                        | Glossary                                             |
| Dev-domain (dev flag) | `/api/v1/{bugs,tools,releases,hotpatches,cicd}` (routes.go:144-148)                                                                                                                                                                | Internal dev workflows                               |
| Extensions          | `/api/v1/{extensions,agents,platforms}` (routes.go:124-126, extensions flag)                                                                                                                                                         | Extension/platform catalog                           |
| Incidents (ops flag) | `/api/v1/{incident-categories,incidents,incident-reports}` plus external incident API (routes.go:112-117)                                                                                                                           | Incident/bug tracking (external API uses bearer token) |

## Discovery examples

```http
GET /healthz
GET /readyz
GET /api/v1
GET /api/v1/monitoring/healthz
GET /api/v1/monitoring/metrics
GET /api/v1/monitoring/status
```

Health, readiness, and version endpoints are useful smoke checks. Monitoring metrics and status require authentication.

## Related pages

- [Architecture overview](/architecture/)
