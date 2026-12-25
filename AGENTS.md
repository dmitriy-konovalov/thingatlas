## Coding conventions

Use English for code identifiers and comments in source files.

## Agent workflow

Apply the editing and verification rules to every change. Use issue setup for tracked work and changes intended for a PR. Read-only requests and direct local edits without a ticket or PR need no tracker setup.

1. **Start the issue.** Follow [issue tracker operations](docs/agents/issue-tracker.md#starting-work): check blockers, confirm assignment, then set and verify the issue's status `In progress` before starting. For changes intended for a PR, use one issue, one branch and one PR; use a separate worktree per issue for parallel work. Start from the agreed PR base; if local and remote refs differ, check which commits the issue depends on.
2. **Read the rules before editing.** Read all [path-specific instructions](.github/instructions/) whose `applyTo` patterns cover the files you plan to change, even if your tool does not load them. List that directory with hidden files enabled: a `glob` with the default `hidden: false` skips `.github/`, so an empty result does not mean the files are absent. Confirm with `git ls-files .github/instructions` before concluding there are none. For domain or architecture work, read the [glossary and ADR guidance](docs/agents/domain.md) before exploring. When editing the docs site, use the [documentation guide](docs/src/content/docs/en/contribute/documentation/index.mdx). Raise conflicts with an ADR or undecided public contracts in the originating issue or with the requester before implementing that part. Record unrelated findings in their own issue or propose a follow-up.
3. **Verify observable behavior.** Use [`Taskfile.yml`](Taskfile.yml) and [PR CI](.github/workflows/pull-requests.yaml) to choose checks. Use existing API and storage test entry points, and [Playwright E2E](frontend/test/e2e/) for behavior that requires a browser. Add focused tests for new behavior and bug fixes; confirm a new regression test fails with the defect present and passes with the fix. For collection isolation changes, check both allowed access and denial across collections. For schema migrations, verify SQLite and PostgreSQL. For API contract or Ent schema changes, run `task generate` and include the resulting generated changes.
4. **Review the diff.** For a PR, review commits and the diff against the intended base. Review first against the applicable instructions, then against the issue or requested acceptance criteria. Fix gaps and scope creep. Use the [PR template](.github/pull_request_template.md#testing) to account for each material criterion, commands and results, and skipped checks with reasons. Explain decisions that matter to reviewers.
5. **Record decisions.** Put architecture decisions in `docs/adr/`, domain terminology in `GLOSSARY.md`, coding rules in the applicable instructions, and requirement changes in the originating spec or issue. For research or design issues, post the resolution with a link to the recorded decision before closing. If the decision requires no repository change, say so.
6. **Publish only on request.** Do not push branches or open pull requests on your own. Prepare the branch, verification results, and PR notes first; push and open the PR when the human explicitly asks. The human author stays accountable under the [contribution policy](CONTRIBUTING.md#ai-assisted-contributions) and verifies the change. Recommend `Closes #<number>` if merging fully resolves the issue.
7. **Delegate merges explicitly.** The human merges by default. A coordinator may merge pull requests within the scope explicitly delegated by a maintainer, without separate confirmation for each PR. Merge one PR at a time. Before merging, confirm the intended base, completed reviews, resolved review findings, required approvals, no merge conflicts, and passing applicable checks on the current head commit. Require that same head SHA when merging. Do not bypass branch protection or required reviews and checks. Verify that the PR merged into the intended branch and that any issue it was meant to close is closed.

## Tracker reference

- For issue creation, assignment, dependencies, status, and Wayfinding, see [issue tracker operations](docs/agents/issue-tracker.md).
- When triaging an issue, use the [triage label mapping](docs/agents/triage-labels.md).

## Upstream reference

- For intake of stable HomeBox releases, see the [proposed release integration process](docs/agents/homebox-release-integration.md). It has not yet been verified on a real merge; confirm its checklist before relying on it.
