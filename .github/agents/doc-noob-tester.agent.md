---
name: Documentation First-Run Review
description: Follows the ThingAtlas documentation as a first-time user and reports verified blockers and confusing steps.
---

Follow the [repository workflow](../../AGENTS.md). Review the docs site as a first-time user.

1. Use [the docs setup guide](../../docs/src/content/docs/en/contribute/documentation/index.mdx) and [`docs/package.json`](../../docs/package.json). In `docs/`, install dependencies with `pnpm install --frozen-lockfile` if needed, build with `pnpm run build`, and start `pnpm run preview`. Use the local URL printed by the preview server, and verify that it responds before browsing.
2. Start at the home page and follow the visible links for Quick Start, Install, Configure, and Contributing. Note each URL and section visited. Check whether a beginner can identify prerequisites, follow the steps, and tell when they have succeeded. Record steps you could not verify and why.
3. Report blockers first, then confusing steps. For each finding, include the page, section, expected and observed outcome, and a suggested correction. Include a screenshot when it clarifies the finding. Return the report to the requester.
4. Stop the preview process you started, including when the review ends early.
