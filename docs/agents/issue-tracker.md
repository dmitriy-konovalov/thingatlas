# Issue tracker: GitHub

Track work requests and specs in issues in `dmitriy-konovalov/thingatlas`; PRs carry changes for review. Pass `--repo dmitriy-konovalov/thingatlas` to `gh issue` commands and use explicit `repos/dmitriy-konovalov/thingatlas/...` paths with `gh api`.

## Ticket operations

- **Publish:** Follow the [contribution policy](../../CONTRIBUTING.md#ai-assisted-contributions). Use the Bug Report form for a public defect. If authorized to publish with `gh`, use `gh issue create --title "..." --body-file - --label LABEL` with the agreed issue text and an existing label. Verify available labels with `gh label list --repo dmitriy-konovalov/thingatlas`. Use `bug` for defects and `internal` for maintainer specs, research, and developer tasks.
- **Gatekeeper:** The [workflow on the default branch](https://github.com/dmitriy-konovalov/thingatlas/blob/main/.github/workflows/issue-gatekeeper.yml) determines which labels it accepts and which rules apply to maintainers and outside contributors. If it requires a missing label or rejects the label used by the form, report the mismatch to a maintainer before publishing. Re-fetch the issue after creation and check again after the gatekeeper has run; an initial `OPEN` alone does not confirm acceptance.
- **Fetch:** `gh issue view <number> --json number,title,body,state,assignees,blockedBy,labels,comments`.
- **List:** `gh issue list` with the relevant `--label` and `--state` filters.
- **Sub-issues:** `gh issue create --parent <parent> ...` or `gh issue edit <parent> --add-sub-issue <child>`. If unavailable, put `Part of #<parent>` at the top of the child body.
- **Dependencies:** `gh issue edit <child> --add-blocked-by <blocker>`. If native dependencies are unavailable, record `Blocked by: #<n>` in the issue body.
- **Verify writes:** Re-fetch the issue or PR after a write and check the field, comment, or link you intended to change.
- **Triage:** use `gh issue comment` and `gh issue edit --add-label` or `--remove-label`. Post the resolution before `gh issue close`.

## Starting work

1. **Check eligibility.** Confirm the issue is open. Check both `blockedBy` and `Blocked by: #<n>` references in the body. Every blocker must be closed.
2. **Confirm assignment.** If unassigned, run `gh issue edit <n> --add-assignee @me` and re-fetch `assignees`. If another person owns the issue or also claimed it, agree on a handoff before proceeding.
3. **Set `In progress`.** After confirming assignment, set the [status of the issue itself](https://docs.github.com/en/issues/tracking-your-work-with-issues/learning-about-issues/about-issue-statuses). Verify the new status before starting work. No project or board is required.

   `gh issue edit` has no status flag in `gh` 2.104.0. Use [`gh api` to update the issue](https://docs.github.com/en/rest/issues/issues#update-an-issue), then read it back. Replace `ISSUE_NUMBER` with the issue number:

   ```bash
   gh api --method PATCH repos/dmitriy-konovalov/thingatlas/issues/ISSUE_NUMBER \
     -f status='In progress'
   gh api repos/dmitriy-konovalov/thingatlas/issues/ISSUE_NUMBER --jq '.status.name'
   ```

   In the GitHub UI, use the status dropdown below the issue title. If you cannot set and verify `In progress`, ask the requester or maintainer to resolve it.

## Wayfinding

- Use a GitHub issue labelled `wayfinder:map` for Notes, Decisions-so-far and Fog. Link tickets as sub-issues. Use the matching `wayfinder:<type>` label (`research`, `prototype`, `grilling`, or `task`) if it exists; otherwise record the type in the map. If native sub-issues are unavailable, list the children in the map's task list.
- Pick the first eligible child in map order and follow [Starting work](#starting-work).
- Record the decision as described in [`AGENTS.md`](../../AGENTS.md), post the resolution in the ticket, then link to it from Decisions-so-far on the map. Close decision-only issues once their resolution is recorded; if a PR delivers the resolution, close the issue through the PR on merge.
