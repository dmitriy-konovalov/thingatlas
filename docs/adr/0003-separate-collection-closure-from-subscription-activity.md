# Separate collection closure from subscription activity

Status: Accepted for the paid pilot

Subscription inactivity can be temporary, so it does not start deletion. The operator starts collection closure explicitly through a restricted, auditable procedure. Closure ends ordinary access and gives the owner 30 calendar days after notification to export the collection. A subscription update cannot cancel closure; the operator can cancel it explicitly before the export window expires and the data is deleted. The pilot does not transfer ownership or subscriptions, so an owner's account is deleted only after their own collections have been closed. Other collections the user belongs to are preserved.

## Rationale and consequences

Separating closure from payment avoids deleting data because of a payment pause and gives the owner a way to leave with their data. An export archive is available for up to seven days, never beyond the export window. When the window ends, or the owner confirms early deletion, access ends immediately and the working data is removed within 24 hours. Cleanup must be safe to retry, and unfinished jobs must not recreate deleted files. Closure, cancellation, and deletion use a protected operator procedure rather than a new admin UI or additional subscription interface operations.

A collection export is for portability, not service recovery. Incident recovery uses coordinated PostgreSQL and file backups taken at least daily and kept on a separate 30-day retention cycle. The pilot targets at most 24 hours of lost changes and restoration within 24 hours. The operator first restores into an isolated environment; before restoring user access, they reconcile subscription activity and revisions, reapply known closures, deletions, and access revocations after the backup point, and verify files and isolation. The information needed for this reconciliation must survive a rollback. Ordinary access stays closed for any collection that cannot be verified.

See [the data lifecycle decision](https://github.com/dmitriy-konovalov/thingatlas/issues/8#issuecomment-7356705396) for the export and recovery acceptance criteria.

## Implementation

The collection row records when the operator confirmed closure, when the owner was notified, the deadline, and any cancellation. The deadline is thirty calendar days after the notification timestamp supplied by the operator because delivery happens outside ThingAtlas. An active closure blocks ordinary use through the same predicate that gates hosted access, so inventory, search, attachments, live events, and invitations observe one rule. Sign-in and other collections are unaffected.

The protected service API records closure with `PUT /api/service/v1/collections/{id}/closure` and cancels it with `DELETE` on the same path. Both operations use the instance service token, carry a positive revision, and write structured operator logs. Revisions order actions: a stale request is ignored, an exact retry is safe, the same revision cannot switch action or notification, and a delayed delivery cannot reopen a cancelled collection. A later revision may close a cancelled collection again, but it cannot reopen a closure whose deadline has passed. A repeated cancellation at the same revision is safe, while cancelling after the deadline is refused because deletion is then the only outcome.

The owner keeps collection management and export paths. Export creation and download are refused at the deadline, including for an already built archive; ordinary seven-day archive retention still applies within the window. Subscription renewals do not change closure state. Deletion after the window belongs to the dependent cleanup task.

A confirmed closure and its cancellation are also written to the independent journal before the working database changes, so a restore from an older copy reapplies them with the original notification and deadline. See [the preparation and lifecycle decision](0011-preparation-and-lifecycle-journal.md). Final deletion and account removal are defined in [the final deletion decision](0012-final-collection-and-account-deletion.md).
