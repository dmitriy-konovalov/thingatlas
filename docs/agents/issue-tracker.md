# Issue tracker: GitHub

Issues and specs live in `dmitriy-konovalov/thingatlas`. Pass `--repo dmitriy-konovalov/thingatlas` to `gh issue` commands and use explicit `repos/dmitriy-konovalov/thingatlas/...` paths with `gh api`.

## Ticket operations

- **Publish:** `gh issue create --title "..." --body-file -`. Supply multiline bodies via stdin.
- **Fetch:** `gh issue view <number> --json number,title,body,labels,comments`.
- **List:** `gh issue list` with the relevant `--label` and `--state` filters.
- **Sub-issues:** `gh issue create --parent <parent> ...` or `gh issue edit <parent> --add-sub-issue <child>`. If unavailable, put `Part of #<parent>` at the top of the child body.
- **Dependencies:** `gh issue edit <child> --add-blocked-by <blocker>`. Use `gh issue view <child> --json blockedBy` and count open blockers. If native dependencies are unavailable, record `Blocked by: #<n>` in the issue body.
- **Triage:** use `gh issue comment` and `gh issue edit --add-label` or `--remove-label`. Post the resolution before `gh issue close`.

## Pull requests as a triage surface

**PRs as a request surface: no.**

## Wayfinding

- Use a GitHub issue labelled `wayfinder:map` for Notes, Decisions-so-far and Fog. Link tickets as sub-issues and label them `wayfinder:<type>` (`research`, `prototype`, `grilling`, or `task`). If native sub-issues are unavailable, list the children in the map's task list.
- Pick the first open, unassigned child with no open blockers, in map order. Claim it with `gh issue edit <n> --add-assignee @me`.
- Post the result in the ticket, close it, then link to the result from Decisions-so-far on the map.
