# Upstream issue repairs — 2026-11-29

User scope: analyze all currently open upstream issues, repair confirmed defects in the user fork, create a fork PR, check Linux/Windows CI, and merge when verified. Upstream writes, external-account actions, and updating the running local instance are outside this change.

Use the fork main at 615cfaa as the base. Audit all 17 open issue bodies and available comments. Separate confirmed Hub defects, previously repaired paths, enhancement requests, other repositories, and upstream infrastructure/provider limitations.

Repair a reproduced QR rebind stale in-memory sync-state path in authenticated binding and scan login; preserve provider identity, ownership, existing bot IDs, and installation state. A cleared persisted cursor must be the cursor handed to the new provider. Do not claim all no-inbound upstream reports are solved without a real-account test.

For newline issue271, prove the exact Hub/SDK behavior first. Repair demonstrated markdown stripping that destroys line boundaries if reproduced; preserve single/double newlines in outbound payload regressions. Do not globally double newlines or claim Windows WeChat visual behavior without testing that client.

Keep the already merged outbound policy, installation tool isolation, bot/sender history, and Windows lifecycle behavior. Preserve the existing 16 legacy-root audit failures as separate evidence. No new AI configuration, SDK, scheduler, or user-data deletion feature is required by these defect repairs.

## Confirmed issue258 UI defect added after audit

The API/storage already permit multiple installations, but BotDetailPage replaces install actions with a static installed label. Restore an accessible second-install action for builtin and listed apps, preserve existing cards/handles, and test navigation plus initial installation using existing component mocks. Keep existing installation flow and token/handle semantics. Files: web/src/pages/bot-detail.tsx and bot-detail.test.tsx. Add frontend regression to required CI.
