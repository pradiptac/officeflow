# Architecture

State: M11, part C. What is built is listed in `docs/STATUS.md`.
Reasons for each choice are in `docs/DECISIONS.md`; threats are in `docs/SECURITY.md`.

## Overview

```mermaid
flowchart TB
  user([Users and administrators]) -->|HTTPS| proxy[Reverse proxy]
  proxy --> web[Next.js frontend]
  proxy --> api[DMS API, Go]
  proxy --> kc[Keycloak<br/>one realm per tenant,<br/>one for operators]
  operator([Operators]) -->|HTTPS, own address| proxy
  proxy --> platform[Administration of the platform<br/>own website and program]

  subgraph dms[DMS, shared by all tenants]
    api --> pg[(PostgreSQL)]
    api --> valkey[(Valkey)]
    api --> solr[(Solr)]
    api --> staging[(Staging bucket)]
    workers[Workers and scheduler] --> pg
    workers --> solr
    workers --> staging
    workers --> clamav[ClamAV]
    workers --> reader[Reader<br/>Tika and Tesseract]
  end

  platform -->|names, state, limits and orders only| pg
  provisioner[Provisioner<br/>sets up organizations] -->|looks for orders| pg
  provisioner --> kc
  provisioner --> adapter
  api --> adapter[OpenCloud adapter]
  workers --> adapter
  adapter -->|service account| oca[OpenCloud, tenant A]
  adapter -->|service account| ocb[OpenCloud, tenant B]
  oca --> s3a[(Bucket A)]
  ocb --> s3b[(Bucket B)]
```

Only the reverse proxy is reachable from outside. OpenCloud, databases and Solr
are on private networks.

All connections between these programs are encrypted, with certificates of an authority of our own (ADR-043). Programs that cannot do it
themselves have a tunnel in front of them (`cmd/tunnel`, services `...-tls`), and listen on `127.0.0.1` only.

## Who owns which data

| System | Owns | If it is lost |
|---|---|---|
| PostgreSQL | documents, versions, checksums, text of files, permissions, workflow, retention, audit | restore from backup; nothing else can rebuild it |
| OpenCloud and its bucket | file content and file metadata, one instance per tenant | restore both together, then reconcile |
| Keycloak | logins, MFA, directory connections, one realm per tenant | restore from backup |
| Solr | search index | rebuild from PostgreSQL |
| Reader | nothing | not needed |
| Valkey | cache, rate limits, short locks | starts empty |
| Staging bucket | uploads not yet accepted, pictures of pages | user uploads again; pictures are drawn again |

## Processes

| Process | Task |
|---|---|
| `api` | login, sessions, authorization, all business rules, file streaming |
| `platform` | the same for operators: organizations, plans, limits, use, suspension, health, log. Looks for problems and sends emails to operators (ADR-039). Reaches PostgreSQL, Keycloak and the mail server only |
| `provisioner` | sets up organizations that operators have ordered. Puts seals on the logs and checks them (ADR-042). Accepts no requests |
| `backup` | makes a backup, or restores one, and ends. Started by the server, accepts no requests (ADR-038) |
| `web` | the website; runs a second time as `platform-web`, with the pages for operators only |
| `worker` | malware scan, storing files, removing leftovers, daily comparison with OpenCloud, timers of workflows, emails, text of files, pictures of pages, search index |
| `freshclam` | gets new signatures for ClamAV; the only one here that needs the internet |
| `reader` | Apache Tika with Tesseract: gets one file from the worker and answers with its text |
| `dms-worker-integrations` | planned: connections to other systems |
| `dms-scheduler` | planned: starts due jobs: retention, timers |

One Go module with one package per domain. Packages use each other through services,
not through each other's tables. The frontend holds no secrets and makes no security
decisions.

## A request

1. The host name selects the tenant, and the tenant selects the Keycloak realm. The
   issuer is never taken from a token.
2. The API does the OIDC login (code flow with PKCE) and keeps the tokens. The browser
   gets only a session cookie (Secure, HttpOnly, SameSite).
3. Each request checks session, user status and tenant in PostgreSQL. Every 5 minutes
   the API also asks Keycloak whether the login is still valid.
4. Each database transaction sets the tenant. Queries filter by tenant, and Row Level
   Security refuses rows of other tenants if a query forgets to. The application's
   database role cannot bypass it.
5. The policy check runs in the backend, in one package (ADR-015). Without a permission
   the answer is no, and an explicit deny wins over any allow.

## Storing a document version

```mermaid
sequenceDiagram
  participant U as Browser
  participant A as DMS API
  participant S as Staging bucket
  participant W as Worker
  participant O as OpenCloud
  participant P as PostgreSQL
  U->>A: announce upload with idempotency key
  U->>A: ask for a document or a new version of it
  U->>A: send the content
  A->>P: check permission and quota, create upload session
  A->>S: stream file, compute SHA-256
  W->>S: malware scan and type check
  W->>O: store as a new file
  loop until readable or timed out
    W->>O: read back
  end
  W->>W: compare SHA-256
  W->>P: version, number, audit entry and entry for the search index in one transaction
  U->>A: ask for upload status
  A->>P: read upload session
  A-->>U: document is registered
```

- The table `uploads` holds the state. A worker claims an upload for one minute at a time;
  if it dies, another one starts again from the copy in staging. One tenant gets at most
  half of the places in a worker.
- Every try gets a new file name, noted before the file is sent. So nothing is left behind
  unnoticed, and a file is either registered or removed, never both.
- The browser may be closed after sending: the worker registers the document (ADR-019). If the
  file is stored before somebody asks for a document, the API registers it.
- The quota counts stored files, unfinished uploads and locked infected files (ADR-018).
- "Stored" from OpenCloud is not trusted; only the matching checksum is (ADR-007).
- Each version is its own file and is never overwritten (ADR-006).
- An infected file stays in staging, blocked, and never reaches OpenCloud or search.

## Folders

- A folder belongs to a department, or to one person for own documents without a department (ADR-055). `documents.folder_id` says where a document is.
- `internal/access` decides who may know the names of folders; nothing there asks for the folder of a document. A trigger takes a document out of its
  folder when its department or owner changes, so the two always fit, also after changes by a version that knows no folders.
- Changes in the tree of one place wait for each other with a lock in PostgreSQL. Otherwise two could put folders inside each other.
- The index of the search knows only the folder a document is in. The API looks up which folders are inside the wanted one, so moving a folder counts at once.

## Workflows

- A workflow is a tree of steps in a version that never changes (ADR-024). `internal/workflows`
  walks through it: every action locks the row of the workflow, stores the answer, and begins
  all steps that can begin now, in one transaction. No state exists anywhere else.
- Timers are rows. The worker asks for those that have ended, locks the workflow and does the
  rest with the same code as the API. After a pause it catches up. What fails is tried again
  after 1 minute up to 1 hour and shown by `tenantctl problems` after three attempts.
- The document knows only whether a workflow runs. It locks its own row before it changes, so
  a change and the start of a workflow cannot overtake each other.

## Messages

- `internal/notifications` writes a message and its row in the outbox `notification_emails` in the
  transaction of the event (ADR-025).
- The worker connects to the mail server only if something is due, takes one email at a time for
  two minutes, and the tenants take turns. Before it sends, it checks again whether the message
  still matters and whether the person may see the document.
- A message about comments stands for all that come until it is read (ADR-031). It keeps only the first comment; how many
  there are is counted when somebody looks. Writing a comment locks the document, so that nobody gets two messages or none.
- An email about a shared document leaves after five minutes and takes along all others of the same person that wait (ADR-053). Those get the state
  `dropped` and point to it with `sent_with`, so a second try names the same documents. A share with more than 200 people writes messages but no emails.

## Retention, archive and legal holds

- `internal/retention` owns rules and holds (ADR-032). The first day and the end of a period are functions in PostgreSQL,
  `retention_start` and `retention_end`, because lists filter by them. Neither is stored.
- `retention.Give` gives a document its rule in the transaction that adds, moves or archives it. API and worker use it.
- `internal/documents/keeping.go` checks archive and holds after it has locked the document. Whatever takes
  something away from a document must call `unprotected` there.

## Destruction

```mermaid
sequenceDiagram
  participant A as First person
  participant B as Second person
  participant P as PostgreSQL
  participant W as Worker
  participant O as OpenCloud
  A->>P: request with documents and reason
  B->>P: approval, starts seven days
  W->>P: destroy_document: last check, removes everything, writes the certificate
  W->>O: remove the files
  O-->>W: confirmed
  W->>P: certificate is complete
```

- `internal/destruction` owns requests and certificates (ADR-033); `internal/files/destroy.go` destroys the content.
- `destroy_document` in PostgreSQL is the only way to remove a document. It locks the document, checks approval, hold, rule,
  trash and workflow, and removes all rows in one transaction. The worker can call it but cannot read the holds.
- What another program still does with the document fails or finds nothing. In the API this is `409 CHANGED_MEANWHILE`.
- The certificate waits at least three minutes, so that no other worker can write the document to the search again.
- A file for which OpenCloud neither confirms the removal nor still lists it in its trash waits for an operator.

## Search

- Triggers count every change of a document in `search_entries`, in the transaction of the change
  (ADR-026). The worker reads the documents that are due, up to 200 of one tenant at a time, writes
  them to Solr, and notes the count it has written. The count is also the version in Solr, which
  ignores an older one.
- `internal/access` gives the rules for one person twice: as a condition for PostgreSQL and as a
  list for the filter in Solr. `TestAccessAgreesWithTheRules` compares both.
- The API asks Solr for a page and reads these documents from PostgreSQL. While the index is
  behind, some fall out; then it asks for more until the page is full.
- `POST /api/v1/search/advanced` also compares fields of one template. The index has their values as texts in one
  field, `template.key.value`, written so that their order as texts is that of the values (ADR-028,
  `internal/search/values.go`). A condition is checked against all published versions of the template.
- The page `/search` keeps the whole search in its address, so "back", reloading and links work. The website sends it
  to the API as a body.
- `deployments/solr` holds the fields and settings. A change of their meaning needs a new
  `format` in `internal/search/entry.go`; then the worker writes all entries again, also after going back to an older version and forward again.

## Links for people outside

- `internal/links` makes links and answers visitors, who have no session (ADR-029). The page `/link` reads the secret
  after "#" and posts it. The answer is what is missing (password or code) or a visit with a cookie for one hour.
- The cookie counts for one path, `/api/v1/external-links/visits/ID`, so several links can be open at the same time.
- Every request asks again whether the link works: revoked, expired, switched off, document in the trash or confidential, and
  whether its maker could make it now. The last uses the same rules as every other access, `documents.Visible` and
  `access.Can`.
- Codes are rows in `external_link_codes`, encrypted with a key that API and worker share. The worker sends them
  before all other emails.

## Text in files

- A trigger adds a row to `file_texts` for each new version (ADR-027). The worker takes the newest file, tenants
  take turns, and it holds the row for two minutes at a time while it works.
- `internal/texts` streams the file from OpenCloud to the reader without storing it, checks the SHA-256, and saves
  the text. If the text of a current version changed, a trigger marks the document for the index.
- The index entry says from which version its text is. The API shows places in the text only if this is still the current
  version in PostgreSQL.
- The API can read the state of a text (waiting, read, nothing, failed), so that people see it on the document, but not the text.
- `deployments/reader/config.json` holds the limits. The languages are listed twice, in `internal/texts/languages.go` and
  in the image; `TestRealReader` compares them.

## Pages as pictures

- `internal/pages` answers for documents and links; `internal/pages/render` draws in the worker (ADR-030). The caller
  decides whether somebody may look, `pages.Look` whether the page is there, and `pages.Send` draws the name across it.
- The first question for the pages of a file adds a row to `file_pages`: the job, and later the state of the pictures.
  Pages appear one after the other, so people can start to read. The website asks again until the state is not `waiting`.
- The pictures are in the staging bucket under `pages/TENANT/FILE/`. They are a cache: if one is missing, the
  whole file is drawn again.
- Whether a person has the download is one condition in SQL, `access.Scope.WhereDownload`, next to the one for seeing.

## Administration of the platform

- `cmd/platform` answers only under the host name `platform.BASE` (ADR-035). `internal/operators` has the login and the log,
  `internal/tenants` what can be done with a tenant. `tenantctl` uses the same functions, so both follow the same rules.
- `internal/login` is the login with Keycloak for tenants and operators. Each program has its own key and its own cookies.
- The role `dms_platform` sees the rows of all tenants in few tables and columns. It can change a tenant only after the
  transaction has named it (`postgres.InPlatform`, `InTenant`), so that a forgotten condition cannot reach all of them.
- `platformlog.Write` writes into the log of the platform and, if a tenant is concerned, into its audit log too, in one transaction.
- Orders for the provisioner are rows in `tenant_setups` (ADR-036). It takes the next step under a lease and ends it in the same
  transaction as its effect in PostgreSQL. What it does in Keycloak and OpenCloud can be repeated. The counter `changes`
  tells it that an operator has changed the order meanwhile; then it does the step again.
- Every program writes a sign of life into `platform_programs` every 15 seconds, and deletes it when it stops as it should. The
  provisioner counts problems about once a minute into `platform_problems`, and keeps the highest storage, files and people of
  each day in `tenant_usage_daily` (ADR-037).
- `internal/platform/measure` counts what a program does. The last five minutes go into the signs of life, everything else to `/metrics`
  on a port of its own. New work of the worker must call `measure.Job`, and a new HTTP client gets `measure.Transport`.
- `internal/alerts` compares every 30 seconds what is wrong with the table `platform_alerts` and sends the emails (ADR-039). A new kind must
  have words there, in `platform.yaml` and in `lib/platform.ts`; tests compare them.
- `internal/platform/limit` counts requests before anything else happens (ADR-041). `identity.Guard` and `operators.Guard` call it, so every
  route has it. `internal/seals` makes and checks the seals of the logs (ADR-042); `internal/backup/seals.go` copies them. New columns
  of the logs are not under the seal by themselves: they need a second version of its text.
- Limits are enforced where they always were: storage and file size from `file_platforms`, people from `tenants.most_people`. A plan
  is copied to there when it or its use by a tenant changes, so an upload never has to ask for plans. Whoever changes limits locks
  the plan first, then the row of the tenant (`tenants.Lock`). Changes of the people of one tenant run one after the other, so two of them cannot take the last place.

## Failure behaviour

| Failure | Behaviour | Basis |
|---|---|---|
| S3 down | downloads and new uploads get a clear error; accepted uploads are finished later | tested, `make smoke` |
| OpenCloud crashes | that tenant cannot load files; uploads are accepted and stored later | tested, `make smoke` |
| ClamAV down | uploads are accepted and wait; nothing passes unchecked | tested, `make smoke` |
| Worker crashes | another one continues after at most one minute | tested, `make smoke` |
| API or worker stops during a workflow | the transaction is undone or complete; timers that ended meanwhile are done at the next start | tested, `make smoke` |
| Mail server down | messages are in the DMS at once; emails leave when it is back | tested, `make smoke` |
| OpenCloud answers with an error | retry, including 401; never treated as "file is gone" | proven, `poc/events` |
| File missing, unknown or changed | the daily check reports it by file ID and changes nothing | tested, `make smoke` |
| Keycloak down | no new logins; running sessions continue for one hour (ADR-014) | tested |
| Solr down | search is unavailable; documents still work; changes are indexed later | tested, `make smoke` |
| Reader down | documents work; new texts are found later | tested, `make smoke` |
| A file breaks the reader | only its own process ends; three attempts, then it is listed for operators | tested, `TestReadingDuringFailures` |
| A file breaks the drawing of pages | only its closed box ends; three attempts, then it is listed for operators | tested, `TestDrawingPages`, `TestPDFThatNeverEnds` |
| Index lost or wrong | it never shows more than PostgreSQL allows; the hourly comparison or `tenantctl reindex` repairs it | tested, `make smoke` |
| Valkey down | everything works; each copy of the API counts requests for itself (ADR-041) | tested, `TestWithoutValkeyEachCopyCountsAlone`, `make smoke` |
| No new signatures for ClamAV | scanning goes on with the old ones; operators are told after three days | tested, `TestFreshSignatures` |
| Somebody changes a log in the database | operators are told; nothing stops (ADR-042) | tested, `TestLogs`, `make smoke` |
| OpenCloud or its storage down during destruction | the document is gone from the DMS, the certificate waits and the file is tried again, or an operator is asked | tested, `TestDestructionDuringFailures` |
| Keycloak, OpenCloud or the mail server down while an organization is set up | it stays closed, the operator sees why, and the step is tried again | tested, `TestSetupStepByStep` |
| Everything is lost | restore from backup, destroy again what was destroyed later, compare all files (ADR-038, `docs/BACKUP.md`) | tested, `make drill` |
| Something is wrong for more than two minutes | operators get an email; if the server is down, a watcher outside notices it (ADR-039, `docs/MONITORING.md`) | tested, `TestUrgent`, `make test-monitoring` |
| The certificate for browsers is not renewed | operators are told ten days before the end (ADR-048) | tested, `TestCertificatesEnd` |
| A new version does not work | the previous one runs with the database as it is, nothing is lost (ADR-047, `docs/UPDATE.md`) | tested, `make upgrade` |
| A process of the website ends | another one is started; the others go on | tested by hand |
| Far too many people at once | pages get slow, none fails (ADR-046, `docs/LOAD.md`) | tested, `make load` |
| A backup fails | the old ones stay, and the page “Health” warns after a day | tested, `TestFailedBackupChangesNothing`, `TestHealth` |

## A real server

The same stack with `deployments/production/compose.yaml` on top (ADR-048): the proxy has the ports 80 and 443 and a certificate for the domain and all names below it, images come from a
registry, there is a real mail server, and systemd starts what is repeated. `scripts/production.sh` does the work; `docs/PRODUCTION.md` is the guide.

## Design of the website

- Pages are made of the building blocks in `apps/web/src/components/ui` (ADR-040). Colours, font and corners are in `src/app/globals.css`, each colour once for light and once for dark.
- `components/ui.module.css` is only for drawings: the plan and the progress of a workflow, the pages of a file, the chart. It is in the layer `components`, so a Tailwind class wins against it.
- The policy for content forbids `style="…"` in the HTML. Values that change are set by script, as in `tile.tsx`.
- A component with an `<svg>` of its own needs `"use client"`. Otherwise React may send parts of it later with `style="display:none"`, which the policy refuses.
- A new page goes into `components/navigation.ts`, with the permission it needs. That only hides the link; the API decides.

## Repository boundaries

| Path | Content |
|---|---|
| `services/dms/` | Go API, workers, migrations, OpenAPI |
| `apps/web/` | Next.js frontend |
| `compose.yaml` | the whole stack, with the settings for development |
| `deployments/` | images, including the OpenCloud build without its web UI, service settings, the file platform of one tenant (`opencloud/compose.yaml`), backups (`backup/compose.yaml`) charts (`monitoring/compose.yaml`), how the pages and emails of Keycloak look (`keycloak/`) and what is different on a real server (`production/`) |
| `poc/` | M0 proofs; never used in production |
| `scripts/` | development stack, real server, versions, backups, all tests of the running stack, licence policy |

The OpenCloud source is not in this repository. The image build fetches the pinned
commit (ADR-001, ADR-012). If a patch is ever needed, it goes into
`docs/upstream-patches/`.

## Known limits
- One OpenCloud per tenant costs memory: 70 to 250 MiB in the proof. Hundreds of
  tenants need several hosts; this and hundreds of Keycloak realms are not tested.
- All file bytes pass through the DMS API, so it needs bandwidth and must stream.
- OpenCloud 9.1 gets free production releases until April 2027. An upgrade or
  subscription must be decided before then.
- Desktop sync clients are not supported (ADR-004).
