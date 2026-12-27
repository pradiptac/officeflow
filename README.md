# Corporate DMS

A document management system for many companies on one platform, built with Go, Next.js
and PostgreSQL. Files are stored in a pinned release of OpenCloud Community.

What it can do: `docs/FEATURES.md`. The API: `docs/API.md`. Status: early development, see `docs/STATUS.md`.

## Start

You need Docker with Compose, `make`, and about 7 GB of free memory.

```bash
make dev
```

Then open http://mail.localhost:8080, choose the invitation for `admin@dev.example`, set
a password and sign in at http://dev.localhost:8080. The first start takes several minutes, because
OpenCloud is compiled from source. Random passwords are written to `.env` and
`.tenants/`, which stay on your computer.

| Address | What |
|---|---|
| http://dev.localhost:8080 | tenant "dev": website and API (`/api/v1`) |
| http://demo.localhost:8080 | tenant "demo", to see that tenants are separate |
| http://mail.localhost:8080 | all mail the system sends; the first login starts with the invitation there |
| http://localhost:8080 | state of the system |
| http://platform.localhost:8080 | administration of the platform, for operators; see below |
| http://auth.localhost:8080 | only the pages for signing in |
| http://localhost:8081 | administration of Keycloak; user `admin`, password `KEYCLOAK_ADMIN_PASSWORD` in `.env` |

Nothing else can be reached from outside the containers. To look into the database:

```bash
docker compose exec postgres psql -U postgres dms
```

## Work

For tests and linters outside the containers you also need Go 1.27, Node 24, pnpm 10,
Python 3 and golangci-lint 2.

```bash
make check
```

```bash
make smoke
```

```bash
make e2e
```

`make check` runs what needs no running stack. `make smoke` tests the running stack and
stops services to see what happens. `make e2e` uses the pages in Chrome like a person;
set `CHROMIUM_PATH` to use another Chromium. Run `make` for all commands.

For fast reloading of the website while the stack runs:

```bash
cd apps/web && pnpm install && DMS_API_URL=http://localhost:8080 pnpm dev
```

This shows pages without a login only, because Keycloak sends people back to port 8080.
To see changes behind the login, rebuild with `docker compose up -d --build web`.

Every tenant has its own OpenCloud. This creates another tenant with its files at the command line:

```bash
scripts/files.sh add acme "Acme" admin@acme.example
```

`make contract` tests whether OpenCloud, ClamAV, the object storage and the reader of texts
behave as the DMS expects. Run it after changing one of their versions.

This shows what needs the attention of the operator:

```bash
docker compose run --rm tenantctl problems
```

The search index repairs itself. This writes it again for one tenant at once:

```bash
docker compose run --rm tenantctl reindex acme
```

Files whose text could not be read are listed as problems. This tries them again:

```bash
docker compose run --rm tenantctl reread acme
```

A tenant can store 10 GB at first. This changes it to 50 GB, with files up to 500 MB:

```bash
docker compose run --rm tenantctl limit acme 50 500
```

Plans give several tenants the same limits. Operators make them on their website. Another system, such as one for invoices, can
read them, give a tenant a plan until a last day (`-` for an open end), and get the use of a month as a table:

```bash
docker compose run --rm tenantctl plans
```

```bash
docker compose run --rm tenantctl subscribe acme Medium 2027-12-31
```

```bash
docker compose run --rm -T tenantctl usage 2026-12 > usage.csv
```

The worker compares the files with OpenCloud every day. This does it within a minute, for
example after a restore:

```bash
docker compose run --rm tenantctl check acme
```

Certificates of destruction say when the last backup with the document ends if the worker knows for how many
days backups are kept, for example `DMS_BACKUP_DAYS=90`. Otherwise they say that it is not known.

Emails about problems, charts and what to do: `docs/MONITORING.md`. `make monitoring` starts the charts.

How many people and documents it carries, and what a server needs: `docs/LOAD.md`.

Setting up a real server: `docs/PRODUCTION.md`. Making a version: `docs/RELEASE.md`.

Changing versions, also of OpenCloud, and going back: `docs/UPDATE.md`.

Backups and how to restore them: `docs/BACKUP.md`. `make drill` proves that it works: it deletes the whole development stack and restores it.

The people who run the platform have their own website. This adds one; the invitation asks for a password and for an app with codes:

```bash
docker compose run --rm tenantctl operator-add olga@host.example
```

Operators can create organizations there. In production the deployment tool starts the file storage of a new one; in development this
command does it:

```bash
make storage
```

Tenants can also be managed with a tool; run it without arguments to see what it can do:

```bash
docker compose run --rm tenantctl
```

`make stop` keeps the data. `make reset` deletes all development data. If you delete
`.env`, run `make reset` too, because the databases keep the old passwords.

## Where things are

| Path | Content |
|---|---|
| `services/dms` | Go API, worker, administration, migrations, descriptions of the APIs in `api/openapi` |
| `apps/web` | Next.js website |
| `compose.yaml`, `deployments` | development stack and images |
| `docs` | status, decisions, architecture, security, milestones |
| `poc` | proofs from the first milestone, not used by the product |

## Rules worth knowing

- Never change a migration that was applied. Add a new one.
- Every new table needs a Row Level Security policy; a test checks it.
- Every new endpoint needs an entry in the OpenAPI file; then run `make api-docs`. Tests compare code, OpenAPI file and `docs/API.md`.
- Whoever changes what people can do changes `docs/FEATURES.md` in the same commit.
- No secrets in Git, and no unpatched vulnerabilities of other projects.
