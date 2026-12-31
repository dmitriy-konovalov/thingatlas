# Code review — Standards axis (#292)

## Scope

- Fixed comparison base: `df839b06`.
- Reviewed commits: `bc37d9fc`, re-review `8b2332d5`.
- Diff command: `git diff df839b06...HEAD`.
- Standards sources: `AGENTS.md`, `CONTRIBUTING.md`,
  `docs/agents/issue-tracker.md`, `docs/agents/domain.md`, `GLOSSARY.md`,
  `docs/adr/0022-offline-collection-copies.md`,
  `docs/adr/0024-offline-write-queue.md`,
  `docs/adr/0023-collection-import-and-legacy-label-origins.md` (format
  reference), issue #292, plus the Fowler smell baseline.
- `.github/instructions` patterns cover only backend/frontend code and do not
  apply to this docs-only diff.

## Initial Standards review (`bc37d9fc`)

Hard documented-standard violations: none.

Verified against documented standards:

- Issue #292 is open, assigned and `In progress`; branch and worktree follow the
  one-issue-per-branch rule; the commit is local with no push or PR.
- `docs/agents/domain.md`: settled terms are recorded in `GLOSSARY.md` and
  decisions in `docs/adr/`; ADR 0025 uses glossary terms consistently and names
  ADR 0022/0024 without conflicting with them.
- All seven glossary terms are present with the requested Russian labels; ADR
  0025 has `Status: Accepted`, `Date: 2026-12-31`, `Map: #291`, covers every
  listed decision, and includes all three requested alternatives.
- ADR structure matches the reference ADR 0023; relative links resolve and
  linked ADR titles match file titles.

Judgement calls (non-blocking):

1. ADR 0025 used generic "source"/"source context" where the glossary term is
   "History source".
2. ADR 0025 "Related decisions" named ADR 0020/0021 as plain text while ADR
   0023 links inline.
3. Glossary wording "resetting location overrides" and "confirmed by the
   server" is implementation-adjacent; accepted as non-blocking because
   "location override" is a real domain concept and the issue requires the
   term.
4. The 12-month/100/20,000 limits are restated in Decision, Alternatives and
   Rationale; conventional ADR restatement, not worth extracting.

## Resolution and re-review at `8b2332d5`

- History source usage now uses the glossary term in Context, Decision 2,
  Alternatives and Rationale.
- Inline ADR 0020/0021 links added in "Related decisions".
- Tightened wording removed details not required by issue #292 (newest-event
  truncation indicator, older-archive compatibility, duplication/import
  channel list in Decision 2). No glossary conflict and no new documented
  standard violation or smell introduced.
- Glossary is unchanged from the accepted initial version; all seven terms
  remain present with Russian interface labels and no implementation details.
- Re-read full diff; all relative links in both changed files resolve; external
  links (#291, #292, thingatlas-saas #360) exist; ADR titles in References
  match files.

**Final result at `8b2332d5`: no hard violations; previous judgement calls
addressed; residual notes are non-blocking style only.**

## Verification

- Read full diff `git diff df839b06...HEAD` and
  `docs/adr/0025-entity-history-journal.md`.
- Checked all relative links in `GLOSSARY.md` and ADR 0025; all resolve.
- Checked issue #292 assignment and `In progress` status.
- `git diff --check` — pass.
