# Code review — Spec axis

Scope: `git diff origin/main...HEAD` at commit `61181144`
(`docs/agents/evidence/218/README.md`, +258).

## Review result (original)

### (a) Missing / partial

1. **Review artifacts missing.** Spec: «Проверки и ревью через code-review (два
   субагента: стандарты и соответствие задаче), сохранить результаты обоих
   ревью, исправить замечания и повторно проверить.»
   The report's «Code review» section (lines 253–258) says results are saved in
   `docs/agents/evidence/218/code-review-standards.md` and
   `docs/agents/evidence/218/code-review-spec.md`, but neither file exists in the
   worktree, the branch, or the diff — only `README.md` was committed. The
   required saved results, the list of findings fixed, and the re-check are
   therefore absent from the branch. The report also delegates the «замечания и
   повторная проверка» description to those nonexistent files instead of
   recording it itself.

### (b) Scope creep

None. The single added file is the acceptance report required by #218.

### (c) Evidence looks wrong

2. **False evidence claim for the same missing artifacts.** The committed report
   asserts «сохранены в `…/code-review-standards.md` и
   `…/code-review-spec.md`»; at HEAD those paths do not exist. Either commit both
   review files (with findings/re-check) or remove the claim and record the
   review results in the report.

3. **Checkbox semantics vs. unconfirmed device checks (minor).** Spec: «Если
   часть требует устройства/камеры/AR/человека — … не считать такие пункты
   подтверждёнными.» The report lists physical camera/AR and printing under
   unconfirmed items 1–2, yet marks the scanner/AR criteria `[x]` based on
   Chromium fake-camera and ZXing decode. This is defensible if `[x]` explicitly
   means browser-automated verification only; consider wording the scan/print
   checkboxes or the criterion line to make clear the physical-device clause
   remains unconfirmed.

Everything else in the spec looks accounted for: manifest/counts and UUID/row
comparison, hierarchy/search/downloads/sizes, `legacyLabelOrigins` online/offline
and foreign-origin rejection, new-host labels, duplicate-import rollback with
`attachment_bytes` (SQLite + PostgreSQL), App key owner/participant/read/revoked/
MCP results, >10 MiB web/API ZIP, >10 s upload, core and Caddy `413`, deploy #58
config, anonymization of the real archive, and explicit omissions with reasons.

## Resolution and re-check

1. Added `code-review-standards.md` and `code-review-spec.md` with both saved
   review reports and these resolution notes; updated the `README.md` review
   section to link them and record the summary directly.
2. The README now records that the findings were fixed and how; no dangling
   review paths remain.
3. Clarified in the legacy-label section that all `[x]` scanner/AR checks mean
   browser automation only (Chromium fake-camera/AR decoder); physical device,
   camera and printed-label checks stay explicitly unconfirmed in the gaps list.
4. Re-checked the documentation-only diff: both review files exist, links resolve,
   `git diff --check` is clean, and the archive-data leakage scan is clean. No
   code changed; prior automated test results remain applicable.
