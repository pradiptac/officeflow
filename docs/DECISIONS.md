# Architecture decisions

Status values: Proposed (needs owner approval), Accepted, Superseded.
Baseline decisions come from the product blueprint, section 2.

## ADR-001: Pin OpenCloud v9.1.2 — Accepted (owner, 2026-12-25)
**Decision.** Develop against `v9.1.2` unmodified, consumed as a separate clone
or image, not as a submodule or a fork with patches.
**Why.** Newest tag on the current stable branch, with the December 2026
security fixes, and it builds and runs cleanly. `v9.3.0` is a rolling release on
a new storage-engine major version.
**Consequence.** Free fixes for this line stop around April 2027, before the
planned M11 release. By then choose one: buy a subscription, follow the rolling
channel, or maintain a fork. Keep the adapter thin so that any of them works.

## ADR-002: One OpenCloud instance per tenant — Accepted (owner, 2026-12-25)
**Decision.** Give each tenant its own OpenCloud instance behind the shared DMS
control plane. The adapter resolves tenant to instance endpoint, so a shared
instance for small tenants can be added later.
**Why.** A live two-tenant test on a shared instance separated ordinary users
correctly (users, files, spaces, sharing, search). The blueprint also requires
separation of administration, groups, quota and recovery:
- OpenCloud's administrative roles are platform-wide, not per tenant.
- Groups are not available in multi-tenant mode (startup requires the null driver).
- Upstream scopes the feature to small tenants and says storage isolation
  between tenants is not a goal (upstream ADR 0001).
- Upstream's multi-tenancy acceptance suite is two user-search scenarios.
**Cost.** 70 to 250 MiB process memory per lightly used instance (measured in
`poc/tenant-lifecycle`), plus provisioning, upgrades,
monitoring and backup for each one.
**Benefit.** Per-tenant backup, restore, deletion, storage bucket and region.

## ADR-003: External OIDC provider (Keycloak) — Accepted (owner, 2026-12-25)
**Decision.** One external OIDC provider for DMS and OpenCloud. Do not use the
OpenCloud built-in IDP. DMS maps `issuer` + `subject`, never email.
**Why.** MFA, federation with customer directories and tenant claims are needed
in both systems. **Proof.** `poc/identity`, with one Keycloak realm per tenant.
One realm per tenant: ADR-009.

## ADR-004: Users never call OpenCloud directly — Accepted (owner, 2026-12-25)
**Decision.** OpenCloud is on a private network. Browsers talk to the DMS API,
which authorizes each request and calls OpenCloud. Tenant users, including
tenant administrators, get no OpenCloud administrative role.
**Why.** DMS policy (workflow state, classification, legal hold) is unknown to
OpenCloud, so any direct path would bypass it.
**Consequence.** Desktop and mobile sync clients are out of scope for the MVP,
and file bytes pass through the DMS.

## ADR-005: Do not ship the OpenCloud web UI — Accepted (owner, 2026-12-25)
**Decision.** Disable the `web` service in deployments; use the DMS frontend.
**Why.** The UI is AGPL-3.0 and would bypass DMS policy.
**Open.** The assets are embedded in the stock binary. Legal review decides
whether distributed images must be built without them.

## ADR-006: One OpenCloud file per document version — Accepted (owner, 2026-12-25)
**Decision.** Store every DMS document version as its own OpenCloud file and
never overwrite it. PostgreSQL holds the version chain, each version's file ID
and its SHA-256. OpenCloud's own versioning is not used for documents.
**Why.** On the `decomposed` and `decomposeds3` drivers, purging a file from
trash destroys the current content but leaves older versions in storage
(tested, `poc/s3-storage`). A destruction certificate would then be false. Files
with a single version are destroyed completely on all three drivers. It also gives
each version the immutable object reference that the blueprint asks for, and
OpenCloud has no HTTP call to delete one version.
**Consequence.** Office editing must save to a new file through a DMS commit step.
OpenCloud's version list is empty by design.

## ADR-007: Register a version only after reading it back — Accepted (owner, 2026-12-25)
**Decision.** An upload response from OpenCloud means "received", not "stored".
The DMS keeps the upload in a pending state until OpenCloud serves the file and
its SHA-256 matches; only then does it commit the version.
**Why.** With S3 down, OpenCloud answers 201 and shows the file in listings while
its content is unavailable (425). It also serves an object whose bytes were
changed in the bucket without an error if the size is the same.
**Consequence.** The reconciliation job handles stuck uploads: run
`opencloud storage-users uploads sessions --restart`, or upload again. Periodic
checksum verification belongs in the DMS.

## ADR-008: The DMS uses its own service accounts in OpenCloud — Accepted (owner, 2026-12-25)
**Decision.** Users have no OpenCloud account and their tokens are never forwarded.
The DMS authorizes the user, then calls the tenant's OpenCloud instance with a
Keycloak client-credentials token. Each instance has two accounts:
- `dms-service`: ordinary role, editor of the document spaces; all daily file work.
- `dms-provisioner`: Space Admin role; creates spaces and adds the daily account.
The DMS login client gets no OpenCloud audience, and users get no OpenCloud role, so
OpenCloud refuses their tokens (401 and 403, both tested).
**Why.** Both ways work (`poc/identity`). Forwarding would give users OpenCloud
accounts with direct rights on the files, and jobs such as retention have no user
token. With service accounts a user's own token gets 404 on DMS files. A user
disabled in Keycloak keeps a valid access token until it expires (300 s in the
proof), so the DMS must control access itself in either case.
**Consequence.** OpenCloud logs show the service account; the DMS audit log must
record the real user. The daily account can destroy everything in its spaces, so
legal hold and retention are enforced in the DMS and backed by backups, never by
OpenCloud's trash. A leaked service secret exposes one tenant: store it in the
secret manager and rotate it.

## ADR-009: One Keycloak realm per tenant — Accepted (owner, 2026-12-25)
**Decision.** Each tenant has its own realm, and its OpenCloud instance trusts only
that realm and its own audience.
**Why.** Separate signing keys, login policy, MFA and directory federation. A token
from another tenant's realm is refused (tested).
**Consequence.** Realms are created by the provisioning script. The DMS picks the
issuer from the tenant, never from the token. Behaviour with hundreds of realms is
not tested.

## ADR-010: Backup order and what deletion means — Accepted (owner, 2026-12-25)
**Decision.** Back up one tenant in this order: DMS database, OpenCloud config and
metadata, S3 objects. The Keycloak realm export belongs to the same backup set.
Backups are encrypted, have a fixed lifetime, and are never edited. A destruction
certificate states that live data is destroyed and by which date the last backup
containing it expires.
**Why.** Tested in `poc/tenant-lifecycle`. With this order a running tenant can be
backed up without downtime: every file confirmed before the copy was restored with
the same content and file ID. Uploads in flight during the copy can come back listed
but unreadable (2 to 6 per run). The DMS has not registered those (ADR-007), provided
its database was copied first.
**Consequence.** After a restore, reconciliation removes files the DMS does not know,
and repeats destructions that happened after the backup. The backup set holds secrets,
password hashes and signing keys, so it is as sensitive as the live system.
**Open.** Backup lifetime and schedule: a business decision for the owner.

## ADR-011: OpenCloud events are not used in the MVP — Accepted (owner, 2026-12-25)
**Decision.** The DMS does not consume OpenCloud's events. Each OpenCloud instance
keeps its built-in NATS, reachable only inside its own container. The DMS runs a
separate NATS for its own events, fed by the transactional outbox. The DMS learns
that an upload is complete by reading it back (ADR-007) and finds every other
difference with a scheduled reconciliation job.
**Why.** Tested in `poc/events`. Consuming events from outside works, but they are not
reliable enough to depend on: OpenCloud sends them after the change, and a crash at
that moment loses the event for good. Reconciliation is therefore needed anyway, and
the DMS is the only writer (ADR-004, ADR-008), so events would tell it little new.
The built-in NATS has no login, so it must not be opened to a network. A shared NATS
would make one outage stop file access for every tenant.
**Consequence.** Reconciliation compares by file ID and only reports; repairs follow
DMS policy. An error response never counts as "the file is gone". 401 can be
temporary, so the adapter retries it before treating credentials as invalid.
**Later.** If events become useful, `poc/events` shows a working setup: one NATS
account per tenant and a DMS user that can only read.

## ADR-012: Licence policy, Valkey, and an OpenCloud image without the web UI — Accepted (owner, 2026-12-25)
**Decision.**
1. DMS code may use permissive licences freely, and MPL, EPL and LGPL libraries
   unmodified. GPL, AGPL, SSPL and similar are not linked into DMS code. A GPL program
   may run as a separate service. `scripts/licences/check.py` enforces this in CI.
2. Use Valkey (BSD) instead of Redis. It speaks the same protocol.
3. Build our own OpenCloud image from the unmodified pinned source, leaving out the
   web UI files. This settles the open point of ADR-005.
**Why.** Redis 8 offers only RSALv2, SSPLv1 or AGPLv3. The official OpenCloud image
contains the AGPL web UI even when it is switched off; leaving it out removes the
question whether hosting or handing over that image creates obligations. The build
without it passes the storage proof. Inventory: `docs/licences/README.md`.
**Consequence.** We build, scan and patch that image ourselves for each release.
Anyone who receives an image must be offered the source of its GPL system packages.
A lawyer should confirm the policy before the product is handed to customers.

## ADR-013: Tenant separation in PostgreSQL — Accepted (owner, 2026-12-25)
**Decision.** Two database roles. `dms_owner` owns the schema and is used only by
migrations. `dms_app` is used by the DMS, owns nothing and is subject to Row Level
Security. Go code reaches tenant data only through `DB.InTenant`, which sets the tenant
for one transaction. The DMS refuses every connection whose role could bypass this.
Every table in the schema must have a policy; a test fails otherwise.
**Why.** A forgotten filter in one query then returns nothing instead of another
tenant's data. A setting per transaction cannot leak to the next request through the
connection pool; tests cover this, and they fail when the protection is removed.
**Consequence.** Every tenant query runs in a transaction. Platform functions that work
across tenants, such as creating one, need their own narrow way in; designed in M2.
Row Level Security is the second layer. Queries still filter by tenant themselves.

## ADR-014: Login, sessions and tenant administration — Accepted (owner, 2026-12-25)
**Decision.**
- *Tenant.* The host name selects it: `https://acme.dms.example`. It gives no rights.
- *Login.* Code flow with PKCE and nonce, handled by the API. The DMS identifies itself
  to Keycloak with a signed statement instead of a password. One setting, `DMS_SECRET`,
  is the source of that key and of the key that encrypts refresh tokens.
- *Session.* A random token in a cookie (HttpOnly, SameSite=Lax, `__Host-`). PostgreSQL
  holds only its hash. A session ends after 12 hours, or after 2 hours without use.
- *Disabled users.* The DMS status counts at the next request. A change made only in
  Keycloak counts after 5 minutes at most, because sessions are confirmed there that often.
- *Keycloak down.* No new logins; running sessions continue for one hour.
- *Accounts.* Nobody gets one by logging in. An invitation creates the account in
  Keycloak, so its permanent ID is known and the email address is never used for matching.
  Only administrators change email addresses.
- *Tenants.* Operators create, suspend and activate them with `tenantctl`. It has its own
  database role and Keycloak credentials, which the public API does not have.
**Why.** Asking Keycloak regularly replaces the back-channel logout planned earlier: it
needs no extra public endpoint, and no lost message can keep a session alive. Without
stored passwords per tenant there is nothing to rotate for each of them.
**Consequence.** After a change of `DMS_SECRET` everybody logs in again and
`tenantctl sync` must run. The web interface for operators comes in M10.

## ADR-015: Roles and permissions — Accepted (owner, 2026-12-25)
**Decision.** Without a grant the answer is no. A grant gives a role
- to a user or a group,
- for the whole tenant or for one department and everything below it,
- forever or until a time,
- as "allow" or as "deny". A deny overrides every allow.

Tenants define their own roles from a fixed list of permissions in the code. One role is
built in: the administrator has every permission, also future ones. The manager of a
department manages it and the departments below it, without a role.

Three rules protect the system itself:
- Groups that have a role, and users who have one, can be changed only by somebody who may
  also give roles. Otherwise people could give themselves more rights.
- A change is refused if no active user could manage roles afterwards.
- Changes to the organization of one tenant run one after the other.

Everybody in a tenant can see its users, departments and groups, including email
addresses. Roles and grants are visible only to those who manage them.
**Why.** One rule set in one place (`internal/access`) can be tested completely and will
also decide about documents. Department trees are read directly, without a second table
that could disagree with the first.
**Consequence.** To invite people, the DMS has a service account in each tenant's realm
that may manage users there and nothing else. If a tenant has no usable administrator,
an operator repeats `tenantctl create` with the address of the new one.

## ADR-016: File platforms and their credentials — Accepted (owner, 2026-12-25)
**Decision.** Extends ADR-002 and ADR-008.
- *Starting.* The deployment starts the OpenCloud of a tenant, with its own bucket and S3
  key. An operator then runs `tenantctl connect SLUG ADDRESS`. The DMS itself never
  starts servers and knows no S3 key of a tenant.
- *Connecting.* The command creates one space for the documents, gives the daily account
  access, and stores, reads and destroys a test file. Only then is the address saved. It
  can be repeated, for example with a new address. If the tenant already has a space, it
  never creates another one: an instance without the known space is refused.
- *Credentials.* The daily account logs in with a signed statement. Its key comes from a
  second setting, `DMS_FILES_SECRET`, so programs that handle files need not know
  `DMS_SECRET`, which protects sessions. The operator account has a password that Keycloak
  creates; `tenantctl` reads it when needed and nobody stores it.
- *Addressing.* Files are found by their permanent ID, never by path. A name is used only
  once, because OpenCloud overwrites an existing file without a warning.
- *Quota.* The one of OpenCloud (1 GB by default) is switched off. The DMS counts itself.
- *Encryption.* `https` is required unless the DMS itself runs on `http://localhost`.
**Why.** A program that can start servers and create buckets would be the most dangerous
one in the system. A real test file finds wrong settings before a user does.
**Consequence.** Setting up a tenant has three steps: create, start, connect;
`scripts/files.sh` does them in development. `DMS_FILES_SECRET` opens the files of all
tenants, as risk 1 in `docs/SECURITY.md` says, and belongs in a secret manager. Each
tenant has one file platform for now. Several, chosen by department or document type, need
documents and policies first (M4, M5); then every file keeps the place where it was stored.
Only S3 storage is supported. The `posix` driver of OpenCloud is not in our image.

## ADR-017: Uploads and downloads — Accepted (owner, 2026-12-25)
**Decision.** Refines the flow in `docs/ARCHITECTURE.md`.
1. *Start.* The browser asks for an upload with name, size and its own unique key. The DMS
   checks permission and size and reserves the space in the quota. The same key again
   returns the same upload, never a second one.
2. *Transfer.* The file streams through the API into a private staging bucket, while the
   DMS counts the bytes and computes SHA-256. After an interruption it starts again.
3. *Check.* A separate worker scans it for malware (ClamAV) and detects its real type. If
   the scanner is down, files wait. They are never let through unchecked.
4. *Store.* The worker stores it in OpenCloud under a new random name, reads it back and
   compares SHA-256 (ADR-007). Only then is it registered, in one transaction, and
   removed from staging. A failed attempt is repeated with another name and the leftover
   is moved to the trash; one that cannot be removed goes on a list for the operator.
5. *Result.* The person sees "being checked", then "stored" or a clear reason for failure.
- *Infected files* stay locked in staging for 30 days, then they are deleted. Administrators
  are told. They never reach OpenCloud.
- *Unfinished uploads* end after 24 hours and give their space back.
- *Jobs* are rows in PostgreSQL that a worker leases for a limited time. The worker has its
  own database role. Events over NATS start with their first consumer, the search (M7).
- *Downloads* stream through the API, always as an attachment and never as a page of our
  website. Until documents exist (M4), only the person who uploaded a file can load it.
- *Reconciliation* compares the files known to the DMS with OpenCloud every day, and
  re-reads a part of them to compare SHA-256. It reports and never deletes (ADR-011).
**Why.** OpenCloud answers "created" before a file is safely stored, and in one of our tests
a file stayed unfinished for good and could be neither read nor deleted. The own staging area
keeps the only copy until the checksum proves that the file has arrived.
**Consequence.** A file exists twice for some seconds. All bytes pass through the DMS.
ClamAV needs about 1 GB of memory and regular signature updates.

## ADR-018: Storage limits and the daily check — Accepted (owner, 2026-12-25)
**Decision.** Settles the details that ADR-011, 016 and 017 left open.
- *Limits.* Every tenant has a quota and a largest file size, at first 10 GB and 1 GB. Only
  an operator changes them: `tenantctl limit SLUG QUOTA_GB MAX_FILE_MB`. The server setting
  `DMS_MAX_UPLOAD_MB` stays the upper limit for all.
- *What counts.* Stored files, uploads that are not finished, and infected files until they
  are deleted. An upload that does not fit is refused at its start. A lower quota never
  deletes anything; it only stops new uploads.
- *Daily check.* For every tenant the worker compares the lists of files, and then reads the
  files whose last proof is older than 30 days, at most 10 minutes a day. A check that
  cannot be completed is repeated after an hour. `tenantctl check SLUG` starts one at once,
  for example after a restore.
- *Results.* A file is missing, changed or unknown. "Missing" needs a clear "not found" for
  that one file; if the whole space cannot be found, nothing is reported as missing. The
  check never repairs or deletes. A finding closes itself when the difference is gone.
- *Who sees it.* The new permission `storage.view` shows the used space, infected files and
  damaged files of the tenant, with names and uploaders. Administrators have it, and see a
  notice on their start page. Unknown files are only for the operator:
  `tenantctl problems`.
**Why.** Limits cost the operator money, so the tenant cannot raise them alone. Counting the
infected files keeps one person from filling the shared staging area.
**Consequence.** With more data than can be read in 30 days of 10 minutes, the proof of
some files gets older than 30 days; after 45 days `tenantctl problems` says so. Emails about
findings come with the notifications in a later milestone.

## ADR-019: Documents, their numbers and who sees them — Accepted (owner, 2026-12-25)
**Decision.** Extends ADR-006, 015 and 017.
- *Document.* It has a number, title, description, classification, owner, versions and at
  most one department. There are no free folders in M4: people browse by department. Folders
  can be added later without changing documents (ADR-055).
- *Registering.* The browser says what an upload shall become, at any moment after the
  upload has started. The document exists when the file is stored, also if the browser was
  closed meanwhile: then the worker registers it. File, document, number, version and audit
  entry are saved in one transaction. One upload never becomes two documents.
- *Numbers.* For example `ACME/FIN/2026/000125`. The tenant chooses the format from company
  code, department code, year or financial year, and sequence, and its time zone. Numbers
  have no gaps, never change and are never used again. A department without a code uses the
  one above it, otherwise `GEN`. New settings count for new documents only.
- *Who sees a document.* Its owner; the managers of its department and of those above;
  people with a role that allows it there; and the members of its department, unless the
  document is confidential. Members of departments above or below do not see it. Without a
  department only the owner sees it, and people with a role for the whole tenant.
  Administrators therefore see everything, also confidential documents.
- *Who may do more.* `documents.edit`: title, description, new versions. `documents.manage`:
  owner, department, classification and trash. Owners and managers have both. Moving a
  document needs `documents.create` in the new department. A deny overrides all of this,
  also for owners.
- *Unknown means unknown.* A document that somebody may not see is answered like one that
  does not exist.
- *Trash.* Only those who may manage a document see it there and can restore it. It still
  counts for the quota. Nothing is destroyed before retention rules exist (M9).
- *Simultaneous changes.* Whoever saves second is told that the document has changed. Two
  new versions at the same time are both kept.
**Why.** One condition in `internal/access` filters lists and single documents, so they
cannot disagree. A test compares it with a slow reading of the rules above for random
organizations.
**Consequence.** Files are no longer loaded by file ID, only as a version of a document.
Numbers of one series are given one after the other, which costs some milliseconds per
document. ADR-020 adds sharing with single people and groups; templates, tags and more
fields follow in M5.

## ADR-020: Sharing inside the organization — Accepted (owner, 2026-12-25)
**Decision.** Extends ADR-019.
- *With whom.* One document with one person, one group, or the members of one department. A
  department means its own members, not those of the departments below it.
- *What.* "Can view" includes download, because whoever sees a file can also copy it. "Can
  edit" adds title, description and new versions. A share never allows to share further, to
  hand over, to move or to delete.
- *Who shares.* Those who may manage the document: its owner, the managers of its department
  and those above, and people with `documents.manage`.
- *Confidential documents* can be shared too. That is how single people get access to them.
- *Deny wins*, as everywhere: a role that denies documents also blocks a share.
- *Until when.* An optional last day. Stopping and the end of a share count with the next
  request. In the trash shares are asleep; after restoring they count again.
- *Changing hands.* Shares stay when a document moves, becomes confidential or gets a new
  owner. Only a share with the new owner ends, so that it does not come back later.
- *Limit.* 200 shares per document. Every share and its end are in the audit log.
**Why.** Shares are part of the one access condition of ADR-019, so lists, single documents,
downloads and changes cannot disagree about them.
**Consequence.** Whoever manages the members of a group also decides who reaches documents
shared with it. Deleting a group or department ends its shares. Links for people outside the
organization, comments and view without download follow in M8.

## ADR-021: Templates and their fields — Accepted (owner, 2026-12-25)
**Decision.** Extends ADR-019.
- *Template.* It has a name, an optional code for document numbers (`{template}`, without a
  template or code `DOC`), a description, a suggested classification, suggested tags and up to
  100 fields. Whoever has the new permission `templates.manage` makes it without a programmer.
- *Fields.* Text, long text, whole number, decimal, money, date, time, one option, several
  options, yes or no, person, department, group, other document. A field can be required, have
  help, a default and limits, and be shown only with certain values of an earlier field.
- *Draft and version.* Changes are made in a draft that only people with the permission see.
  Publishing makes a version that nobody can change, not even the program: its database role
  has no right to. A published template cannot be deleted, only switched off.
- *Documents keep their version.* A new version changes no existing document. Somebody who
  may edit a document can move it to the current version; then the fields are checked again.
- *Same key, same type.* A field that was published with one type can never get another one.
  Otherwise old and new values could not be compared.
- *Checking.* The server checks every value. Money and decimals are kept exactly, not as
  floating-point numbers. Fields that are not shown are not saved. Defaults count for new
  documents only, so nothing is filled in later without anybody noticing.
- *References.* The person or document in a field must exist and be visible to whoever
  chooses it. Whoever may not see the other document does not learn its title.
- *Who fills in.* Whoever may edit a document: owner, managers, people with `documents.edit`
  or a share to edit. Old and new values are in the audit log, long ones shortened.
**Why.** Versions keep old documents readable and provable when the rules change. Values as
JSON in the row of the document avoid a table per template; the definition is the schema.
**Consequence.** Templates count for the whole tenant; departments have none of their own.
Default workflows joined the definition with M6, retention rules with M9 (ADR-032). Searching
by the values of fields follows in M7.

## ADR-022: Tags — Accepted (owner, 2026-12-25)
**Decision.**
- *One common list.* Only people with the new permission `tags.manage` make tags. Managers of
  a department have it for their department. Everybody can read the list.
- *One word, one tag.* A name or synonym exists once per tenant, no matter how it is written
  in capitals. Whoever types a synonym finds the tag.
- *For departments.* A tag can belong to a department. It can then only be added to documents
  of this department and those below it.
- *Restricted tags* are only added and removed by those who manage them, for example
  "Checked by finance".
- *Changes later.* A tag that no longer fits a document, because the document moved or the tag
  was switched off, stays on it but cannot be added again. A tag in use cannot be deleted. It
  can be merged into another one: its documents get the other tag and its names become
  synonyms. This cannot be undone.
- *Tagging* needs the right to edit the document. Up to 50 tags per document.
- *Suggestions* come from the template and from words in the title. There is no AI in it.
**Why.** Free tags soon give "Invoice", "invoices" and "bill" for the same thing.
**Consequence.** The names of all tags are visible to everybody in the tenant, also those of
other departments. Do not put secrets into them.

## ADR-023: Archives with a password — Accepted (owner, 2026-12-25)
**Decision.** Extends ADR-017.
- An archive with a password, or one that contains such an archive, is refused. The person is
  told why and can upload it again without the password. The refusal is in the audit log.
- PDF and Office files with a password stay allowed.
**Why.** The scanner cannot look into them, so it would call them clean. Protected archives
are a common way to bring malware past a scanner. Protected PDF files are common in normal
business, for example payslips, and refusing them would stop honest work.
**Consequence.** What is inside a protected PDF or Office file is not checked either. The
antivirus program on the computer of whoever opens it is the only protection.

## ADR-024: Workflows — Accepted (owner, 2026-12-25)
**Decision.**
- *What a workflow is.* Steps, one after the other: approval, review, choice (one of several
  ways, by the values of fields, the department or the classification), parallel ways, and
  waiting (some days, or until the date in a field). Ways contain steps of their own. This is
  a tree and not a free drawing, so no workflow can wait for something that never comes.
- *Draft and version*, as with templates (ADR-021). A running workflow keeps the version it
  began with. Whoever has the new permission `workflows.manage` for the whole tenant makes them.
- *Who starts.* Whoever may edit the document. One workflow at a time for each document.
- *Who decides.* Named people, a group, the managers of the document's department or of one
  above it, or the person in a field. Without a manager who can do it, the next department
  above is asked. The person who started the workflow and the owner of the document do not
  approve their own work, unless the step allows it. Neither does somebody who may not see
  the document because of a role that denies it.
- *How several people decide.* The first answer counts, everybody must agree, everybody in a
  fixed order, or a number of them. One person has one voice in a step.
- *Answers.* Approve; send back to the author or to an earlier step; reject, which ends the
  workflow. The last two need a comment. A step says which of them it allows. An answer is
  final.
- *Sent back to the author.* They can change the document and add a version. Then all steps
  begin again, because nobody has seen the changes yet.
- *The document is locked* while others decide: no new version, no changes and no trash. Only
  tags and shares can change.
- *Access.* Whoever has a task may open the document until the workflow ends. "Deny" wins.
- *Absence.* Somebody names a deputy for some days. New tasks go to the deputy, and the
  history shows for whom. A task can also be given to somebody else, by the person who has it
  or with `workflows.manage`. The author cannot choose who approves.
- *Overdue.* A step can have a number of days. After that the people named for this case get
  it, and one of them decides. Without such people it is only marked as overdue.
- *Nobody found.* The step waits and is listed for those with `workflows.manage`. They add a
  person. A step is never skipped.
- *Cancelling* needs a reason. The owner, those who manage the document, and those with
  `workflows.manage` can do it.
- *History.* Every event is added to a list that nobody can change, not even the program: its
  database role has no right to. It is in the audit log too, there without the comments.
- *How it runs.* The whole state is in PostgreSQL and each action is one transaction that
  locks the workflow. So nothing is lost when a program stops, two answers at once are taken
  one after the other, and an answer sent twice counts once. The worker looks for timers that
  have ended every 5 seconds.
**Why.** The rules need no other product. A workflow engine such as Temporal would be one more
service with its own database to run, secure and back up, and it would not know our access
rules. PostgreSQL is authoritative for workflows anyway.
**Consequence.** People with `workflows.manage` see the titles of documents in workflows of
their departments, even confidential ones, but cannot open them. Nobody gets a message about a
task yet; that follows in M6, part D. Signatures, forms inside a step and calls to other
systems are not part of this.

## ADR-025: Messages in the DMS and by email — Accepted (owner, 2026-12-25)
**Decision.**
- *Who gets a message, and when.*
  - Somebody has a task now: to approve, to review, or to correct. This includes tasks that
    another person gave them and tasks that came because others did not answer in time.
  - An answer is late and nobody else is named for this case: those who have not answered,
    and the person who started the workflow.
  - Nobody was found for a step: everybody with `workflows.manage` there.
  - A workflow has ended: the person who started it and the owner of the document.
  - Nobody gets a message about what they have just done themselves.
- *In the DMS.* Every message is on the page "Messages". A number at the top counts those that
  are new and still matter. Opening the document marks its messages as read. A task that
  somebody else has done is not counted any more.
- *By email.* Everything at first. Each person can switch off emails about tasks and emails
  about results. Messages in the DMS cannot be switched off.
- *What an email contains.* What to do, number and title of the document, the step, the day
  when it is due, and a link that needs a login. Never comments or file contents. For
  confidential documents the title is left out, because emails can be read on their way and by
  others.
- *Checked again before sending.* No email if the message was read, the task is done, the person
  was switched off, or they may no longer see the document.
- *Nothing is lost.* The message and its place in the outbox are written in the same transaction
  as the task. The worker sends what is in the outbox. While the mail server is away nothing
  counts as an attempt, and everything leaves when it is back. An email that the server refuses
  is tried again after 1 minute up to 1 hour. After 3 clear refusals, or 30 attempts, it is
  given up. `tenantctl problems` shows emails that wait for more than an hour or were given up.
- *Once.* Several workers never take the same email. Only if the connection breaks or the worker
  dies after the mail server has taken an email, and before the DMS has noted it, does it
  arrive twice. Both copies have the same ID, so many mail programs show only one.
- *Mail server.* The one that also sends invitations. Outside development the DMS refuses a
  connection without encryption.
**Why.** The outbox needs no other product, and PostgreSQL knows anyway whether a task still
exists. NATS would add a second place where a message can get stuck. The worker still cannot
read the list of email addresses: a database function gives it one address, for one email that
is due.
**Consequence.** The worker can now read which documents are shared with whom, to check access
before it sends. It needs `DMS_BASE_URL` and the `DMS_SMTP_` settings. Messages are kept until the
retention rules exist (M9). Texts are in English, like the website. Messages about sharing can
use the same way later. There is no daily summary: every message is an email of its own.

## ADR-026: Search with Solr — Accepted (owner, 2026-12-25)
**Decision.**
- *What is found.* Number, title, description, values of fields, tags with their synonyms, file
  name, and the names of template, department and owner. All words must occur. The beginning
  of a word is enough, accents and capitals do not matter, quotes keep words together, and a
  minus excludes a word. Nothing that people type has another special meaning.
- *Two locks.* The question to Solr contains the tenant and the rules of ADR-019 for this
  person. What Solr proposes is then read from PostgreSQL with the same condition as every list
  of documents. Only what passes both is returned, with its snippets. So an index that is
  behind, damaged or manipulated can hide a document for a while but never show a wrong one.
  Permissions, departments and shares count at once, without touching the index.
- *Nothing is said about the rest.* No total, no counters and no word suggestions: they would
  tell what others have. The position for the next page is encrypted for the same reason, and
  there is a next page only if this person will see something on it.
- *The trash is not searched.* The index forgets the words of a document in the trash.
- *One index for all tenants.* Its entries are found only with the ID of the tenant.
- *Nothing is forgotten.* Triggers in PostgreSQL count each change of a document in the
  transaction of the change, also when a tag, department, template or person gets another name.
  The worker writes what is due, tenants take turns, and it notes which state the index has.
  Solr itself refuses a state that is older than what it has, so several workers cannot
  replace something new with something old.
- *Failures.* Without Solr the search answers 503 and everything else works; the worker
  continues when Solr is back. If Solr refuses one entry, the others go on, and this one is
  tried again after 1 minute up to 1 hour.
- *Repair.* Every hour the worker compares the index of each tenant with the database and writes
  again what is missing, too old, or from a future that a restored backup does not know. What
  belongs to no document is removed. If a new release of the DMS changes the meaning of the
  index, everything is written again by itself, while people go on searching. `tenantctl
  reindex SLUG` does it on request; `tenantctl problems` shows what does not work.
- *Solr itself.* Two accounts: the API can only read, only the worker can write. Nobody can
  change its settings through the network. Neither searches nor contents are in its log, and
  the DMS does not log error texts of Solr, because they can contain both.
**Why.** Solr finds words fast and sorts them by importance, which PostgreSQL does less well for
many long texts; the blueprint asks for it. A permission check in only one of the two places
would be either slow or unsafe.
**NATS is not used.** The table in PostgreSQL is the outbox, and the worker reads it directly, as
with emails (ADR-025). An event over NATS would say nothing that the table does not say, and
could get lost. This changes the plans of ADR-011 and ADR-017. NATS stays in the stack without a
task until the end of M7. If text recognition does not need it either, it should be removed.
**Consequence.** The worker can now read the names of people, tags and templates. The index holds
titles and values of all tenants, so its volume needs the same protection as the database.
Backups of it are not needed. The tests need a real Solr: `scripts/test-services.sh`.

## ADR-027: Text from files with Apache Tika — Accepted (owner, 2026-12-25)
**Decision.**
- *What is read.* PDF, Office files (old and new, also OpenDocument), emails with their
  attachments, plain text, web pages, and pictures. Text in pictures and on scanned pages is
  recognized. Archives, videos, other kinds and files above 200 MB are not read. Of a very
  long text the first million characters are kept.
- *Apache Tika 4.3 with Tesseract 5* does it, in one container called the reader.
- *The reader is locked in.* It gets files from strangers, so it gets nothing else: no network
  except to the worker, no password, no storage, no account, no writable disk except a
  temporary one, and limits for memory, processes and time. Not even the name of a file or a tenant
  is sent to it. Every file is read in a process of its own that Tika can lose without harm to other files.
- *Each version has its own text.* The worker sends a file to the reader after it is registered as
  a version, checks its SHA-256 on the way, and saves the text in the table `file_texts` in
  PostgreSQL. Only the worker can read this table. (Since M7, part C, the API can read the state of a text, for a
  note on the document, but still not the text.)
- *The search shows the current version only.* A new version hides the old text at once: the
  index knows from which version its text is, and the API compares this with PostgreSQL.
- *Languages.* Each tenant chooses one to four of 50 languages for recognition. After a change,
  everything that came from pictures is read again; the old text counts until then.
- *Failures.* If the reader is away or busy, files wait. If a file breaks the reader or takes more
  than 20 minutes, it is tried again after 1 and 10 minutes and then given up. A password or a damaged file
  ends at once. `tenantctl problems` shows what was given up and what waits for more than an hour;
  `tenantctl reread SLUG` tries it again. The document itself always stays usable.
**Why.** Tika reads all these kinds, is free (Apache-2.0) and maintained; since version 4 it runs
every file in its own process. Several smaller tools would mean several sources of security holes. The texts are
in PostgreSQL and not only in Solr, so that the index can be written again within minutes
instead of reading all files again for days.
**NATS should be removed.** ADR-026 left it in the stack until the end of M7, in case text recognition
needs it. It does not: the table is the list of work here too. With this decision NATS leaves the
development stack, the settings and the health checks in part C. If a later milestone needs events for other
systems, it can come back with a purpose.
**Consequence.**
- PostgreSQL and its backups now contain the text of documents. They need the same protection as
  the files. Destroying a document (M9) must also remove its texts.
- The reader needs up to 4 GB of memory, and recognition takes one to two seconds for each page.
- If somebody takes over the reader through a hostile file, they could see or change the text of files that
  are read afterwards, until the container starts again. They reach nothing else, and texts never decide
  who may see a document.
- Recognition makes mistakes, above all with bad scans and with handwriting.
- Tika needs updates whenever holes are found in it; CI scans the image.

## ADR-028: Comparing the values of fields — Accepted (owner, 2026-12-25)
**Decision.**
- *One template at a time.* A search can compare the fields of one template: numbers, amounts, dates and times from-to,
  and choices, yes/no, people, departments, groups and documents by value. Texts are found with words.
  All conditions must be met.
- *One field in the index for all values.* Each value is a text made of template, field and value, for example
  a number with leading zeros. Texts then have the same order as the values, and the index finds everything
  between two of them exactly, also with decimal places.
- *Old versions count.* A document keeps the version of its template. A condition may use a field or an option of
  any published version; the page offers those of the newest one.
- *The search is in the address* of the page, also its words. Going back, reloading, bookmarks and links to colleagues
  work, and everyone sees only their own results. The DMS does not write these addresses to its logs.
- *The reason is shown.* Below each result are the places with the words: description or field, file name, other word for a
  tag, or the text of the file. No place is shown if the word is in the title, number, tag, department, owner or
  template, because these are visible anyway.
**Why.** A field in the index for every field of every template of every tenant would be tens of thousands, and Solr
gets slow with that. Numbers in the usual form of Solr would be rounded, which is wrong for money.
**Consequence.**
- The index is written again once by itself after the update, while people go on searching. Until a document has its turn,
  it is not found by its values.
- If somebody changes the currency of a field in a new version, old and new amounts are compared as if they
  were the same currency.
- Search words are in the history of the browser. A proxy in front of the DMS must not log the query part of addresses.

## ADR-029: Links for people outside the organization — Accepted (owner, 2026-12-25)
**Decision.**
- *One link, one document.* The person who makes it gets an address such as `https://acme.dms.example/link#SECRET` and sends it
  themselves. The secret is random, with more than 256 bits. Only its hash is stored, so the address is shown once.
- *The secret stands after "#".* The blueprint puts it into the path. Browsers never send the part after "#", so it reaches
  no log of a proxy and no other website. The page posts it to the API.
- *Who may do it.* A person who may manage the document and has the new permission `documents.share_outside` for its
  department. By default only administrators have it. Whoever manages a document sees all its links and can revoke them.
- *A link is worth no more than its maker.* It stops when that person is disabled, or could not make it any more. It works again
  if the reason goes away. This is checked at every request, like expiry and revocation, also during a visit.
- *Protection.* None, a password, or up to 20 email addresses that get a code with six digits. Confidential documents
  always need addresses, also if they become confidential later. The answer never says whether an address is on the list.
- *Limits.* 10 wrong passwords in 15 minutes; 5 guesses for a code, which lives for 10 minutes; 5 codes for an address and 100 for
  a link in an hour; 1,000 visits of a link in an hour. Tries are counted before they are checked.
- *What a link gives.* The version that was current when it was made, or on request always the newest. A last day is
  required. Optionally the number of visitors who can load the file; looking at it counts like downloading.
- *A visit* lasts for an hour, with a cookie that counts for this link only. Visitors see title, file, organization, the name of
  the person who made the link and its last day, but no number, no other version and no email address.
- *Log.* Every visit is listed for the people who manage the document: when, how often looked at and downloaded, and the
  confirmed email address. The audit log has the same, and denied attempts at most once a minute for each link.
- *The tenant decides* whether links exist at all (switching them off stops all at once), for how many days (30 by default,
  up to 365), and whether each needs a password or addresses.
**Why.** Sending files by email cannot be undone or seen. A link that stops together with the rights of its maker
cannot be forgotten when somebody leaves. Codes by email need no accounts for strangers in Keycloak.
**Consequence.**
- Whoever has a link without protection can pass it on, like a file. A code shows only that somebody can read that mailbox.
- After ten wrong passwords nobody can open the link for up to 15 minutes. Somebody who has the link could do this on purpose.
- IP addresses of visitors are not stored, to keep personal data small. The log cannot tell two unknown visitors apart.
- A file that was loaded stays with the visitor. View only, with a watermark, comes in part B.
- The DMS does not send the link itself.

## ADR-030: Reading without a download — Accepted (owner, 2026-12-25)
**Decision.**
- *Three levels.* A share inside the organization lets people only read, or also download, or also edit. A link for people
  outside lets them only read, or also download. Everything that existed before keeps its download.
- *The strongest way wins.* Owner, department, roles and running workflows give the download as before. "Only read" counts
  for somebody who reaches the document in no better way. The level counts for all versions.
- *Pages as pictures.* Who may only read gets no file and no preview of it. The server turns each page into a picture of at
  most 2,000 points and sends one at a time.
- *The name of the reader stands across each page*, with the time in UTC: the email address, for a visitor the confirmed
  one, otherwise a code that also stands in the list of visits. The server draws it into the picture, so the browser never has one without it.
- *PDF, PNG, JPEG, GIF and WebP.* A link only for reading is refused for other files. A share only for reading then shows
  the details, and says so.
- *PDFium, the PDF program of Chrome, draws PDF files.* It runs inside the worker as WebAssembly, a closed box without
  files, network or passwords and with at most 512 MB, new for every file and stopped after 30 seconds for a page.
- *Drawn on demand and kept for 7 days* after the last use, in the staging area. If pictures are lost, they are drawn again.
  At most 1,000 pages of a file, and files up to 100 MB.
- *Log.* Reading is in the audit log, once an hour for each person and file. For a link it counts like a download.
**Why.** A picture with a name on it makes people think before they pass it on, and shows where it came from. Tika could draw pages
too, but needs much more memory and separates hostile files less well. Office files would need LibreOffice, which
is a large program of its own; part D decides about it.
**Consequence.**
- Nobody can prevent a photo of the screen. This makes it harder to pass a document on and easier to find out who did; it is no guarantee.
- People who may only read a document still find it in the search, also by words in its text, and see the lines around them.
- Pictures cannot be read by a screen reader. People who need one must get the download.
- PDFium needs regular updates, because holes are found in it often. Our scan for vulnerabilities does not know
  what is inside the WebAssembly file, so somebody must update `go-pdfium` at least once a month.
- A hostile PDF can make the worker use more than 1 GB for a moment. The worker draws one file at a time, unless
  `DMS_PAGES_PARALLEL` says more.
- Whoever destroys a file (M9) must also remove its pictures.

## ADR-031: Comments on documents — Accepted (owner, 2026-12-26)
**Decision.**
- *Everybody who can see a document can read its comments.* There are no private comments. Visitors of external links
  see none, not even that there are some.
- *Writing comes with every way to the document.* Only a share can leave it out: "They can also write comments" is
  a choice for each share, also for one that is only for reading. It is on by default, and on for shares from before.
  Who can edit can always comment. The strongest way wins, as for downloads (ADR-030).
- *A plain list.* A comment is text of up to 4,000 characters without formatting, and belongs to the version that its
  author was looking at. The comments about all versions stand together, the newest first.
- *Comments are not changed, only removed*: by their author, or by whoever manages the document. The text is deleted at
  once and for good. Who wrote it, who removed it and when stays visible.
- *Also while a workflow is running.* Comments are talk; what people answer in a workflow stays separate and cannot be
  removed. In the trash comments can only be read.
- *Messages* go to the owner and to everybody who has written about the document before, if they can still see it. One message
  stands for all comments until it is read, so a lively talk does not fill the list or the mailbox. The email says neither what
  was written nor by whom. Everybody can switch these emails off.
- *Log.* The audit log says who has written or removed a comment, but never the text.
**Why.** People answer each other more freely if they know who reads it, and one rule for reading is easy to
understand. Without changes nobody can put other words under an answer that was already given.
**Consequence.**
- Whoever shares a document also shows the comments that are already there. The page says so where people write.
- A removed text is still in backups until they expire, and is no evidence later. If comments must be kept, that belongs in a workflow.
- There are no answers to a single comment, no marks on a place in the page and no mentions of people.
- The search does not look into comments.
- Whoever destroys a document (M9) must also delete its comments. A legal hold must keep them from being removed.

## ADR-032: Retention rules, archive and legal holds — Accepted (owner, 2026-12-26)
**Decision.**
- *Rules say how long documents are kept*: a time counted from when a document was added or archived, or from a date in
  its template; from that day, or from the end of that calendar or financial year; or forever. The end is calculated when it
  is needed and never stored, so a change of a rule counts at once for all documents that have it. If the date is unknown, there
  is no end and the document is kept.
- *The end of a period destroys nothing.* It only puts the document into the list "Period over".
- *A document gets a rule by itself, once.* When it is added, the rule of its template counts, otherwise the one of
  the nearest department. A document without one looks again when it moves, gets a template or is archived. After that only
  people with `retention.manage` change it, so nobody shortens the time by moving a document. Older documents get
  a rule when somebody gives it to all that have none.
- *Rules are switched off, not deleted.* Documents that have one keep it.
- *Archive.* Whoever manages a document can archive it, and a workflow can do it when it ends well. Then
  title, fields, tags, versions and comments cannot change, no workflow starts, and it cannot go into the trash. Department, owner,
  visibility and sharing can still change. Everybody who could see it still can. Taking it out needs `retention.manage`.
- *A legal hold is a case* with a name, a reason and any number of documents; a document can be in several. While
  one of them lasts, the document cannot go into the trash, its details do not change and no comment is removed. New
  versions and comments can be added, because they take nothing away.
- *Holds have a permission of their own*, `legal_holds.manage`, which counts only for the whole tenant. Whoever sets retention
  periods can thus not end holds. Everybody who sees a document sees that there is a hold; only these people see which one and why.
- *Releasing a hold* needs a reason, counts for all its documents and cannot be undone. A single document can be taken out.
**Why.** The time a document must be kept follows from its kind, not from who moves it. Rules that count at once can be
corrected when a law changes. Two permissions make it harder for one person to make evidence disappear.
**Consequence.**
- A shorter period in a rule can end the time of many documents at once. The audit log keeps the old and the new
  period and how many documents had the rule. Destroying them (part B) will still need two people.
- Administrators have both permissions at first. Tenants that want to separate them make roles for that.
- Documents under a running period can still go into the trash, from where they can be restored. Part B must
  not destroy them there.
- Merging or renaming tags in the library also reaches archived and held documents.
- A department that is moved or gets another rule changes nothing for documents that already have one.
- This is not storage that nobody can change (WORM). The protection is in the DMS, not in the object storage.

## ADR-033: Destroying documents, and reminders — Accepted (owner, 2026-12-26)
**Decision.**
- *Two people.* One asks for destruction and gives a reason, another one approves. Both need the new permission
  `documents.destroy`, which counts only for the whole tenant. Nobody approves their own request, also not administrators.
- *What can be destroyed*: documents whose retention period is over, and documents without a rule that have been in the trash
  for 30 days. Never one with a legal hold, a running workflow or a file that is still being checked. Emptying the trash is
  the same request. A request has up to 200 documents.
- *Who sees what.* People can only ask for documents they can see. Whoever approves must be able to see all of them.
- *Seven days to stop it.* After the approval the documents wait for seven days. The owners get a message, and
  everybody with the permission can stop it. A legal hold stops it too. When the time has come the database checks everything once
  more, under the lock of the document. What does not fit any more is kept, and the request says why.
- *What is destroyed*: the file of every version, its text, pictures, fields, tags, comments, shares, links, messages and history of
  workflows, and the entry in the search. This goes in one step that cannot be undone; the files follow within minutes.
- *What stays*: the certificate with number, title, rule, versions with their SHA-256, who asked, who approved and
  when; and the audit log. The number is never used again.
- *The certificate is honest.* It is complete only when OpenCloud has confirmed for every file that it is gone. If OpenCloud
  does not confirm it, an operator has to look. It also names the day on which the last backup with the document
  ends, from the setting `DMS_BACKUP_DAYS`. Without this setting it says that this is not known.
- *An account of its own.* Only the account `dms-destroyer` in each OpenCloud can destroy files. Its secret,
  `DMS_DESTRUCTION_SECRET`, is known to the worker and to `tenantctl`, not to the API.
- *Reminders.* 30 days before a period ends, the owner and the people with `retention.manage` get one message. If the
  end moves, there is another one. Nothing else happens at the end.
**Why.** One person alone, one mistake or one stolen login must not make documents disappear. OpenCloud can lose track of a
file without removing its content when its storage fails at the wrong moment (`docs/UPSTREAM_OPENCLOUD.md`), so its silence is no proof.
**Consequence.**
- A tenant needs two people with the permission. With only one, nothing can be destroyed.
- The certificate shows the titles of destroyed documents to everybody with the permission.
- The only role in OpenCloud that may destroy single files, "Can manage", may also change who has access to the space. The
  worker has more power there than before; the API does not.
- Backups are not changed. After a restore, later destructions must be repeated (ADR-010), and their certificates are missing
  if they are younger than the backup. The logs of the worker name them. ADR-038 makes this easy.
- PostgreSQL and Solr remove deleted text from their files on disk only when they tidy up. Nothing is overwritten
  on the disks themselves.
- Existing tenants must be connected again once, so that they get the new account.

## ADR-034: Who sees the audit log, and exporting it — Accepted (owner, 2026-12-26)
**Decision.**
- *Permission.* The audit log needs the new permission `audit.view`, which counts only for the whole tenant.
  Administrators have it.
- *Everybody with it sees who did what, when and with which document* — by its number, also if they cannot open the document.
- *Contents follow the same rules as everywhere else.* The title and the details of an entry are shown only to people who
  can open the document. Of a destroyed document they need `documents.destroy`, as for its certificate. Entries about legal holds need
  `legal_holds.manage`, requests to destroy need `documents.destroy`, and findings in the storage need `storage.view`. Otherwise
  the entry says that there is more, but not what.
- *Finding something*: by time, person, kind of action, number of a document (also a destroyed one), and only what was refused.
- *Export* as a table for spreadsheets (CSV), with the same filters and the same rules about contents. It has up to 100,000
  entries; for more, people choose a shorter time. Every export is written into the log before it begins. Looking at
  the log is not.
- *Nothing is ever removed.* The log has no time limit for now. IP addresses are not recorded.
**Why.** Somebody has to be able to check the administrators and everybody else, without this becoming a way to read
confidential titles. Whether IP addresses may be kept, and how long a log about people must or may be kept, depends on the law and
on the customer; this needs the legal review.
**Consequence.**
- The number of a document can show its department and year, so a reader of the log learns that much.
- Who may read the log sees when colleagues work. Some countries ask for an agreement with the staff first.
- An administrator can read all documents of the tenant, except where a role denies it, so for them little is hidden.
- The application cannot change entries, but somebody with full access to the database still can. A chain of checksums or
  copies outside of the database belong to M11.
- The export is a normal file. Whoever has it can change it; it proves nothing by itself.

## ADR-035: The people who run the platform — Accepted (owner, 2026-12-26)
**Decision.**
- *Operators are not users of a tenant.* They have their own login, their own address (`platform.` before the base address),
  their own program and their own website. The programs of the tenants cannot do their work, and theirs not that of tenants.
- *They see organizations from outside*: name, address, state, limits, number and size of files. They cannot see users, documents,
  titles or the audit log of a tenant. This is a limit of their role in the database, not only of the pages.
- *There is no way to look into a tenant for support*, not even with permission. If this is wanted later, it needs a decision of its own:
  limited in time, approved by the tenant, and visible to it.
- *Two factors.* Without an app for codes nobody gets in. A lost password cannot be replaced by email; somebody
  at the server has to start over with `tenantctl operator-reset`. A session ends after 30 minutes without use and always after eight hours.
- *Operators are added, reset and removed only at the command line* of the server, `tenantctl operator-add`, not on the website. All of
  them may do the same things for now.
- *Everything they do is in a log of its own* that the application cannot change or delete. What `tenantctl` does is there too. What
  concerns a tenant is also in its own audit log, but without the name of the operator, the reason and the old limits.
- *Suspending a tenant* needs a reason. It locks everybody out at once and deletes nothing. What it stops and what goes on is in
  `docs/milestones/M10-platform-administration.md`.
- *Strangers do not learn that a tenant is suspended.* The page looks the same as for an address that nobody has.
**Why.** An operator can harm every customer at once, so a stolen password must not be enough, and a mistake in the programs that
everybody can reach must not open this door. Tenants must be able to trust that running the system is not the same as reading it.
**Consequence.**
- In production the address can be closed to the outside, for example open only from the network of the company. Nothing else needs it.
- One more secret, `DMS_PLATFORM_SECRET`, and one more role in PostgreSQL, `dms_platform`. An existing server needs both before the
  migration (`deployments/postgres/init.sh` can be repeated; `make dev` does it).
- Whoever loses the phone needs somebody with access to the server.
- Whoever has the server itself, the database or the keys can still read everything (threat 18 in `docs/SECURITY.md`).
- `tenantctl` does not know who is sitting there. The log says "at the command line", without a name.
- Keycloak pauses an account after many wrong passwords. Limits for somebody who tries many accounts belong to M11.

## ADR-036: Setting up organizations from the website — Accepted (owner, 2026-12-26)
**Decision.**
- *The website only writes down what is wanted.* Its program gets no new power: it holds no key to Keycloak, OpenCloud or the
  tables with people. A program of its own, `provisioner`, does the work. It accepts no requests; it looks into the database.
- *Four steps, each can be repeated*: sign-in page, file storage, first administrator, invitation. A failed step is tried again after
  15 seconds up to 5 minutes, and the operator sees why. After a crash another copy goes on.
- *An organization opens only when it is complete.* Before that nobody can sign in, and the address looks like one that nobody has.
- *The website can put a person only into an organization that has never been open.* The database refuses to turn an open one back
  into a new one. So whoever takes over the website for operators still cannot get into the documents of a customer.
- *The DMS does not start the OpenCloud of a new organization.* This stays the work of the tool that runs the servers, because whoever
  may start containers controls the whole server. The provisioner waits until the storage answers at the address that the
  setting `DMS_OPENCLOUD_URL` gives, such as `https://{tenant}.files.example`.
- *The short name is for ever*, also if setting up is stopped. The name can be changed at any time; people see it when they sign in.
- *Operators see problems as numbers*: which organization, what kind, how many, since when. Names of people and files stay with `tenantctl problems`.
**Why.** Creating a customer needs the most powerful passwords of the system. They must not be in a program that answers requests from
outside. And setting up touches three systems that can fail one by one, so it must be able to go on where it stopped.
**Consequence.**
- One more program with the passwords of `tenantctl`. It must run where nobody from outside reaches it, like the worker.
- An organization is not ready at once. In development somebody runs `make storage`; in production the deployment tool asks
  `tenantctl waiting` which storage is missing.
- Organizations whose storage has another address than the rule says are still connected with `tenantctl connect`.
- The email address of the first administrator stays in the order, so that the invitation can be sent again. Operators can read it.
- An organization cannot be deleted yet. An order with a typing error in the short name can only be stopped.

## ADR-037: Plans, limits for people, and measuring the use — Accepted (owner, 2026-12-26)
**Decision.**
- *A plan is a name with three limits*: storage, largest file, most people. Only what the system really enforces is part of a plan.
- *An organization follows its plan.* A change of the plan counts at once for everybody who follows it; the page says how many that are.
  Limits that were agreed with one organization are its own, and stay.
- *Less than somebody has deletes nothing and locks nobody out.* Only new uploads and invitations stop. Disabled people need no place.
- *Nothing happens by itself when a subscription ends.* The overview reminds 30 days before and afterwards. A person decides about
  suspending, because a forgotten date must not close a company.
- *Plans are not deleted.* One that is not offered any more stays with those who have it. New conditions are best a new plan.
- *Measured is the highest value of each day* (UTC): storage, files, people, and the plan at the last measurement. A day on which
  nothing was measured is missing; it is never guessed.
- *Prices, invoices and payments stay outside.* Another system gets the table of a month and the customer number, and sets the plan
  and its last day with `tenantctl`. A payment provider would be a program of its own that uses the same functions.
**Why.** Selling the system needs limits that count, and numbers that can be checked later. Who pays for what is the work of a system
for invoices, and changes more often than this one.
**Consequence.**
- The operator of the platform must look at the overview. Emails about it come with the alerts in M11.
- The first administrator, and one who is added with `tenantctl create` in an emergency, are never refused for want of a place.
- Usage before this version is unknown. The numbers of a day are never corrected afterwards, and are kept without an end.
- Plans cannot switch functions on or off. If that is wanted, it is an addition to the plan.
- An organization sees the name of its plan and its limits in its own log, but not the customer number or the last day.

## ADR-038: Backups — Accepted (owner, 2026-12-26)
**Decision.**
- *One backup is everything*: both databases, the OpenCloud of every organization, all files, uploads that are not stored yet, and the
  passwords. Only the search index, the cache and pictures of pages are left out, because they can be made again.
- *The order is that of ADR-010*: databases, metadata, files. People can go on working. If a part fails, there is no new backup, and
  nothing old is removed.
- *Unchanged files are stored once.* So several backups a day are cheap. All of the last two days are kept, before that the first of each day.
- *After 90 days nothing is left of a backup.* This is the setting `DMS_BACKUP_DAYS`; without it no backup is made, because it stands on
  certificates of destruction. 90 days are proposed: long enough to notice a slow mistake, short enough for the duty to delete.
- *The server can write backups but not read them.* They are encrypted for a key that is kept outside. A signature shows that a backup was
  made by this platform, and any change to it is noticed.
- *The bucket is at another place, with another account*, and the provider protects it against deletion.
- *What was destroyed does not come back.* A list of destroyed documents is stored every 15 minutes. After a restore they are destroyed
  again without asking anybody, and the certificate is made again.
- *A restore never writes over anything*, and only restores everything together.
- *It is tested by doing it*: `make drill` deletes everything and restores it, on every change in CI.
**Why.** A program of our own, because the usual ones need a full copy of all files on the server first, or a password on the server that
can also read old backups. The encryption is the library `age`, with keys that should also resist quantum computers. The dumps are made by the
tools of PostgreSQL.
**Consequence.**
- Whoever loses the file with the keys loses all backups. It must be kept in two places.
- What happened after the last backup is lost: at most 6 hours, if it is made four times a day.
- Rights that were taken away after the backup are back after a restore, and people must check them (`docs/BACKUP.md`).
- A document that was destroyed after the last list comes back. The logs of the worker name it, if they still exist.
- The names of buckets, the number and sizes of files and the short names of organizations can be seen in the store without the key.
- The program can read everything while it runs: a role that reads all tables, and the S3 keys. It accepts no requests, and it is started only for this.
- The first backup, and `check all`, move all bytes over the network. This is measured with large amounts in part D of M11.
- Starting it regularly is the work of the server (cron); this is part of the production setup, part E of M11.

## ADR-039: Monitoring and alerts — Accepted (owner, 2026-12-26)
**Decision.**
- *The DMS tells operators itself.* The program `platform` looks every 30 seconds for everything that the page “Health” shows, and sends
  emails to all active operators. No other system is needed for that.
- *What is urgent comes at once*, which means when it has been there for two minutes: a program without a sign of life or without one of its
  services, a wave of errors, slow answers, a disk that is 90 % full, a late backup or list of destroyed documents, many failed logins, many
  refused external links, and the problems of organizations that lose work or time: uploads, findings in the storage, stuck workflows,
  waiting emails, a late search. There is a reminder after a day.
- *Everything else comes at most once a day*, such as an organization with little space, and again after a week.
- *At least ten minutes are between two emails.* Every email has the whole picture: what is new, what is still there, what is over.
- *Emails name organizations and numbers*, never people, documents or IP addresses.
- *The public status of the operators' website says whether this works*: `ok` only if somebody looks for problems and the mail server can be reached.
  A service outside must ask for it (`docs/MONITORING.md`), because a server that is down cannot send emails.
- *Failed logins are counted by Keycloak*, for all organizations together. Refused links are counted by the API.
- *Numbers for charts* are offered by the programs `api`, `worker` and `platform` in the format of Prometheus, on a port that is not published, and only
  to those who know a token. They name no organization, person or document. The program `provisioner` still accepts no requests; its numbers go
  through the database.
- *Prometheus and Grafana are optional* and run apart from the DMS (`deployments/monitoring`), unmodified. Prometheus has the licence
  Apache-2.0. **Grafana has the AGPL-3.0**: ADR-012 allows such a program only next to the DMS, not in it. It is not part of what we ship to
  customers, and can be left out or exchanged without any other change.
**Why.** An alert system next to the DMS (Alertmanager) would be one more thing to set up, secure and keep alive, and it would not know
problems and notices. One way for alerts is easier to trust than two.
**Consequence.**
- An email can come twice if the program stops at the moment of sending. It is never lost for that reason.
- If the database or the whole server is down, only the service outside notices it.
- The limits, such as 50 failed logins in five minutes, are fixed and the same for all sizes. They were chosen without real traffic, and must be looked at after the first weeks.
- One dead copy of a program that has others is shown on “Health”, but is not told by email.
- Keycloak's own numbers name the realms, so the short names of organizations. They are only in the internal networks.
- All operators get all emails. A choice for each of them, or a number to call, can follow.

## ADR-040: Design of the website — Accepted (owner, 2026-12-26)
**Decision.** The owner asked for a design based on ReUI, shadcn/ui and React Bits.
- *Tailwind CSS and the colour names of shadcn/ui.* The building blocks are our own files in `apps/web/src/components/ui`, with the styles of
  shadcn/ui and ReUI. Both have the MIT licence; their texts are in `LICENCES.md` there. No page writes its own button, field or list.
- *Dialogs, menus, lists to choose from and folds are those of the browser*, not those of a library. shadcn/ui uses Radix for them. The browser
  does the same today with less code, works with our strict Content Security Policy, and is right for keyboard and screen readers.
- *Nothing is copied from React Bits.* Its licence is MIT with the "Commons Clause", which is not a permissive licence in the sense of ADR-012:
  it forbids selling the components. The papers on the sign-in page and the light on the start page are our own work, only inspired by it.
- *The navigation stands on the left, in groups.* 14 tabs in a row were too many. On a phone a button opens it.
- *Light and dark follow the device*, unless somebody chooses in the menu of their name. The choice is a cookie in this browser, not a setting of the account.
- *Things move only when somebody did something*, with one exception on the sign-in page. Who has switched off motion on the device sees none.
- *Colours have a job, never only a look.* `colours.test.ts` checks that all texts can be read (WCAG 2.2, AA) in light and dark.
**Why.** One set of building blocks keeps 40 pages alike and makes new pages quick. Owning the files means that no update of a design library can break the product.
**Consequence.**
- Improvements of shadcn/ui and ReUI do not come by themselves. Whoever wants one takes it over by hand.
- The font Geist (SIL Open Font License) is served by the website itself, so no page asks Google or anybody else.
- The browsers must know `popover` and `light-dark()`: Chrome and Edge 123, Firefox 125, Safari 17.5, all from spring 2024 or later.
- The sign-in page of Keycloak and the emails do not have the new design yet.

## ADR-041: Limits for requests — Accepted (owner, 2026-12-26)
**Decision.**
- *Who sends too many requests has to wait.* The answer is 429 with the seconds to wait. Three things are counted: a person's session
  (1,200 a minute, 300 at once), all people of an organization together (12,000 a minute, 2,000 at once), and requests without a valid session
  by their address (600 a minute, 200 at once). The settings are `DMS_LIMIT_PERSON`, `DMS_LIMIT_TENANT` and `DMS_LIMIT_ADDRESS`, per minute.
- *Who is signed in does not wait because of strangers* at the same address, such as an office. Only signing in and external links share the count of the address.
- *Requests with an unknown session count in a second bucket* of the same size, so that trying out sessions does not work and is no way around the first.
- *The counts are in Valkey*, so all copies of the API share them. If Valkey is away, each copy counts for itself. Nobody is locked out,
  and nobody gets in without limits.
- *The address is the last one in `X-Forwarded-For`*, which our proxy writes. What a visitor invents there is not used. IPv6 counts by network (/64).
- *Passwords, codes and invitations keep their own, much stricter limits.* This is only about the number of requests.
- *ClamAV gets new signatures* from a program of its own, `freshclam`, every two hours. It is in no network with other programs. The page “Health”
  and the emails warn when the signatures are older than three days (`DMS_SIGNATURES_DAYS`).
- *Every version comes with a list of its parts* (SBOM, format CycloneDX): `make sbom`, kept by CI for 90 days.
**Why.** The limits are far above what a person does with our pages, and low enough that one organization cannot use up everything.
**Consequence.**
- The limits were chosen without real traffic. The chart “Requests over the limit” shows whether they are too low; load tests follow in part D.
- Somebody inside an office can keep others there from signing in for as long as they go on. People who are signed in go on working.
- An attack from many addresses must be stopped in front of the DMS, by the provider or a service for this.
- If there is another proxy in front of Caddy, Caddy must be told to trust it. Otherwise all strangers together count as one (part E).
- `freshclam` needs the internet: `database.clamav.net`. Development works without it, so there is no warning there.

## ADR-042: Seals for the logs — Accepted (owner, 2026-12-26)
**Decision.**
- *All new entries of the logs get a seal every minute*: one signature over the entries of all organizations and of the platform, and over the
  seal before. Whoever changes, removes or adds an old entry breaks the seal, also with full access to the database.
- *The key is made from a secret of its own*, `DMS_AUDIT_SECRET`. Only the provisioner and `tenantctl` have it, and neither accepts requests.
- *Everything is checked once a day*, a few seconds of every minute. A change is told to the operators at once by email and on the page
  “Health”. It stays there until an operator accepts it with a reason, which is logged itself.
- *Copies of the seals go to the place of the backups* every 15 minutes, with the list of destroyed documents. So even somebody who has the
  key cannot make all seals again without being noticed. The copies hold only times, numbers and hashes, and are never removed.
- *After a restore a new chain begins*, because entries from after the backup are missing. The copies of the old chain stay.
**Why.** The database already forbids the programs to change entries (M2). This is for somebody who has more: the owner of the database, a stolen
password, a manipulated backup. One chain is enough for all organizations, and shows also when a whole organization disappears from the logs.
**Consequence.**
- It does not prevent changes, it shows them. What was there before can be found in the backups.
- The last minute has no seal yet, and the last 15 minutes no copy.
- Entries from before this version get their seal at the update. Changes from before cannot be found.
- Somebody who takes over the server completely can write wrong new entries, but not change old ones unnoticed.
- Log entries can never be deleted, also not those of an organization that is gone. If the law or a contract asks for it, this needs a decision and code of its own.
- Changing `DMS_AUDIT_SECRET` breaks all old seals at the moment. A way to change secrets follows in the second half of part C.
- The bucket must not remove what is under `audit/` after some time.

## ADR-043: Encrypted connections between the programs — Accepted (owner, 2026-12-26)
**Decision.**
- *Every connection between two containers is encrypted* (TLS 1.3 between our own programs; exceptions below), and the certificate is checked each time, also in development. The one rule
  in the code: without encryption only to this computer (`localhost`). There is no setting to switch it off for a real address.
- *The platform has an authority of its own.* The program `certificates` runs before all others, makes what is missing, and ends. Only it sees the key
  of the authority. Every program gets one folder with its own certificate, readable for its user only, and with the authorities that it trusts.
- *Programs without encryption of their own get a tunnel*: `web`, `platform-web`, `keycloak`, `solr`, `valkey`, `clamav`, `reader`. It is a small program of ours (`cmd/tunnel`)
  that shares the network address of the program behind it. That program listens to `127.0.0.1` only, so there is no port without encryption in any network.
- *Certificates count for 397 days and are renewed by hand*: `scripts/secrets.sh certificates`. Operators get an email 30 days before the end.
- *Our programs reach Keycloak at an address of their own* (`DMS_KEYCLOAK_URL`). Its name in tokens stays the public one.
**Why.** The networks are already separate, but on several servers, or with a provider for networks, somebody else could read passwords and documents on the way.
A service mesh or HashiCorp Vault would do the same with much more to run. Encryption everywhere, also in development, means that a mistake is noticed on the first day and not in production.
**Consequence.**
- Making new certificates starts everything again, for one to two minutes. Doing it by itself would mean programs that still have the old one and fail without warning.
- Not encrypted: Grafana to Prometheus, in their own network, and in development everything that uses the public addresses. Those are the browser, and OpenCloud, which reads
  the public keys of Keycloak there. Production needs HTTPS at these addresses (part E).
- Whoever has full access to the server can read the keys. Encryption protects the way, not the server.
- A database, S3 service or mail server from a provider needs a certificate from a known authority, or its authority in the folder `trust`.

## ADR-044: Changing passwords and keys — Accepted (owner, 2026-12-26)
**Decision.** `scripts/secrets.sh` changes everything that is in `.env` and `.tenants`, in the right order. If it is interrupted it can go on.
- *`passwords`*: database, Valkey, Solr, S3 with the keys of all organizations, Keycloak, charts. The old ones are worthless at once. People stay signed in.
- *`keys`*: what sessions, codes and settings are encrypted with, how the DMS proves itself to Keycloak and OpenCloud, and the seals of the logs. The old keys still
  count until `finish`, at least a day later, so nobody has to sign in again. After a theft, `finish now` ends them at once.
- *Old seals stay valid.* Only the public part of an old key is kept, with the number of its last seal. The old key cannot make a new one.
- *The log of the platform says what was changed and when*, never a value. `scripts/secrets.sh list` shows the last times.
- *Secrets stay in files on the server*, readable for its administrator only. Whether a secret manager is needed is decided with the production setup (part E).
**Why.** Changing by hand touches ten programs, and one mistake locks everybody out. So nobody does it, also not after a theft. CI changes everything on each change of the code and looks that the old values open nothing.
**Consequence.**
- The programs start again, so the pages are away for one to two minutes.
- Everything new needs a new backup: the last one holds the old passwords. Restoring it brings them back.
- Not changed by it: the keys of the backups (new keys mean a new store, `docs/BACKUP.md`), the access to a real S3 or mail provider, and what each OpenCloud
  uses only inside its own container.
- Recommended: once a year, and at once when somebody with access to the server leaves.

## ADR-045: The administration of Keycloak has an address of its own — Accepted (owner, 2026-12-26)
**Decision.** The public address of Keycloak only knows the pages for signing in. Its administration, its realm `master` and everything else get 404 there. The administration
is at port 8081, which is open only on the server itself. From elsewhere it is reached through SSH.
**Why.** Whoever administers Keycloak can become anybody in any organization. Such a login page does not belong on the internet. Our own programs do not need the public address for it.
**Consequence.**
- The realm `master` has this address too, otherwise its login page would lead to the public one. `tenantctl sync` sets it (`DMS_KEYCLOAK_ADMIN_URL`).
- Operators need access to the server for it. In daily work nobody does: organizations and operators are made with our own pages and `tenantctl`.

## ADR-046: What the DMS must carry — Accepted (owner, 2026-12-26)
**Decision.** One server with 4 cores carries 100 organizations, 1 million documents and 300 people who work at the same time, each with a new page about every 10 seconds.
95 of 100 pages are there within 1 second, 99 within 3 seconds, and nothing fails. `docs/LOAD.md` has the results and says what a larger installation needs.
- *Measured with invented data*, made directly in the database, because a million real uploads would take days. `scripts/load.py` can repeat it at any time.
- *Not in CI*, because its computers are too different. A slow query is found when the numbers are measured again before a release.
**Why.** Without a goal nobody can say whether the DMS is fast enough. This one fits a first year; the owner should change it if other customers are expected.
**What the test has changed.**
- Lists first look for the right documents and only then for everything about them. They look only where a person can have some: own, department, shared, tasks.
  That is a new way to find them, but the same condition decides (`access.Scope`), and `TestAccessAgreesWithTheRules` compares it with the written rules.
- Permissions are read together, not one by one: 2 questions for a page, not 28.
- PostgreSQL no longer compiles queries (`jit`), which took up to 3 seconds, and has 1 GB of cache (`DMS_POSTGRES_CACHE`).
- The website runs in 2 processes (`DMS_WEB_PROCESSES`, `apps/web/start.mjs`).
- The S3 service gets `init`. Its health check left a dead process behind every 5 seconds, until after some days no new one could have started.

## ADR-047: Changing versions and going back — Accepted (owner, 2026-12-26)
**Decision.** Every version of the DMS works with the database of the next one. So going back means starting the previous programs again, and nothing is lost.
- *Changes of the database only add.* What the previous version still uses is removed one version later. If that is impossible, the version says so in
  `docs/STATUS.md`, and going back then needs the backup.
- *The database is never changed back.* The "Down" parts of the migrations are for development only.
- *Each organization can have another version of OpenCloud*: `scripts/files.sh opencloud SLUG VERSION`. So one organization tries it first. Its data is copied before, on the same server.
- *It is rehearsed, not assumed.* `scripts/upgrade.py` starts the old version, uses it, updates, goes back and updates again, and compares every document. CI does it with
  every change: from the newest version with a tag, or until there is one from the last commit of part C, and with OpenCloud 9.1.1 and 9.1.2.
**Why.** An update that cannot be undone is one that nobody dares to make, and then security updates wait. Restoring a backup instead would lose a day of work.
**Consequence.**
- The pages are away for about a minute during an update. Updates without that need two servers, which is not planned.
- Changes that remove something from the database need two versions.
- OpenCloud 9.3.0 (the free "rolling" line) reads our data and passes all checks, and going back to 9.1.2 works. So the date in April 2027, when the production line needs
  a subscription, does not lock us in. The pin stays at 9.1.2 (ADR-001).

## ADR-048: A real server — Accepted (owner, 2026-12-27)
**Decision.** Production is the same stack as in development, on one server with Docker Compose, with `deployments/production/compose.yaml` on top. `scripts/production.sh` does
the work, `docs/PRODUCTION.md` is the guide.
- *HTTPS*: one certificate for the domain and all names below it. It comes from Let's Encrypt over the DNS of the domain (the program lego), or somebody brings it. Caddy could get one for each
  name without DNS, but then the names of all customers are in public lists.
- *Images* are built by GitHub when a version is tagged, only if CI is green, checked again and stored in the registry of GitHub, with lists of all parts in the release. The server gets scripts
  from the tag and images from the registry. Nothing is built on it.
- *Passwords stay in files* that only root can read: `.env`, `.env.dns`, `.tenants`, `.https`. They are in the backup, which is encrypted for a key that is not on the server. A secret manager would need
  a password of its own on the same server, so it protects from little here; with several servers this must be decided again.
- *Documents stay on the disks of the server*, behind the S3 service of the stack. Only the backups go to a provider. With storage at a provider, each organization would need its own bucket and account
  there, which every provider makes in another way, and every page of a document would cross the internet. OpenCloud needs only an address and a key, so it can be done later.
- *Work that is repeated* is started by systemd: backups, certificate, storage for new organizations, the start after a reboot.
- *The administration* can be closed to strangers with `DMS_OPERATOR_NETWORKS`. Keycloak's own administration is only on the server itself.
- *Only the proxy says who a visitor is.* Another proxy in front is only believed if it is named in `DMS_TRUSTED_PROXIES`.
- *Tests refuse to run on a real server*, and deleting everything needs the name of the domain.
**Why.** ADR-046: one server carries the goal, and one person can understand it. The setup that is tested all the time is the one that runs.
**Consequence.**
- If the server is dead, everybody waits for the restore. Two servers at once would need another way for PostgreSQL, storage and OpenCloud.
- Worker, platform and Keycloak can reach the internet, because the mail server is there. Before, only the proxy and freshclam could. The programs that open files of strangers still cannot.
- `scripts/production-test.py` rehearses all of the guide in CI: certificate from a test authority, mail server with a password, timers, update and back, reboot, restore on an empty server.

## ADR-049: When GitHub checks — Accepted (owner, 2026-12-26: “run the GitHub checks less often”)
**Decision.** On a push of code only the short jobs run: `api`, `web`, `repository`, about 7 minutes together. Nothing runs if only documents changed. The long ones (`upgrade`, `production`,
`stack`, about 50 minutes) run once a week, when somebody starts them, and before every version. Earlier decisions that say “on every change” mean this now.
**Consequence.** A mistake that only the running stack shows can be found up to a week later. So whoever changes the stack, scripts or migrations runs `make smoke` and what fits
(`make e2e contract drill upgrade production-test`) on their own computer first. A version cannot be made without the long jobs.

## ADR-050: A button for versions — Accepted (owner, 2026-12-27)
**Decision.** Versions are made with a button on GitHub, not by pushing a tag (changes ADR-048). The button makes a draft; publishing it makes the tag. Green checks of an earlier commit count if
only documents or the workflow of the button have changed since then.
**Why.** The owner needs no commands, and nothing is a version before a person has said so. Checking the same code twice costs an hour of minutes (ADR-049).

## ADR-051: Look and words of the sign-in pages and their emails — Accepted (owner, 2026-12-27)
**Context.** Passwords belong to Keycloak only (ADR-009). So its pages for signing in and its emails are the first that a new person sees, and they looked and spoke like another product.
**Decision.**
- *A theme, not pages of our own.* `deployments/keycloak/dms` has our colours, words and pictures. Of the pages only the one after an invitation is replaced, so corrections of Keycloak reach all others.
  The name of the organization stands at the top of each page and email, and is the name of the sender. There are no logos or colours for single organizations.
- *The invitation asks for the name first*, then for the password. Before, the name was asked at the first login, with error messages before anything was typed.
- *The link for a new password works for 30 minutes*, not 5, because some mail servers let emails wait on purpose. It still works only once.
- The other emails of the DMS stay plain text.
**Consequence.** After an update of Keycloak, `info.ftl` must be compared with Keycloak's own (`docs/UPDATE.md`). If the theme is missing, for example after going back to version 0.9.0, Keycloak
shows its own pages, and everything works. The pages follow the colours of the device, not what somebody chose in the DMS: that is stored under another address.

## ADR-052: Lavender and lime — Accepted (owner, 2026-12-27)
**Decision.** The owner chose a picture as the theme for the whole product. It replaces the blue look of ADR-040; the building blocks and rules of ADR-040 stay.
- *Lavender pages, white cards without lines, navy words, lime for what matters.* Lime marks the open page in the navigation, the main button of a card, new
  messages and how much is used. Colours, corners and shadows stand in one place, `globals.css`.
- *Lime is never a colour of words or lines.* On white nobody could read it. Links, the frame around the field in use and ticked boxes are violet (`--link`),
  which the picture has as its second colour. `colours.test.ts` now also checks badges, tags and the card of a task.
- *Tags have five quiet colours.* The number of a tag decides, so a tag looks the same everywhere. Green, yellow and red stay with states.
- *The start page says as its headline how many tasks wait.* The picture has a slogan there; a fact helps more.
- *Used space is a ring* with the number in it.
- *Dark mode is our own addition:* navy pages with the same lime.
- *The sign-in pages and their emails have the same look* (ADR-051).
**Why.** The picture shows a tool to plan projects. Its look fits here, but not its parts: a board with columns, a calendar and photos of people would be
new functions, not a theme, and are not part of this decision.
**Consequence.** The colours stand three times: for the website, for the pages of Keycloak and for its emails, because mail programs understand no variables.
Tests compare them. The logo and the pile of papers are pictures with colours of their own, which no test compares.
- Keycloak keeps the look of its pages in memory. `scripts/start.sh` restarts it when files of the theme are newer than its last start, so an update shows the new pages.

## ADR-053: Messages about shared documents — Accepted (owner, 2026-12-27)
**Decision.** Extends ADR-025.
- *Who gets one.* The person, the members of the group or the members of the department with whom a document is shared. Not the person who shares it, not the
  owner, nobody to whom a role denies documents, and nobody whom another share reaches already. Changing a share is no news.
- *One message for each document* until it is read. Opening the document reads it. It does not count any more when the sharing has ended or the document is in the trash.
- *By email after five minutes.* Everything that was shared with somebody in between goes into the same email, up to 20 documents by name. Who has
  read the message by then gets no email. Everybody can switch these emails off.
- *What the email says.* Who has shared what: number and title, for confidential documents only the number. It is checked again before sending, as in ADR-025.
- *More than 200 people at once get no emails*, only the messages in the DMS. Otherwise one click could send thousands.
- *People outside get nothing from the DMS.* Whoever makes a link sends it (ADR-029).
**Why.** Until now somebody had to tell a colleague by other means. Sharing ten documents must not mean ten emails.
**Consequence.**
- Who joins a group or department later gets no message about what was shared with it before.
- The email comes a few minutes late. The message in the DMS comes at once.
- The email names the person who has shared, if they have a name in the DMS; the program that sends emails still cannot read addresses.
- Going back to the version before hides these messages until the next update; nothing is lost.

## ADR-054: GitHub checks nothing by itself — Accepted (owner, 2026-12-28: “don't run github action unless I confirm”, “Turn both off”)
**Decision.** Changes ADR-049. No push and no time starts a GitHub Action. Somebody starts it, after the owner has agreed: `short` (`api`, `web`, `repository`), one of the long jobs, or `all`.
A version still needs all of them.
**Why.** The owner wants to decide when minutes are used.
**Consequence.**
- Whoever changes something runs the same checks on their own computer before pushing: `make check` and what fits of `make smoke e2e contract drill upgrade production-test`.
- New vulnerabilities in images and libraries are found only when somebody looks. Do it once a month, with the updates (`docs/RELEASE.md`).

## ADR-055: Folders — Accepted (owner, 2026-12-28)
**Decision.** Extends ADR-019, which had none.
- *Folders only sort.* Who sees a document is still decided by department, classification, roles, shares and tasks, never by a folder.
- *Each folder belongs to a department, or to one person* for own documents without a department. It stays there. Up to 10 are inside each other, and up to 1,000 at one place.
- *A document is in one folder or in none.* Number, versions and history stay when it moves.
- *Who may do what.* `documents.manage` for the department, which managers have, is needed to make, rename, move and delete folders. `documents.edit` is needed to put a document into one.
  The names of folders are visible to everybody who sees all internal documents of the department. Whoever only has a share does not see the folder.
- *Sorting is no change of the document.* It is possible during a workflow, in the archive and under a legal hold, and is in the audit log.
- *A folder of another department moves the document there.* The same rights are needed as for a change of department, and the page says before that other people can see it then.
- *Several at once:* up to 100. Those that cannot be moved are named with the reason, the others are moved.
- *Only an empty folder can be deleted*, also empty of documents that the person cannot see. Documents in the trash do not count; they come back without a folder.
- *Own folders are private.* Administrators do not see their names, and the audit log does not have them.
**Why.** Rights on folders would be a second set of rules beside departments and roles. Then nobody could say any more why somebody sees a document, and moving one would change that by accident.
**Consequence.**
- A folder cannot be shared as a whole. People share documents, or use departments.
- "Not empty" tells a manager that there is something in the folder, although they may not see what.
- When a document gets another department or owner in another way, it leaves its folder.
- The search writes its index again after this update. After going back to the version before, folders are hidden; the next update brings them back, with the documents in them, and writes the index once more.
