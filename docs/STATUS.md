# Status

**Current milestone:** M11, hardening and production release (`docs/milestones/M11-hardening.md`), in five parts: A, backup and restore, B, monitoring and alerts, C, protection against misuse, and D, load tests and changing versions, are done; E, the production setup, is built and waits for the owner: the list “Before the first customer” in `docs/PRODUCTION.md`
**Completed:** M0, technical proof; M1, developer environment (`docs/milestones/M01-developer-environment.md`);
M2, login, tenants and organization (`docs/milestones/M02-login-tenants-organization.md`);
M3, storing files through OpenCloud (`docs/milestones/M03-file-storage.md`);
M4, document registry and file explorer (`docs/milestones/M04-documents.md`);
M5, templates and tags (`docs/milestones/M05-templates-and-tags.md`);
M6, workflows (`docs/milestones/M06-workflows.md`);
M7, search, OCR and processing (`docs/milestones/M07-search.md`);
M8, sharing, external links and comments (`docs/milestones/M08-sharing.md`);
M9, retention, archive and legal hold (`docs/milestones/M09-retention.md`);
M10, administration of the platform (`docs/milestones/M10-platform-administration.md`)
**Last updated:** 2026-12-28

## Done in M1
- Go API skeleton: settings, logs, health, standard errors, clean shutdown.
- Migrations and tenant separation in PostgreSQL (ADR-013).
- Website skeleton that shows the state of the system.
- Development stack with one command: `make dev`, tested by `make smoke`.
- OpenCloud image from the pinned source without web UI and login page.
- CI, all jobs green, with tests, linters and scans for vulnerabilities, secrets and licences.

## Done in M2
- Login through Keycloak, sessions, audit log, tenant from host name (ADR-014).
- `tenantctl` creates, suspends and activates tenants; invitations by email.
- Sign-in page, Content Security Policy, refusal of requests from other websites.
- API for users, departments, groups, roles and permissions (ADR-015).
- Pages for people, departments, groups and roles; `make e2e` tests them in a real browser.

## Done in M3, part A
- Every tenant has its own OpenCloud, bucket and S3 key, also in development.
- `tenantctl connect` prepares an instance and proves with a test file that it works.
- Adapter `internal/opencloud`, with contract tests against the real one: `make contract`.

## Done in M3, part B
- Upload, malware scan, storing with checksum, download and recovery (ADR-017).
- New program `worker` with its own database role; ClamAV in a network of its own.
- Permission `documents.create`. `tenantctl problems` shows what the worker cannot solve.
- `make smoke` stops scanner, OpenCloud, object storage and worker during uploads.

## Done in M3, part C
- Quota and largest file size per tenant, also safe with many uploads at once (ADR-018).
- Daily comparison with OpenCloud, which reads every file again about every 30 days.
- Page "Storage" and a notice on the start page, with the new permission `storage.view`.
- `tenantctl limit` and `tenantctl check`; `list` and `problems` show more.

## Done in M4, part A
- Register of documents with numbers, versions, owner, department and classification (ADR-019).
- Access rules for documents in one place; trash and restore; changes cannot get lost.
- The worker registers the document when the file is stored. Files are loaded as versions of
  documents only.

## Done in M4, part B
- Pages for documents: upload of several files with progress, lists by place, one document with
  preview and versions, changes, handing over, trash and restore.
- Settings for document numbers, codes for departments, newest documents on the start page.
- Safe preview for images, PDF and text; owners can add versions without another permission.

## Done in M4, part C
- Sharing with people, groups and departments: to view or to edit, with an optional last day
  (ADR-020). "Shared with me" and "Shared by me".

## Done in M5, part A
- Templates with fields, checked values and versions that never change; every document keeps
  the version that it was made with (ADR-021). `{template}` in document numbers.
- Tag library with synonyms, restricted tags, tags of departments, merging and suggestions
  (ADR-022). Lists by template and by tag.
- New permissions `templates.manage` and `tags.manage`. API only.

## Done in M5, part B
- Pages for templates (builder with live preview, publishing, old versions) and for tags.
- Fields and tags when uploading, on every document and in lists; filters by template and tag.

## Done in M6, part A
- Archives with a password are refused (ADR-023).
- Workflow engine and API: definitions with versions, approvals, reviews, choices, parallel
  ways, waiting, deputies, escalation, history (ADR-024). The worker does the timers.
- New permission `workflows.manage`.

## Done in M6, part B
- Tasks: own page, also on the start page. They are answered on the page of the document.
- Workflow on the document: start, progress, answers, cancel, earlier ones; a page with the history.
- Page for people with `workflows.manage`: running, needing help, overdue. They can step in.
- Absence with a deputy, for oneself and with `workflows.manage` for others.
- A template can suggest a workflow. It is chosen in advance, not started by itself.

## Done in M6, part C
- Pages to build workflows for people with `workflows.manage`. The plan is drawn as it runs, with
  its ways side by side; a click on a step opens its settings. Unfinished steps are marked.
- Drafts, publishing, switching off and old versions work as for templates and share their code.

## Done in M6, part D
- Messages about tasks, late answers, steps without people and results: page "Messages" with a
  number at the top, and emails that each person can switch off (ADR-025).
- The worker sends emails from an outbox in PostgreSQL. `make smoke` stops the mail server.

## Done in M7, part A
- Search API by words and filters, checked twice: in Solr and in PostgreSQL (ADR-026).
- The worker keeps the index up to date from an outbox, compares it every hour and repairs it;
  `tenantctl reindex`. `make smoke` stops Solr and empties the index.
- The Go tests use a real Solr: `scripts/test-services.sh`.

## Done in M7, part B
- Text from PDF, Office files, emails, text files and pictures, with recognition of scanned pages (ADR-027).
  Apache Tika and Tesseract run in a container that reaches nothing but the worker.
- One text for each version, in PostgreSQL. The search finds the text of the current version only and shows
  the place. The shape of `snippets` in the API changed: each says where it is from.
- Languages of scanned pages on the page "Settings". `tenantctl reread` tries failed files again.
- `make contract` reads real and hostile files; `make smoke` stops the reader.

## Done in M7, part C
- Page "Search" and a search field on every page: words, filters, places where the words were found.
- `POST /api/v1/search/advanced` compares fields of a template: from-to and by value (ADR-028).
- A document says when the search does not know the text of its file, and why. `GET /api/v1/users/{id}`.
- NATS is gone from the stack, the settings and the health checks (ADR-027). A development stack from before keeps an
  unused volume until `make reset`, and an unused line `NATS_TOKEN` in `.env`.

## Done in M8, part A
- Links for people outside, for one document: with a password or a code by email, a last day, a limit of visitors,
  revocation at once and a log of visits (ADR-029). The page for visitors is `/link`.
- New permission `documents.share_outside`, only for administrators by default. Settings for the whole tenant.
- The list "Shared by link". Visitors have their own kind of actor in the audit log.

## Done in M8, part B
- Reading without a download, for shares and for links: pages as pictures with the name of the reader across them (ADR-030).
- The worker draws the pages with PDFium in WebAssembly. `DMS_PAGES_PARALLEL` says how many files at once.
- `can_download` on documents, shares and links in the API. The list of visits shows a code for unknown visitors.

## Done in M8, part C
- Comments on documents, also while a workflow is running: everybody who can see a document reads them, and a share can
  leave out writing (ADR-031). Removed ones leave a trace without the text.
- Messages about comments on the page "Messages" and by email, one until it is read. `PUT /api/v1/notification-settings`
  now needs `email_comments`, and `instance_id` of a message can be null.
- Texts with several lines accept special spaces and invisible joiners, which word processors and several languages use.

## Done in M9, part A
- Retention rules for templates and departments, with the last day on every document and the list "Period over" (ADR-032).
- Archive, by hand or at the end of a workflow. Legal holds with their own page and permission.
- New permissions `retention.manage` and `legal_holds.manage`, only for administrators by default. Pages under "Retention".

## Done in M9, part B
- Destruction with a request, the approval of a second person, seven days to stop it, and a certificate (ADR-033). Emptying
  the trash is the same. Pages under "Retention", new permission `documents.destroy`.
- An account of its own in every OpenCloud destroys the files. **Tenants from before need `tenantctl connect` again**
  (in development `make dev` does it), and the worker needs `DMS_DESTRUCTION_SECRET`.
- `DMS_BACKUP_DAYS` (not set) lets the certificate say when the last backup ends. `tenantctl confirm-destroyed` for operators.
- Messages 30 days before a period ends, and about requests to destroy.
- `409 CHANGED_MEANWHILE` in the API if something disappears while a request is running.

## Done in M9, part C
- The audit log can be searched and exported as a table (ADR-034): page "Audit log", also reached from every document,
  `GET /api/v1/audit-events` and `/export`. New permission `audit.view`, only for administrators by default.
- `internal/audit/actions.go` lists every action. A new one must be added there, in the OpenAPI file and in `apps/web/src/lib/audit.ts`;
  tests fail otherwise.
- Entries about deleted roles, groups, departments and tags now say their names, and those about roles that were taken away say from whom.

## Done in M10, part A
- Administration of the platform for operators (ADR-035): own program `cmd/platform`, own website process (`DMS_SITE=platform`), own login
  with a second factor, own role in the database. `api/openapi/platform.yaml` describes its API.
- Pages: organizations, one organization with limits, suspending and activating with a reason, log.
- `tenantctl operator-add`, `operator-reset`, `operator-remove` and `operators`. Everything `tenantctl` changes is in the log of the platform.
- **Servers from before need the role `dms_platform` before the migration** (`deployments/postgres/init.sh`; in development `make dev` does it),
  and `DMS_PLATFORM_SECRET` for the program and for `tenantctl`.
- The login with Keycloak is shared by both programs: `internal/login`.

## Done in M10, part B
- Operators create and rename organizations on their website; the new program `cmd/provisioner` does it step by step (ADR-036).
  The code is in `internal/provisioning/setup.go`, the orders are in the table `tenant_setups`.
- Page "Health": signs of life of all programs (`internal/platform/heartbeat`) and problems as kinds and numbers. A new kind must
  be added in `provisioning.ProblemKinds`, `platform.yaml` and `apps/web/src/lib/platform.ts`; tests fail otherwise.
- `make storage` starts the file storage of what was ordered in development; `tenantctl waiting` lists it.
- **Servers from before need the new program** with the settings of `tenantctl` and `DMS_OPENCLOUD_URL`.

## Done in M10, part C
- Plans with limits for storage, largest file and people; subscriptions with a last day and a customer number (ADR-037).
  The code is in `internal/tenants/plans.go`; `SetLimits` is the only place that changes limits, always under `tenants.Lock`.
- The provisioner writes the highest values of each day into `tenant_usage_daily`. Pages "Overview", "Plans" and "Usage", and the
  table for invoices, also as `tenantctl usage MONTH`. `tenantctl plans` and `subscribe` are for other systems.
- Inviting or enabling somebody over the limit gives `409 PEOPLE_LIMIT`; managers of people see how many places are taken.
- A new kind of notice must be added in `tenants.NoticeKinds`, `platform.yaml` and `apps/web/src/lib/platform.ts`; tests fail otherwise.
- `PATCH /platform/tenants/{id}` now only changes the name; limits have their own address, `PUT /platform/tenants/{id}/limits`.

## Done in M11, part A
- Backups of everything, encrypted, in another bucket, with a fixed lifetime, and restoring them (ADR-038): `scripts/backup.sh`, program
  `cmd/backup`, package `internal/backup`, image `dms-backup`. How to use it: `docs/BACKUP.md`.
- `make drill` deletes the development stack and restores it; it also runs in CI. What it shares with `make smoke` is in `scripts/stack.py`.
- `tenantctl after-restore` ends sessions, destroys again what was destroyed after the backup, and has files and search checked.
- The pages "Health" and "Overview" say when there is no fresh backup. In development there is none, so they always do.
- **Servers from before need the role `dms_backup` before the migration** (`deployments/postgres/init.sh`; in development `make dev` does it).
- The backup lifetime is 90 days. `scripts/production.sh setup` writes `DMS_BACKUP_DAYS=90`.

## Done in M11, part B
- Emails to operators about everything that is wrong (ADR-039): `internal/alerts`, run by `cmd/platform`. **It needs `DMS_SMTP_…` now**, like the worker.
- Counting in all programs: `internal/platform/measure`. The page "Health" shows requests, errors, warnings and waiting work.
- Numbers in the format of Prometheus with `DMS_METRICS_TOKEN`, port 9090; optional charts: `make monitoring`, `deployments/monitoring`.
- Keycloak counts failed logins (`KC_EVENT_METRICS_…`), and `DMS_KEYCLOAK_METRICS_URL` says where.
- Sending emails is now in `internal/platform/mailer`, for the worker and for alerts.
- What to do about each alert: `docs/MONITORING.md`. `make test-monitoring` tests it on the running stack, also in CI.

## Done between part B and part C: new design of the website
- Asked for by the owner, on the base of ReUI, shadcn/ui and React Bits (ADR-040). No page, address or right has changed.
- Building blocks in `apps/web/src/components/ui`, colours in `src/app/globals.css`; `components/ui.module.css` has only what no library has, such as the plan of a workflow.
- One frame for tenants and operators (`components/frame.tsx`): navigation on the left (`components/navigation.ts`), search, messages, menu with colours and signing out.
- New: contents beside a document, shortcuts on the start page, sign-in page, types of files, dark mode to choose.

## Done in M11, part C, first half
- Limits for requests (ADR-041): `internal/platform/limit`, called by both Guards; `DMS_LIMIT_ADDRESS`, `_PERSON`, `_TENANT`. The website passes on the address of the visitor.
- Seals for the logs (ADR-042): `internal/seals`, run by the provisioner; copies by `scripts/backup.sh note`; `tenantctl log-check` and `log-accept`.
- New program `freshclam` with the network and volume `signatures`; the worker warns about old signatures. `make sbom`.
- **Servers from before need `DMS_AUDIT_SECRET`** for the provisioner and `tenantctl` (in development `make dev` makes it). Every backup has it, so make one after the update.
- `make smoke` changes a log entry and sends too many requests; `make drill` checks the logs after the restore.

## Done in M11, part C, second half
- Encryption and certificates between all programs (ADR-043): `internal/platform/encrypt`, `cmd/certify` (service `certificates`), `cmd/tunnel` (services `...-tls`).
  A program behind a tunnel has no network of its own, and listens on `127.0.0.1`.
- Changing passwords, keys and certificates (ADR-044): `scripts/secrets.sh`, tested by `make rotation`, also in CI. How to do it: `docs/SECURITY.md`.
- Keycloak's administration is at http://localhost:8081 only (ADR-045). Our programs use `DMS_KEYCLOAK_URL`.
- Keys that the DMS shows to Keycloak have names made from the key, no longer `dms-1`.
- Paper for the penetration test: `docs/PENETRATION_TEST.md`.
- **Servers from before**: addresses in the settings need `https`, `rediss` and `sslmode=verify-full`; after the update run `tenantctl sync`, otherwise nobody can sign in,
  and `tenantctl connect` with the `https` address for each organization. In development `make reset` and `make dev` is the simplest way.

## Done in M11, part D
- Load test (ADR-046): `scripts/load.py`, `services/dms/loadtest`, `make load`; results and what a server needs: `docs/LOAD.md`.
- Lists look only where a person can have documents: `Scope.Sources` and `Newest` in `internal/access`. New lists of documents should use them.
- Permissions for several things at once: `access.Scopes`, `access.Departments`, `access.Everything`.
- New settings `DMS_WEB_PROCESSES` (2) and `DMS_POSTGRES_CACHE` (1GB). Migration 27 only adds an index.
- Changing versions and going back (ADR-047): `scripts/upgrade.py`, `scripts/files.sh opencloud`, job `upgrade` in CI; how to do it: `docs/UPDATE.md`.
- **From now on every migration must suit the previous version of the programs too.** When there are releases, their tags (`v…`) are what CI updates from.

## Done in M11, part E
- A real server (ADR-048): `scripts/production.sh`, `deployments/production`, guide in `docs/PRODUCTION.md`. `.env` has the settings, and names the additional Compose file.
- `scripts/production-test.py` (`make production-test`, job `production` in CI) rehearses the guide with an invented domain.
- Versions: `docs/RELEASE.md`, `.github/workflows/release.yml`, `scripts/release.sh`. They are made with a button on GitHub (ADR-050). The first one to publish is 0.11.0, for a test server; the drafts 0.9.0 and 0.10.0 are older and not needed. 1.0.0 comes after the penetration test.
- `scripts/start.sh` is what `make dev` and a real server have in common. `scripts/dev-env.sh` is now `scripts/passwords.sh`.
- The proxy: `deployments/proxy/sites` has what development and production have in common. It sends only one address in `X-Forwarded-For`.
- A warning ten days before the certificate of the website ends: `website_certificate_ending`.
- CI runs only when the owner has agreed, never by itself (ADR-054): `gh workflow run ci.yml -f job=short`, or `all`, which every version needs.
- Tests and `make dev` refuse to run where `.env` has `DMS_DOMAIN`.

## Done after M11: sign-in pages and their emails
- Look and words of our own for the pages and emails of Keycloak (ADR-051): `deployments/keycloak/dms`. `apps/web/src/lib/sign-in-page.test.ts` compares the colours with ours.
- New theme after a picture of the owner, lavender and lime, for the website, the sign-in pages and their emails (ADR-052).
- After a change of `dms.css`, the number in `login/theme.properties` must change too; the same test says it. A Keycloak that runs shows changes after a restart.
- An invitation asks for the name first, then for the password. The link for a new password works for 30 minutes.
- Realms get this with `tenantctl sync`, which `make dev` and every update run.

## Done after M11: messages about shared documents
- Whom a document is shared with, directly, by a group or by a department, gets a message and an email (ADR-053).
  `PUT /api/v1/notification-settings` now needs `email_shares` too.
- Migration 28 has the policy `known_kinds`: the version before does not see the new messages, so going back works. The policy and the setting `dms.knows` can go one version later.

## Done after M11: folders
- Folders of departments and own ones; moving up to 100 documents at once; search in a folder and everything inside it (ADR-055). Package `internal/folders`,
  `internal/documents/moving.go`, migration 29.
- The search writes its index once more after the update (`format` 4). Until then a search in a folder can miss documents.

## Blockers
- For production the owner is needed: domain, server, mail server, place for backups, a watcher outside (`docs/MONITORING.md`), the goals in `docs/BACKUP.md`, the penetration test, a lawyer.

## Documents about the API and the features
- `docs/API.md` and `docs/FEATURES.md`, always kept current: a rule of the owner, in `CLAUDE.md`. The lists of requests are written
  by `make api-docs` from the OpenAPI files. Tests compare them, and the pages and permissions in `docs/FEATURES.md`.

## Next smallest task
With the owner: set up a test server on a real domain with version 0.11.0 (`docs/PRODUCTION.md`). Then what the penetration test finds, and version 1.0.0.

## Environment notes
- `README.md` explains setup and daily work.
- Behind a proxy with its own certificate, image builds need a private override that
  replaces the base images (`additional_contexts`); do not add it to the repository.
- The blueprint document itself is not in this repository.
