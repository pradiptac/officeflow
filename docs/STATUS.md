# Status

**Current milestone:** none in progress; M3 is next
**Completed:** M0, technical proof; M1, developer environment (`docs/milestones/M01-developer-environment.md`);
M2, login, tenants and organization (`docs/milestones/M02-login-tenants-organization.md`)
**Last updated:** 2026-12-25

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

## Blockers
- None. The backup lifetime (ADR-010) must be chosen
  before production use.

## Next smallest task
After approval by the owner: plan M3.

## Environment notes
- `README.md` explains setup and daily work.
- Behind a proxy with its own certificate, image builds need a private override that
  replaces the base images (`additional_contexts`); do not add it to the repository.
- The blueprint document itself is not in this repository.
