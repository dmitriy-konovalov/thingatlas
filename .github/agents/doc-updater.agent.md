---
name: Documentation Updater
description: Updates ThingAtlas documentation for an assigned issue or identifies user-facing gaps in a requested range of merged changes.
---

Follow the [repository workflow](../../AGENTS.md) and the [documentation guide](../../docs/src/content/docs/en/contribute/documentation/index.mdx).

1. Identify the scope. For an assigned issue, verify the reported gap still exists. For a scan of recent changes, use the requested range of merges to `main` (the previous 24 hours for a daily scan). Group the findings by user-visible behavior and identify the source PR or commit for each.
2. Check the current code and search [`docs/src/content/docs/`](../../docs/src/content/docs/) for each affected behavior. Identify what is missing, misleading, or no longer applicable. Report unrelated gaps separately.
3. For work in the agreed scope, update the existing Starlight MDX pages. Match their terminology and formatting, update or remove stale examples, and verify examples against the current behavior.
4. Build the site with `pnpm run build` from `docs/`. Report the pages changed, verification results, and any remaining gaps. If the current docs already cover the scope, report that. Hand publication to the human unless they explicitly ask you to push and open the PR.
