# Issue tracker: GitHub

Issues and specs live in `dmitriy-konovalov/thingatlas`. Pass `--repo dmitriy-konovalov/thingatlas` to `gh issue` commands and use explicit `repos/dmitriy-konovalov/thingatlas/...` paths with `gh api`.

## Ticket operations

- **Publish:** `gh issue create --title "..." --body-file -`. Supply multiline bodies via stdin.
- **Fetch:** `gh issue view <number> --json number,title,body,state,assignees,blockedBy,labels,comments`.
- **List:** `gh issue list` with the relevant `--label` and `--state` filters.
- **Sub-issues:** `gh issue create --parent <parent> ...` or `gh issue edit <parent> --add-sub-issue <child>`. If unavailable, put `Part of #<parent>` at the top of the child body.
- **Dependencies:** `gh issue edit <child> --add-blocked-by <blocker>`. Check `blockedBy` and any `Blocked by: #<n>` references in the issue body. Start only once every blocker is closed. If native dependencies are unavailable, record `Blocked by: #<n>` in the issue body.
- **Claim:** Check that the issue is open and unassigned, then run `gh issue edit <n> --add-assignee @me`. Re-fetch `assignees` before starting to confirm the assignment and catch another claim made in parallel.
- **Verify writes:** Re-fetch the issue or PR after creating or updating it and check the fields, comment, or link you intended to change.
- **Triage:** use `gh issue comment` and `gh issue edit --add-label` or `--remove-label`. Post the resolution before `gh issue close`.

## Pull requests as a triage surface

**PRs as a request surface: no.**

## Wayfinding

- Use a GitHub issue labelled `wayfinder:map` for Notes, Decisions-so-far and Fog. Link tickets as sub-issues and label them `wayfinder:<type>` (`research`, `prototype`, `grilling`, or `task`). If native sub-issues are unavailable, list the children in the map's task list.
- Pick the first eligible child in map order and follow **Claim** above.
- Record the decision as described in `AGENTS.md`, post the resolution in the ticket, then link to it from Decisions-so-far on the map. Close decision-only issues once their resolution is recorded; if a PR delivers the resolution, close the issue through the PR on merge.
