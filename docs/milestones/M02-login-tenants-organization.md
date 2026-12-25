# M2: Login, tenants and organization

| Acceptance criterion | State | Evidence |
|---|---|---|
| Two isolated test tenants | Done | `make smoke` creates `smoke-a` and `smoke-b` in the real Keycloak |
| User, department and group management works | API done; pages missing | `internal/organization`, `api/openapi/openapi.yaml` |
| Cross-tenant negative tests pass | Done | every table: `TestOtherTenantIsOutOfReachInEveryTable`; every endpoint: `TestNobodyReachesOverTheFence`; sessions and logins: `TestSessionsAndLoginsStayInTheirTenant` |

Both "every" tests fail if a new table, or a new endpoint that takes data, is not covered.

## Deliberately not in M2
| Item | Where it belongs |
|---|---|
| Web interface for operators | M10; until then `tenantctl` |
| Audit log viewer and export | M10; the entries are written now |
| General request limits per tenant | M3 and M11. Now: Keycloak blocks password guessing, and invitations are limited |
| Outbox and events | M3; nothing listens to changes of the organization yet |
| Separate internal address for the Keycloak administration | before production |
| Own design and texts for login page and invitation mail | before the first customer |
