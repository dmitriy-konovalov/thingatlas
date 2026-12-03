## Coding conventions

Use English for code identifiers and comments in source files.

## Agent workflow

1. **One issue, one branch, one PR.** Start only after all blockers are closed. Claim an unassigned issue and verify the assignment; if someone else owns it, coordinate a handoff first. See [issue tracker operations](docs/agents/issue-tracker.md). For parallel work, use a separate branch and worktree per issue. Start from the agreed PR base; if local and remote refs differ, check which commits the issue depends on before choosing. Before publishing, review the commits and diff against the intended PR base.
2. **Keep the change within scope.** Record unrelated findings in the issue that owns them or propose a follow-up; verify any tracker write by reading it back. If a requirement contradicts an ADR or leaves a public contract undecided, raise it in the issue before implementing that part. Explain local decisions that matter to reviewers in the PR.
3. **Review against standards and requirements.** Before handing off a PR, review the diff first against the applicable [repository instructions](.github/instructions/), then against the issue or requested acceptance criteria. Fix gaps and scope creep. In the PR's **Testing** section, say how each material criterion was verified, which checks passed, and what was skipped and why.
4. **Verify observable behavior.** Use existing test entry points for API and storage behavior and [Playwright E2E](frontend/test/e2e/) for behavior that requires a browser. When adding a regression test, confirm it fails with the defect present and passes with the fix. For collection isolation changes, check both allowed access and denial across collections. For schema migrations, verify SQLite and PostgreSQL; for API contract or Ent schema changes, run `task generate` instead of editing generated files. Use [`Taskfile.yml`](Taskfile.yml) and CI to find the applicable checks.
5. **Record decisions where the next agent will read them.** Put architectural decisions in `docs/adr/`, domain terminology in `GLOSSARY.md`, coding rules in the applicable repository instructions, and requirement changes in the originating spec or issue. For research or design issues, record the decision before closing the issue and link to its location in the resolution. If nothing in the repo needs to change, say so in the resolution.
6. **Hand off publication to a human.** Prepare the branch, verification results, and PR notes. Push only with explicit user authorization. A human opens the PR under the [contribution policy](CONTRIBUTING.md#ai-assisted-contributions) and merges it after review and passing required checks. For implementation issues, use `Closes #<number>` when the PR fully resolves the issue so it closes on merge.

## Agent skills

### Issue tracker

Issues are tracked in GitHub Issues for `dmitriy-konovalov/thingatlas`. For ticket operations, see `docs/agents/issue-tracker.md`.

### Triage labels

Triage uses the five default label names. For the role mapping, see `docs/agents/triage-labels.md`.

### Domain docs

ThingAtlas uses single-context domain docs. Before domain or architecture work, see `docs/agents/domain.md`.
