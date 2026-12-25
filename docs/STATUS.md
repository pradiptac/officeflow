# Status

**Current milestone:** M2, login, tenants and organization, waiting for go-ahead
**Completed:** M0, technical proof; M1, developer environment (`docs/milestones/M01-developer-environment.md`)
**Last updated:** 2026-12-25

## Done in M1
- Go API skeleton: settings, logs, health, standard errors, clean shutdown.
- Migrations and tenant separation in PostgreSQL (ADR-013).
- Website skeleton that shows the state of the system.
- Development stack with one command: `make dev`, tested by `make smoke`.
- OpenCloud image from the pinned source without web UI and login page.
- CI, all jobs green, with tests, linters and scans for vulnerabilities, secrets and licences.

## Blockers
- None. ADR-013 needs approval before M2. The backup
  lifetime (ADR-010) must be chosen before production use.

## Next smallest task
M2 step 1: login through Keycloak and the session cookie.

## Environment notes
- `README.md` explains setup and daily work.
- Behind a proxy with its own certificate, image builds need a private override that
  replaces the base images (`additional_contexts`); do not add it to the repository.
- The blueprint document itself is not in this repository.
