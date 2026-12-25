# Corporate DMS

A document management system for many companies on one platform, built with Go, Next.js
and PostgreSQL. Files are stored in a pinned release of OpenCloud Community.

Status: early development. See `docs/STATUS.md`.

## Start

You need Docker with Compose, `make`, and about 6 GB of free memory.

```bash
make dev
```

Then open http://localhost:8080. The first start takes several minutes, because
OpenCloud is compiled from source. Random passwords are written to `.env`, which stays
on your computer.

| Address | What |
|---|---|
| http://localhost:8080 | website and API (`/api/v1`) |
| http://auth.localhost:8080 | Keycloak; user `admin`, password `KEYCLOAK_ADMIN_PASSWORD` in `.env` |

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

`make check` runs what needs no running stack. `make smoke` tests the running stack and
stops services to see what happens. Run `make` for all commands.

For fast reloading of the website while the stack runs:

```bash
cd apps/web && pnpm install && DMS_API_URL=http://localhost:8080 pnpm dev
```

`make stop` keeps the data. `make reset` deletes all development data. If you delete
`.env`, run `make reset` too, because the databases keep the old passwords.

## Where things are

| Path | Content |
|---|---|
| `services/dms` | Go API, migrations, `api/openapi/openapi.yaml` |
| `apps/web` | Next.js website |
| `compose.yaml`, `deployments` | development stack and images |
| `docs` | status, decisions, architecture, security, milestones |
| `poc` | proofs from the first milestone, not used by the product |

## Rules worth knowing

- Never change a migration that was applied. Add a new one.
- Every new table needs a Row Level Security policy; a test checks it.
- Every new endpoint needs an entry in the OpenAPI file; a test compares them.
- No secrets in Git, and no unpatched vulnerabilities of other projects.
