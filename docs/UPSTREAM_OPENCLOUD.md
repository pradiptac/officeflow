# OpenCloud upstream: pin and verified facts

Everything here was read in, or run against, the pinned source on 2026-12-24
unless marked otherwise.

| Item | Value |
|---|---|
| Repository | https://github.com/opencloud-eu/opencloud |
| Pin (ADR-001) | `v9.1.2`, commit `0cb3d0a98f89af18cb05af1938a1f1ee31333873` (branch `stable-9.1`) |
| Go | `go 1.26.0` in `go.mod`; CI image `golang-ci:1.26` |
| Node | CI image `nodejs-ci:24`; pnpm 11.1.3 for the IDP UI |
| Storage engine | `github.com/opencloud-eu/reva/v2 v2.52.5`, vendored |
| Bundled web UI | `opencloud-eu/web v8.2.4` |
| Local patches | none |

## Release channels

| Line | Newest tag | Go | reva |
|---|---|---|---|
| stable-7.2 | v7.2.7 | 1.25 | v2.46.11 |
| stable-9.1 | v9.1.2 | 1.26 | v2.52.5 |
| rolling | v9.3.0 | 1.26 | v3.1.0 |
| `main` (`f6004260`) | - | 1.27.5 | merged into the repository |

- The [v9.1.1 notes](https://github.com/opencloud-eu/opencloud/releases/tag/v9.1.1)
  call it a production release and say that from April 2027 production releases
  "will only be available with a subscription". Rolling stays public and free.
- [Upstream says](https://opencloud.eu/en/code-is-quick-to-generate-but-proper-maintenance-takes-time)
  the November 2026 production release gets patches until the April 2027 one and
  no fixes after that, and that licences and source access do not change.
- The v9.1.2 notes carry the label "rolling" although the tag is on `stable-9.1`.
  Treated as a labelling slip; not confirmed with upstream.

## Build and test

```bash
git clone --depth 1 --branch v9.1.2 https://github.com/opencloud-eu/opencloud.git
```

```bash
GOTOOLCHAIN=go1.26.12 make generate
```

```bash
GOTOOLCHAIN=go1.26.12 make -C opencloud build
```

```bash
GOTOOLCHAIN=go1.26.12 go test -tags disable_crypt ./...
```

Results on 4 cores / 15 GB: generate 3m41s, build 1m37s, one 127 MB binary.
Unit tests: 1m38s, 118 packages pass, 2 fail (`services/search/pkg/opensearch`
and `services/search/pkg/parity`).
Both start an OpenSearch container. Without Docker they cannot run; with Docker the
build container refused the memory-lock limit they request (`error setting rlimit
type 8`). They are not verified either way. The DMS uses Solr, not this service.

- With Go 1.27.5 `make generate` fails: the pinned mockery 3.7.4 cannot read
  Go 1.27 export data (`undefined: clamd` is a symptom, not the cause).
- `make generate` is needed only for tests, the login page and the web UI. The server
  for the DMS builds from the plain checkout with `go build` in about two minutes:
  `deployments/docker/opencloud.Dockerfile`. It checks the commit and that the source
  is unmodified. The image has no tools for the `posix` storage driver.
- `make generate` leaves `.bingo/go-xgettext.mod` modified in the checkout.
- An idle, nearly empty single-binary instance used 160 MB RSS (one sample).

## Licences

| Component | Licence | Note |
|---|---|---|
| Server, reva | Apache-2.0 | root `LICENSE`; no `NOTICE` file in the server repo |
| **Web UI** | **AGPL-3.0** | downloaded by `make generate` and embedded in the server binary |
| Go modules in the binary (325) | permissive, 6 with MPL-2.0 | no GPL or AGPL |

Full inventory, including npm: `docs/licences/README.md`. To build without the web
UI, leave `services/web/assets/core` empty except for `.keep` before `go build`
(tested, 11 MB smaller, passes `poc/s3-storage`). See ADR-012.

## Answers to the blueprint's open questions (section 27)

1. **APIs.** Graph `/graph/v1.0` and `/graph/v1beta1` (users, drives, items,
   invite, links, permissions, `createUploadSession`), WebDAV `/dav/spaces/{id}`
   and TUS for bytes, `/remote.php/dav/meta/{id}/v` for versions,
   `/dav/spaces/trash-bin/{id}` for trash. No HTTP webhooks: events are on NATS.
2. **Shared-instance isolation.** Native multi-tenancy exists
   (`OC_MULTI_TENANT_ENABLED`) but does not meet the blueprint's bar.
   See ADR-002.
3. **Users.** One OIDC issuer per instance. Users resolve from LDAP or are
   auto-provisioned at first login; auto-provisioning is not available in
   multi-tenant mode, where users come from LDAP or the Graph education API.
4. **Storage drivers.** `posix` (default), `decomposed`, `decomposeds3`
   (blobs in S3, metadata on a filesystem) and legacy `owncloudsql`. All are in
   the community source. No Google Drive or MEGA driver.
5. **Delete, trash, versions.** Observed: delete moves to trash, restore keeps
   the file ID and content, overwrite keeps the file ID and creates a
   retrievable version. **Trash is purged after 30 days by default** through
   `STORAGE_USERS_PURGE_TRASH_BIN_*`. This is a command that nothing starts by itself;
   the DMS must not start it.
6. **Custom metadata.** A custom WebDAV property round-trips. Good for a DMS
   back-reference; PostgreSQL stays authoritative.
7. **Events.** NATS JetStream: upload received/ready, `UploadReady.IsVersion`,
   move, trash, restore, purge, version restore, lock, space, share and link
   events. File events are Go/JSON structs without a published stable schema, so
   the adapter must tolerate change and be backed by reconciliation.
8. **Upgrades.** Per-version guides at docs.opencloud.eu. 7.2 to 9.1 needs
   manual steps; Redis cache/store support was removed in 9.x. Not rehearsed.
   Rehearsed on 2026-12-26 with `scripts/upgrade.py`, `decomposeds3` and the settings of the DMS: 9.1.1 to 9.1.2 and 9.1.2 to 9.3.0 (reva v3), each back and
   forward again on the same data, without manual steps. 9.3.0 also passes `make contract`. No setting that the DMS uses was renamed between 9.1.2 and 9.3.0.
9. **Office.** The `collaboration` service supports Collabora, ONLYOFFICE and
   Microsoft over WOPI, off by default. Not tested.
10. **Google Drive / MEGA.** Not investigated. Separate feasibility task.

## S3 storage (`decomposeds3`)

Tested 2026-12-25 with `poc/s3-storage/proof.py` against versitygw 1.12.0. Other
S3 products are not tested.

- Small and 40 MB multipart files round-trip. Objects are stored as plain content
  under `{space id}/{blob id}`; file names stay in the metadata on local disk. The
  bucket alone is therefore **not** a backup: metadata and bucket must be backed up
  together.
- During an S3 outage reads fail with 500. Uploads still return 201 and appear in
  listings, but the content returns 425 until it is stored.
- After S3 returns, such an upload did not complete by itself within 10 s, nor with
  `uploads sessions --resume`; `--restart` completed it. A client retry also works.
- After an outage of 4 s with 12 parallel writers, 163 of 2522 uploads were not ready 3 s
  after the last upload; 5 s later all of them were.
- In an earlier run, an upload made just before S3 stopped stayed at 425 for good. It could
  be neither trashed (425) nor purged (409). Seen once; the cause is not known.
- An upload accepted during the outage survived a hard kill of OpenCloud and
  completed after restart.
- Same-size tampering in the bucket is not detected (ADR-007).

**Upstream defect: purge keeps old versions.** On `decomposed` and
`decomposeds3`, purging from trash leaves the content of older versions in
storage. `posix` removes it. Cause: `tree.removeNode` looks for revisions with a
path whose directory prefix has been stripped, so nothing matches; `main` has the
same lines. `opencloud revisions purge --dry-run=false` removes the leftovers, but
without `--resource-id` it removes all old versions in the instance. The DMS avoids
the problem with ADR-006. Not yet reported upstream.

## Identity (Keycloak)

Tested 2026-12-25 with `poc/identity/proof.py`, Keycloak 26.8.4, one realm per
tenant, OpenCloud without its own IDP and web UI. Required settings, none default:

| Setting | Value | Reason |
|---|---|---|
| `PROXY_OIDC_AUDIENCES` | one per instance | without it, a token issued for any other application in the realm is accepted |
| `PROXY_OIDC_ACCESS_TOKEN_VERIFY_METHOD` | `jwt` | needed for the audience check |
| `PROXY_USER_OIDC_CLAIM`, `PROXY_AUTOPROVISION_CLAIM_USERNAME` | `sub` | keeps the account when username or email changes |
| `PROXY_USER_CS3_CLAIM` | `username` | matches the subject stored as username |
| `GRAPH_USERNAME_MATCH` | `none` | subjects can start with a digit |
| `PROXY_ROLE_ASSIGNMENT_DRIVER` | `oidc` | roles come from Keycloak; no role means 403 |

Keycloak adds the audience only through an audience mapper on the client. Tokens
that are expired, altered, unsigned, from another realm or for another application
are refused with 401. Service accounts also need a `name` claim, added with a mapper.

## One instance per tenant

Tested 2026-12-25 with `poc/tenant-lifecycle/proof.py`: Keycloak on PostgreSQL,
versitygw, and the official image `opencloudeu/opencloud:9.1.2`
(`sha256:f0ca354d...cf0d66`), whose revision label is the pinned commit.

- Three tenants created at the same time in 5 to 7 s. Create can be repeated after
  an interruption without changing an existing tenant.
- Each tenant has its own S3 key; it cannot list another tenant's bucket.
- Backup of a running tenant (about 600 small files, one of 40 MB) took 36 to 39 s,
  mostly the Keycloak export, which starts a second Keycloak process. A stopped
  backup meant 4 to 6 s of downtime. Restore took 6 to 10 s.
- Restore keeps file IDs, trash, passwords and user subjects.
- Delete left no content of the tenant on disk, and the other tenant was unaffected.
- Process memory was 70 to 250 MiB and varies with garbage collection. Switching off
  15 unused services gave no reliable saving; do it to reduce attack surface. Large
  data sets and long running times are not measured.
- `/graph/v1.0/me` answers before WebDAV is ready (502 for a few seconds). A
  readiness check must test both.
- `opencloud backup consistency` checks metadata against S3. In one of two runs of a
  backup taken during uploads it reported entries for those in-flight uploads.

Not covered: backup encryption, a secret manager, upgrades between OpenCloud
versions, and point-in-time recovery.

## Events and NATS

Tested 2026-12-25 with `poc/events/proof.py`, NATS 2.15.4 outside OpenCloud, one
account per tenant.

- OpenCloud runs fully on an external NATS (`OC_EVENTS_*`, `OC_CACHE_*`,
  `OC_PERSISTENT_STORE_*`, `MICRO_REGISTRY_*`, with `nats` excluded).
- Events go to the JetStream stream `main-queue` and are kept for 7 days. A durable
  consumer gets events sent while it was down, and gets unacknowledged ones again
  with the same event ID.
- `UploadReady`, `ItemTrashed` and `ItemPurged` carry the file ID. `ItemMoved` carries
  only the old and new path.
- **Events can be lost.** They are published after the change, and a failure is only
  logged. With NATS down, a delete and a rename succeeded (after 10 s) and their events
  arrived later; when OpenCloud was killed in that window, the event never came.
- Gaps, such as events past the 7 days, show in the stream sequence numbers.
- **NATS is a hard dependency.** While it is down, reads take about 5 s and uploads
  return 500, although such an upload was stored and became readable afterwards.
- **After an outage of about 40 s, valid credentials got 401 for another 26 s.**
  Services register in NATS every 25 s with a 30 s lifetime. After a 10 s outage
  this usually did not occur, but one of the runs showed failed listings.
- The built-in NATS has no authentication. It listens on loopback by default; opened
  to a network it accepted an anonymous connection.

## Files through WebDAV and Graph

Tested 2026-12-25 on `decomposeds3`. `services/dms/internal/opencloud/contract_test.go`
repeats most of it against the running stack: `make contract`.

- `/dav/spaces/{file id}` reads (also ranges), lists and trashes a file by its ID, without
  a path. The upload returns the ID in `OC-FileId`.
- An upload to an existing name overwrites it, also with `If-None-Match: *`.
- An interrupted upload leaves no visible file, and its name can be used again.
- Uploading into a missing folder gives 409; creating an existing folder gives 405.
- Listing with `Depth: infinity` is refused with 400. With `Depth: 1` a list has the same
  file IDs and sizes as the upload; a missing folder gives 404.
- **A new space gets a quota of 1 GB**, unless it is created with `quota.total` 0, which
  means none. Space names must not contain `/ \ . : ? * " > < |`.
- Inviting an account that already has access gives 409.
- With `PROXY_TLS=false` an instance serves plain HTTP. The development stack uses this
  inside its private network.

## Destroying files

Tested 2026-12-26 on `decomposeds3` with v9.1.2.

- `DELETE /dav/spaces/trash-bin/{file id}` answers 204, and the object is gone from the bucket. A second time gives 409.
- Of the roles for spaces only "Can manage" may do this for single files. The account `dms-destroyer` has it; the
  daily account "Can edit" gets 403.
- `PROPFIND` with `Depth: 1` on `/dav/spaces/trash-bin/{space id}` lists the trash with the original places.
- **If the object storage is down at that moment, OpenCloud answers 500, but has already forgotten the file and its place in
  the trash. The content stays in the bucket for good**, and further tries give 500. The DMS therefore reads the file
  first, counts only 204 as gone, and asks an operator if the file is neither confirmed nor in the trash.

What the operator does when `tenantctl problems` shows such a file: look for leftovers inside the container of the tenant,

```bash
opencloud backup consistency -p /var/lib/opencloud/storage/users -b decomposeds3
```

remove the "blob orphaned" of this file from the bucket, and then tell the DMS:

```bash
docker compose run --rm tenantctl confirm-destroyed acme FILE_ID
```

## Other observations for the adapter

- Uploads are asynchronous. A download returns 425 until post-processing ends;
  register a version only after that.
- A wrong `OC-Checksum` is rejected with 400, so the DMS can enforce integrity
  end to end. OpenCloud uses SHA-1 there; the DMS computes SHA-256 itself.
- `GET /graph/v1.0/me` succeeds before storage is ready. Health checks must
  exercise a write.
- Antivirus (ClamAV over a local socket, or ICAP) runs as a post-processing step.
  Its default size mode scans only part of large files.
- OpenCloud's search index was slow or incomplete in short tests (restored files
  not found within 3 s, some new files not within 10 s). The DMS uses Solr.
