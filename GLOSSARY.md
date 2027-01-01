# ThingAtlas

ThingAtlas helps people keep track of their belongings and share an inventory with others.

## Collections

**Collection**:
A shared inventory of belongings, with its own members and owner.
_Avoid_: Account

**User**:
A person with a ThingAtlas login who can belong to multiple collections.

**Collection membership**:
A user's relationship to one collection. A membership identifies the user as the owner or as a regular member of that collection.

**Membership incarnation**:
One occurrence of a collection membership. Removing a member and inviting them again creates a new incarnation, so a retried removal can never delete the later membership. A write-prepared snapshot carries the current incarnation (`membershipId`), and offline operations from an older incarnation are stopped and not sent automatically; see [ADR 0024](docs/adr/0024-offline-write-queue.md).

**Collection owner**:
The member responsible for a collection who can invite people and revoke their membership.

**Collection isolation**:
The rule that membership and access apply to one collection at a time. Permission in one collection does not give a user access to another collection's data or operations.

**Collection import**:
Bringing records into an existing collection from an exported collection archive or a CSV inventory. A collection archive carries the collection records with their attachments; a CSV inventory carries items, locations and tags. An import can optionally keep the original identifiers of the imported records so previously issued labels and links keep pointing at them. In the Russian interface, use «Импорт коллекции».

**Legacy label address**:
A ThingAtlas or HomeBox site address that was used in labels, QR codes or AR markers before a collection moved to its current site. A collection owner lists such addresses in the collection setting «Прежние адреса этикеток» so opening or scanning an old label resolves the matching record in the current collection. In the Russian interface, use «Прежний адрес этикетки» for the term and «Прежние адреса этикеток» for the collection setting.

In the Russian interface, use «коллекция» for the shared inventory and «доступ
к коллекции» in access notices. Use «место хранения» for a location (for
example, a room, cupboard, or shelf) and «предмет» for an item. A tag is
«метка»; a printed label is «этикетка»; an asset ID is «инвентарный номер».
The product name is «Атлас вещей»; it follows the interface language and stays
outside the synchronized dictionaries.

## Entity history

**Entity history**:
The record of changes to and movements of an entity over time, including its creation. Every entity has history, including storage locations. All collection members can read it, and its events cannot be edited or removed individually. In the Russian interface, use «История сущности».

**History event**:
One recorded change or movement in an entity's history, with its time, author, source and the details of what changed or where the entity moved. In the Russian interface, use «Событие истории».

**Change revision**:
The grouping of history events that belong to the same action. Events created by one action share a revision, so changes made together can be read as one action. In the Russian interface, use «Ревизия изменений».

**Move**:
A change of an entity's actual storage location, its ancestor container path, or its parent container. In the Russian interface, use «Перемещение».

**Implicit move**:
A move of a descendant entity caused by a change to another entity rather than by moving the descendant directly; its actual storage location or container path changes. Moving a storage location or parent, resetting location overrides and changing an entity's type can cause implicit moves. In the Russian interface, use «Неявное перемещение».

**Offline history window**:
The limited part of an entity's history that an offline collection copy keeps, bounded by age and by the number of events per entity and per collection. Changes that have not been confirmed by the server are not shown in it. In the Russian interface, use «Офлайн-окно истории».

**History source**:
The origin of a history event: the web interface (`web`), an API client (`api`), MCP (`mcp`), the application (`app`), a collection import (`import`) or the system itself (`system`). In the Russian interface, use «Источник истории».

**Application (history source)**:
The history source `app` for changes made through the ThingAtlas application, including the PWA and its offline write queue, whether the edit was made online or offline. The retired source `offline` is normalized to `app` when reading old snapshots or importing old collection archives. In the Russian interface, use «Приложение».

## Hosted identity

**Hosted cabinet**:
The user-facing service where hosted users register and manage their subscription.

**Hosted identity**:
The stable identity of a person across the hosted cabinet and ThingAtlas, distinguished by the provider that issued it and the provider's permanent subject identifier. A user's email address can change without changing their identity.

**Local profile**:
ThingAtlas's record of a user on one instance. Its UUID identifies that record, while the hosted identity is shared across services.

**Current subscription**:
The owner's current plan, effective state (`active`, `paused` or `cancelled`) and current paid period end, read from the commercial service for a hosted App key. Its period end is not the commercial rights snapshot expiry.

**Addressed invitation**:
A one-time offer to join a specific collection in a specific role, addressed to a hosted identity or to the current verified email of the recipient.

**Invitation continuation**:
A short-lived, browser-bound opaque handle that carries an addressed invitation through hosted cabinet registration and email verification without exposing the invitation credential.

**Invitation binding**:
The record of a fresh OIDC transaction, started for one addressed invitation, that binds the invitation to one hosted session and its verified email until the recipient accepts.

**Global session revocation**:
The withdrawal of all existing hosted user sessions for one hosted identity, across browsers and devices.

**Hosted session**:
An application session in ThingAtlas bound to one hosted identity and the provider's browser session identifier `sid`. It owns the user token, the attachment token derived from it, and the server-held provider credentials.

**Silent sign-in**:
A hosted core sign-in attempt made without a user click. It asks the provider not to prompt with `prompt=none`, so an active provider browser session can complete the OIDC transaction; if the provider needs interaction, the login screen waits for the user and keeps manual sign-in available.

**Access lease**:
The period during which a hosted session may grant access after an authoritative status check. It never exceeds 300 seconds and is not extended while status cannot be checked.

**Consent lease**:
The period during which one cabinet answer about repeat personal-data consent may stand before the hosted core asks again. It never exceeds 300 seconds, a failed check is never cached, and an explicit grant resumes work within it.

**Hosted account status lease**:
The period during which one positive cabinet answer about a hosted App key owner's admission may be shared between keys of the same hosted identity. It is measured from the start of the check, never exceeds 60 seconds, and is never extended by an error or a late answer.

**App key**:
A hosted SaaS API credential bound to one exact hosted identity and local profile, with an immutable collection permission set (`read` or `write`) and an optional expiration. Its raw secret is shown once and accepted only as an `Authorization: Bearer` header over HTTPS.

**Back-channel logout**:
A signed logout notification from the OpenID Provider, scoped to one `sid` or to a subject. It ends only the matching local sessions and is idempotent by `jti`.

**Hosted MCP**:
The separate hosted MCP Streamable HTTP `2026-07-28` endpoint on a dedicated SaaS domain. It uses the same hosted App key and requires the acting user's fresh, restore-valid enabled personal capability `mcp`; working calls enter existing core REST handlers with `collectionId` mapped to `X-Tenant`. File routes are separate authorized HTTPS routes of that channel.

**MCP channel credential**:
The dedicated service credential the public MCP adapter presents to the core's private internal interface. It identifies the adapter service only; it never replaces the App key, an interactive session, or a billing or lifecycle credential, and it cannot set the MCP channel on a public request.

**MCP collection projection**:
The core-computed view used by the hosted MCP `list_collections` tool. It returns only accessible collections with `collectionId`, name, the access granted to the key and the currently effective access; `write` projects as effective `read` while the restore write gate is closed. No accessible collection returns an empty list; a failed permission check returns an error. The public `GET /api/v1/groups/all` response is unchanged.

**MCP batch entity command**:
One atomic hosted MCP internal command that applies the shared partial-card PATCH rules to one explicit collection selected by `entityIds` or a core search filter: editable scalar, date and price fields, placement/parent/type changes, tag add/remove operations and addressed custom-field set/remove operations. Every constrained field, cycle and hosted quota is validated across the whole selection before commit. It is bound to a `commandId`, the original App key and the exact command content; a replay returns the recorded result without repeating writes, and a preview freezes the exact selected entity set. The public adapter exposes it as `batch_update_entities`; it is not part of the 58-pair REST allowlist.

## Hosted pilot

**Collection subscription**:
In the legacy pilot, a paid arrangement for ordinary use of one hosted collection by its members. Hosted SaaS uses the owner's subscription instead.

**Payer**:
The person responsible for payment for a collection subscription. In the pilot, the payer is the collection owner.

**Subscription activity**:
In the legacy pilot, whether a hosted collection's subscription is active or inactive. Inactivity does not end membership or close the collection.

**Confirmed subscription activity**:
The last subscription activity accepted by ThingAtlas in the legacy pilot. It does not confer rights in hosted SaaS.

**Collection closure**:
A confirmed process that ends ordinary use of a hosted collection, gives its owner an opportunity to export it, and ends in deletion unless cancelled before the export window expires. The collection owner starts it through the standard interface; an operator may also start it for account deletion or recovery. Subscription inactivity alone does not start closure.

**Closure notification**:
The time at which the collection owner is told about a closure. The owner's confirmation in the standard interface is the notification for a self-service closure; an operator records it when delivery happens outside ThingAtlas. The export window starts from this time; a subscription renewal does not move it.

**Closure export window**:
The thirty calendar days after closure notification during which the owner may start and download collection exports. When it ends, both actions stop even for an archive that was already built. The owner may cancel the closure before the window ends and before confirming early deletion.

**Final collection deletion**:
The durably banned end of a closed collection after its export window ends or after the owner explicitly gives up the rest of the window. The owner's early confirmation or the window end schedules finalization, so no operator request is needed. Ordinary access, owner management and ready archives stop immediately. Working rows, attachments, thumbnails, archives and staging files are removed within 24 hours; the ban is durable in the lifecycle journal, while cleanup is safe to retry.

**Account deletion**:
An operator procedure for one hosted identity. It first finishes the identity's own collections, then removes the external identity in the provider, and finally removes the local profile and memberships. It never removes another person's collection, and a request for it never shortens an existing export window.

**Collection export**:
A portable copy of one collection's inventory and attachments. It is distinct from an instance backup, which is used to recover the service and its accounts after a failure.

**Offline collection copy**:
The snapshot metadata, downloaded files and, when write-prepared, the local
command overlay of one chosen collection kept in browser IndexedDB for one
user's use without a network. It has no artificial expiry and is distinct from
a collection snapshot, from the existing collection export, and from an
independent backup kit. A copy that is not write-prepared is read-only. In the
Russian interface, use «офлайн-копия коллекции».

**Write-prepared collection copy**:
An offline collection copy created or refreshed only from a fresh snapshot
carrying write contract v1, a server instance epoch, the current membership
incarnation, a collection state revision and record versions. Only a
write-prepared copy can save offline commands; old read-only snapshots,
migrated copies and incompatible servers remain read-only, which means enabling
offline writing requires preparing a new snapshot. See
[ADR 0024](docs/adr/0024-offline-write-queue.md).

**Collection snapshot**:
The consistent server answer about one explicitly named collection at one
moment, used to create or refresh its offline collection copy. It is a read-only
batch of metadata; files are fetched separately, and no server-side snapshot is
stored. A write-prepared snapshot also carries the write basis, record
versions, templates and maintenance entries. In the Russian interface, use
«снимок коллекции».

**Offline write queue**:
The durable IndexedDB set of offline commands, their dependencies, local
overlay effects, outgoing files and confirmed results for one application
instance, user and collection. It is persisted together with the collection
copy, survives session expiry and temporary refusal, and has no automatic age
expiry. In the Russian interface, use «очередь офлайн-изменений».

**Offline command**:
One persisted domain change with a stable client `commandId`, immutable
content, atomic server preconditions and one server transaction. Its server
effect is applied at most once; repeating the same command returns the recorded
result while its receipt is replayable. In the Russian interface, use «офлайн-команда».

**Record version**:
The opaque server-issued `version` of a record in a write-prepared snapshot or
command result. It changes when covered fields or relations change through any
online or offline channel; clients compare it for equality only and never
derive it from `snapshotVersion` or a device clock. In the Russian interface,
use «версия записи».

**Command receipt**:
The server record of a command's ID, canonical content hash, epoch, membership,
accepted time, replay-window end, post-commit state revision and recorded
result, committed in the same transaction as the business effect. It is
replayed for the safe replay window and then closed as a tombstone that returns
`outcome_unknown` rather than repeating the effect. In the Russian
interface, use «квитанция команды».

**Replay epoch**:
The opaque server generation (`instanceEpoch`) within which command receipts
are safe to replay. A supported hosted restore or operator rotation replaces
it, closing all older command IDs as unknown until the user explicitly reviews
or recreates them; self-host admits commands only while its open marker file
and database epoch match. In the Russian interface, use «эпоха повтора».

**«Требует проверки»**:
The local queue state for an operation whose server outcome cannot be proved
automatically, such as a closed replay window, a closed epoch or a changed
membership incarnation. The operation and its local effect stay on the device
until the user compares the current server state and decides; it is never
resent automatically.

**Independent backup kit**:
A readable CSV, or a ZIP containing that CSV and explicitly selected original attachments, downloaded by an explicit online request from a user with current ordinary access to the collection. It is a point-in-time file outside PWA control after download and is distinct from both the offline collection copy and the existing collection export; the owner's closure export window exception does not apply to it. In the Russian interface, use «независимый резервный комплект» or «резервный комплект».

**Attachment storage ceiling**:
The technical limit on stored attachment bytes for one hosted collection. Reaching it stops new uploads for that collection; it does not affect reads, deletes, exports, or other collections, and it is not a plan or payment quota.

_See also_: [ADR 0005](docs/adr/0005-per-collection-attachment-ceiling.md).

**Membership revocation**:
Removing one membership incarnation from a hosted collection. It is confirmed only after the removal is durably recorded in the revocation journal and applied to the working database.

**Revocation journal**:
The independent PostgreSQL record of hosted membership revocations and one-time invitation use. It survives a restore of the working database, so startup can re-apply removals that the older working copy is missing.

**Lifecycle journal**:
The independent PostgreSQL stream for confirmed collection closure and cancellation, final collection deletion and its early owner confirmation, explicit preparation cancellation, and one-time invitation revocation or replacement. It survives a restore of the working database so the original closure deadline, final ban, freed preparation place and link replacement survive too.

**Writer generation**:
A strictly increasing number that identifies the one application process allowed to write the revocation journal. Claiming a higher generation fences the previous process.

**Consistent backup**:
The coordinated copy of the working PostgreSQL database and private files, identified by the instance and consistent point, with one SHA-256 over the archive. A collection export is not an instance backup.

**Instance restore**:
An operator procedure that starts a working copy from a consistent backup in isolation, keeps the current journals, and verifies access before reopening it.

**Restore point**:
The start time of the latest restore. A commercial snapshot received before it belongs to the restored copy and grants nothing until the commercial service delivers the current terms again.

**Recovery gate**:
The restore phases. Verified collections are readable and their verified files are deliverable before writes open; write access and background tasks wait for the operator's shared accounting and queue reconciliation.

**Corresponding Source offer**:
The free, public link from a hosted deployment to the source of the exact build it is running, including hosted integration code and build and installation material. Its availability does not depend on commercial rights.

**Analytics consent**:
A visitor's voluntary agreement to analytics for the published revision shown on the landing, the cabinet, the Russian help and the hosted core. Every published revision is a new choice: an answer for an older text never applies to a newer one. The choice is made for the browser and does not depend on having an account or on any account consent; declining or not answering never blocks a page. The landing accepts the choice centrally, records it in the billing journal and only then writes the shared cookie. The core verifies the shared choice on the server and keeps no consent journal of its own.

**Visitor analytics choice**:
An explicit grant or decline of the published analytics consent, kept in one shared signed cookie on the deployment's parent domain: `analytics-consent` over HTTP and `__Secure-analytics-consent` over HTTPS, `Path=/`, `HttpOnly`, `SameSite=Lax`, `Secure` on HTTPS, with the configured `Domain` (host-only on localhost). The value is `v1.<base64url(payload)>.<HMAC-SHA256 signature>` with the random browser identifier, the decision and the shown revision. It has server evidence in the billing journal and is never linked to an account that the visitor creates later.

**Analytics connection point**:
The shared Yandex Metrika counter on a non-sensitive page of the landing, the cabinet, the Russian help or the hosted core. It is emitted only for a grant of the exact current published revision on a non-sensitive route when the deployment has configured the shared counter; a decline, no answer, a newer text, an unavailable registry or contract, a failed evidence write or a sensitive route leaves it out while the page stays available. Webvisor, form recording, the `<noscript>` pixel, preload/preconnect and UserID/visitor parameters/ecommerce are not used; SPA route changes send only a normalized path without query, hash or identifiers. On refusal or withdrawal the site removes accessible `_ym_*` cookies on its own and the parent domain plus Metrika storage keys; cookies on Yandex's own domains (`yandexuid` and others) are not accessible to the site and cannot be removed by it.

## SaaS commercial rights

**Hosted SaaS**:
The hosted ThingAtlas offering that uses a shared hosted identity and an owner subscription. It replaces the legacy pilot model of subscriptions for individual collections.

**Customer**:
A registered hosted user for whom the commercial service determines rights, identified by the same stable hosted identity across services.

**Owner subscription**:
The customer's single current subscription for ordinary use of their own hosted collections, subject to available places and shared owner limits. Membership in someone else's collection uses that collection owner's terms.

**Commercial snapshot**:
The full, time-limited statement of one customer's owned-collection terms and personal capabilities on one hosted instance.

**Confirmed commercial snapshot**:
The latest commercial snapshot recorded by ThingAtlas, with the result of applying each scope. A confirmed snapshot may be partial or expired.

**Collection place**:
One unit of an owner's allowance for a prepared or retained collection. Pausing or closing a collection without deleting it does not free the place.

**Collection preparation**:
An operator-reserved collection place for a known hosted identity before its owner signs in or has a local profile. It is unavailable for ordinary use until the owner explicitly confirms the preparation invitation.

**Preparation invitation**:
The one-time link addressed to a prepared hosted identity that confirms a collection preparation. The only way to learn the link is through the operator, and only the matching signed-in identity can accept it.

**Item allowance**:
The owner-wide commercial limit on saved non-location item records across all their collections. Archived records count and locations do not. A reduced limit keeps existing records but blocks creation until usage falls below it.

**Attachment allowance**:
The owner-wide commercial limit on original attachment bytes across all their collections. Each distinct blob counts once per collection; derived previews are excluded and use only the collection's technical ceiling.

**Guest allowance**:
The optional owner-wide commercial limit on distinct people who are concurrently guests in the owner's collections. Each person counts once across all of them; the owner, pending invitations and prepared collections do not count. An absent limit is unlimited, while zero permits no new guest. A reduced limit keeps existing memberships and only blocks a new distinct guest.

**Ordinary access**:
Use of a hosted collection for work such as inventory, search and invitations. It is distinct from the owner's basic export and revocation rights.

**Personal capability**:
A right of the acting user, separate from the terms of a collection they use. It does not grant collection membership or extend a role.

_See also_: [ADR 0007](docs/adr/0007-owner-commercial-snapshots.md).

**Operational log contract**:
The core's runtime-enforced JSON record shape: one object per line with `time`, `level`, `service`, `event` and only allowlisted fields and event names. Business entity IDs and correlation IDs remain visible; raw dependency errors (replaced by `error_type`), free-text messages, secrets, paths and user content are dropped. The same field-shape policy as the shared `@thingatlas/logging` contract used by the SaaS surfaces and the logs gateway.
