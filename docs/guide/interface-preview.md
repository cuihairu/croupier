---
title: Interface Preview
---

# Interface Preview

All screenshots below come from a **real, running Croupier stack** (the docker compose quick-start stack, see Quick Start) — not mockups or design drafts.

Screenshot environment:

- Game/environment: `default` / `dev`, with 19 functions registered by the SDK example demo service
- Data is demo data; some entries in the approval list come from the product's built-in demo approval seeds (auto-seeded in dev mode, written to the configured approvals store — `internal/svc/approval_seed.go:135`)
- Theme: **the screenshots show the light preset**, but theme switching (blue/inkpink × light/dark/system) is available in production builds too (`web/src/app.tsx:212,222`, `web/src/utils/themeMode.ts`); the online form is exactly what the screenshots show under the light preset
- Contrast: the light theme keeps all text/background pairs at WCAG AA or better; the four-combo (blue/inkpink × light/dark) sweep is covered by the dashboard a11y spec (`web/e2e/a11y-dashboard.spec.ts`) and the audit note [2026-10-31 UI audit](../review/2026-10-31-ui-audit-impeccable.md)

## Login

![Login page](../screenshots/ui/01-login.webp)

The unified login entry. Where the admin account comes from is covered in Installation (the bootstrap account in the first-start log; `admin` for the quickstart demo stack).

## Console home

![Console home](../screenshots/ui/02-console-home.webp)

The workbench home after login: the left side shows the permission-trimmed function navigation, and the home page summarizes entry states across the three pipelines — capability supply, page assembly and run delivery. The top-right global game/environment switcher links all page data to the scope.

## Function catalog (capability supply layer)

![Function catalog](../screenshots/ui/03-functions.webp)

The function catalog is the capability supply layer: it shows registered functions' descriptors, enable state, instance overrides and invocation entries, and hosts no page UI — operator-facing pages are assembled and published in Page Studio based on PageSpecs. The screenshot shows 19 functions and 5 resources registered by the example demo.

## Function invocation

The schema form is generated automatically from the function descriptor's `inputSchema`, with required-field validation and enum constraints — no hand-written UI per function:

![Invoke · schema form](../screenshots/ui/04a-invoke-form.webp)

Submitting returns a structured result immediately (formatted / raw JSON views toggleable), with routing and latency info attached:

![Invoke · success response](../screenshots/ui/04c-invoke-result.webp)

## High-risk operation approval flow

A high-risk function with an approval policy declared (in the screenshot, `player.delete`, danger level) does **not** execute directly after submission — the caller receives a ticket number and the operation enters the approval center for two-person review:

![High-risk operation triggering the approval flow](../screenshots/ui/05-invoke-approval-required.webp)

The approval center has tabs for "Awaiting my approval / Approved by me / All", with risk marks and sources (invoke call / page trigger) on high-risk items:

![Approval center](../screenshots/ui/06-approvals.webp)

The approval detail shows the requester, target function, game/environment, routing mode and a masked payload preview, and supports approve / reject with the audit chain recording it:

![Approval detail](../screenshots/ui/07-approval-detail.webp)

## Operations · node maintenance

The operations center provides agent node health state, registered function counts, connection info, and offline/restart actions, filtered by scope across multiple games and environments:

![Node maintenance](../screenshots/ui/08-ops-nodes.webp)

## Execution logs

Every function invocation (from the console, a page, or the SDK/API alike) lands in the execution logs: operator, function, source, state and latency; request/response payloads are masked, and a Trace ID links one invocation chain together:

![Execution logs](../screenshots/ui/10-execution-logs.webp)
