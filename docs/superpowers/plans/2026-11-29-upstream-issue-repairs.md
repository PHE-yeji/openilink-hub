# Upstream Issue Repairs Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Repair reproducible open-issue defects and merge a verified fork PR.
**Architecture:** Keep existing API/provider/store boundaries, test with isolated SQLite and mock HTTP/provider fixtures. Existing global configuration and release behavior remain unchanged.
**Tech Stack:** Go, SQLite/PostgreSQL, pinned pnpm frontend, native Windows/Linux Actions.
**Spec:** docs/superpowers/specs/2026-11-29-upstream-issue-repairs.md

## Global Constraints

- Fork PHE-yeji/openilink-hub only; no upstream mutations or real external-account messages.
- Keep the live local instance and its data untouched.
- Mandatory package/regression/vet/race gates must pass; full legacy root failures remain separately audited.

## Review Focus

- Exact provider-ID and same-iLink-user rebind both discard stale sync cursors before starting.
- Login and authenticated bind preserve ownership and report startup/persistence errors correctly.
- Plain single/double newlines survive SDK text transport; markdown list whitespace does not swallow prior newlines.
- Existing command, secure outbound, tool isolation, bot history and Windows behavior remain compatible.
- Provider/client limitations are not represented as proven fixes in the issue audit.

### Task 1: Issue audit and reproducible rebind repair

Files: internal/api/bot_handler.go, internal/api/auth_scan.go, new focused *_test.go, docs/upstream-issue-audit-2026-11-29.md.
- [ ] Read all open issue bodies/comments and document priorities/evidence.
- [ ] Write a failing mock-provider/SQLite rebind test for both QR entry points and both identity matches.
- [ ] Confirm the failure is an old in-memory cursor, then minimally reload/reset the object used by StartBot.
- [ ] Exercise persistence/startup failures without falsely reporting connected.
- [ ] Run focused API tests and independent review.

### Task 2: Newline investigation and proven text repair

Files: internal/ai/stripmd.go, internal/ai/stripmd_test.go, focused provider text payload tests.
- [ ] Reproduce line-boundary removal before lists/headings if present.
- [ ] Restrict indentation matching to horizontal whitespace while retaining existing markdown semantics.
- [ ] Verify raw SendText/Push payload preserves single/double newlines, CRLF and literal backslash-n as appropriate.
- [ ] Run focused AI/provider tests and independent review.

### Task 3: Fork PR, checks and merge

- [ ] Run native application packages, vet, race, critical SQLite/history/App/media integration and legacy root audit.
- [ ] Build frontend; create and push codex branch and open PR against fork main.
- [ ] Wait for native Windows and Linux CI, inspect regression/legacy evidence.
- [ ] Merge expected head SHA only after passing gates; verify final main tree and PR merged state.

## Confirmed issue258 UI defect added after audit

The API/storage already permit multiple installations, but BotDetailPage replaces install actions with a static installed label. Restore an accessible second-install action for builtin and listed apps, preserve existing cards/handles, and test navigation plus initial installation using existing component mocks. Keep existing installation flow and token/handle semantics. Files: web/src/pages/bot-detail.tsx and bot-detail.test.tsx. Add frontend regression to required CI.
