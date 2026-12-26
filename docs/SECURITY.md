# Security and threat model

State: M11, part C. **Proven** means tested in `poc/`, **built** means part of the product and tested in CI. **Planned** means designed, not
built; the milestone that must deliver and test it is given. A planned control
protects nothing yet.

Do not report or describe unpatched vulnerabilities in this public repository, neither
in the DMS nor in upstream projects. Findings about upstream are tracked privately.

## What we protect
1. Document content and metadata of each tenant from every other tenant.
2. Integrity of documents, approvals, retention and the audit log.
3. Credentials: service accounts, S3 keys, signing keys, user sessions.
4. Availability of documents, including after an incident.

## Who might attack
A user of another tenant; a user inside a tenant without the right; a tenant
administrator going beyond the tenant; someone with a leaked link; the sender of a
malicious file; someone who took over a worker or stole a credential; an operator of
the platform.

## Trust boundaries
Internet to reverse proxy; browser to API; API to OpenCloud; workers to files from
users; tenant to tenant inside shared PostgreSQL, Solr and Valkey; operators to
production.

## Threats and controls

| # | Threat | Controls | State |
|---|---|---|---|
| 1 | **Tenant reads another tenant's data** in shared systems | tenant from host name and membership; tenant filter in every query; Row Level Security; tenant in cache keys, jobs, events and search filters; negative tests per resource | host name, session, query filter and Row Level Security built; negative tests for every table and every endpoint so far; search, M7: the ID of the tenant is in every question to Solr, and results are read again from PostgreSQL; cache follows with its milestone |
| 2 | Tenant reads another tenant's **files** | own OpenCloud, bucket, S3 key and realm per tenant | built in M3; every CI run checks that logins, file IDs and S3 keys of one tenant are refused at another |
| 3 | **Changing an ID in a URL** (IDOR) | permission check on the loaded object, not on the ID; an unknown ID and one of another tenant get the same answer | built for the organization, M2, for uploads, M3, documents, M4, templates and tags, M5, and workflows, M6: one condition filters lists and single documents (ADR-019) |
| 4 | User goes **around the DMS to OpenCloud** | private network; users have no OpenCloud role; login client has no OpenCloud audience | proven: 401, 403 and 404; private network built in the development stack |
| 5 | Token **stolen or forged** | tokens stay in the backend; signature, issuer, audience, nonce and expiry checked; refresh tokens encrypted | built, M2 (ADR-014) |
| 6 | **Disabled user** keeps access | DMS checks user status on each request and asks Keycloak every 5 minutes | built, M2 (ADR-014) |
| 7 | **Session theft, CSRF, XSS** | HttpOnly SameSite cookie, only its hash stored; changes from other websites refused by `Sec-Fetch-Site` and `Origin`; Content Security Policy with nonce; no CORS | built, M2 |
| 8 | **Malicious upload** | staging and scan before OpenCloud, nothing passes unchecked; new signatures every two hours, and a warning if they are older than three days (ADR-041); type detection by content; size limits; scanner in a container that reaches no other service; files only as download, with a policy that allows no scripts; preview only for images, PDF and plain text, with a fixed type (M4); text is read in a container without network, storage or passwords, one process for each file (ADR-027); pages are drawn in a closed box of WebAssembly without files, network or passwords, new for each file (ADR-030) | built, M3, M7 and M8; tested with files that want to harm the reader. A separate origin for previews is not planned at the moment. Archives with a password are refused; PDF and Office files with one are accepted unchecked (ADR-023) |
| 9 | **Search shows** titles or snippets without permission | permission filter in the query, checked again against PostgreSQL before results are returned; no totals or suggestions | built, M7 (ADR-026): text from files is shown only if it belongs to the current version (ADR-027); comparing fields (ADR-028) goes through the same two checks, and the API cannot read texts from PostgreSQL, only their state; tested with random organizations, an index that is behind, and a manipulated one |
| 10 | **External link** leaks or is guessed | random token of more than 256 bits, stored only as a hash, in the part of the address that browsers never send; expiry, password or code by email, revocation and access log; limits for wrong passwords, codes and visits, and an email to operators if many tries are refused; a link is worth no more than the rights of its maker, checked at every request | built, M8 (ADR-029): tested with many attempts at once, revocation during a visit, other tenants, and everything that can end a link. Whoever has a link without a password or addresses can pass it on. A link only for reading gives pictures with the name of the reader instead of the file (ADR-030) |
| 11 | **Retention or legal hold bypassed** | destruction only through one DMS service that checks holds in the same transaction; separate approval; OpenCloud's trash is not a safeguard. Holds and the archive are checked under the lock of the document; holds have their own permission. Two people and seven days; the API has no account that can destroy files | built, M9 (ADR-032, ADR-033): tested with holds placed at the same moment |
| 12 | Destruction is **incomplete** | one file per version; certificate states when the last backup expires | built, M9 part B (ADR-033): complete only after OpenCloud confirmed every file; deleted text can stay in the files of PostgreSQL and Solr until they tidy up |
| 13 | **Two approvals at once**, or a repeated click | row lock and expected version; unique constraint per decision; the ID of the task as idempotency key | built, M6: tested with everybody answering twice at the same moment |
| 14 | **File changed in storage** | SHA-256 in PostgreSQL, checked at registration and by a regular job | built in M3: checked at registration and at every complete download; OpenCloud itself does not notice a same-size change; every file is read again about every 30 days, sizes are compared daily |
| 15 | **Worker taken over** | separate database role and credentials per worker; the processing worker gets one file, not storage access | database role built in M3: it reads no names, addresses, sessions or audit log. Since M6 it reads who is in which group, department and role, to find the next person of a workflow, and since part D which documents are shared with whom. It gets an email address only from a database function, one for each email that is due. Since M8 it also gets the sealed codes for visitors of links in this way, and nothing else about links. It sees who has written a comment and when, but not the text. Since M7 it reads the names of people and tags for the search index, and it can read and write the texts of files; the API cannot. The worker does hold the key to the files of every tenant. The program that opens the files, the reader, is built in M7: it gets one file at a time, without names. If it is taken over, it can see the files that are read afterwards. Since M8 the worker itself draws the pages of PDF files and pictures. PDFium runs there in a closed box of WebAssembly, and pictures are read by the libraries of Go. PDFium must be updated regularly by hand, because `make vulnerabilities` does not see it |
| 16 | **Service credentials stolen** | all passwords and keys can be changed with one command, after a theft at once; daily account without rights to create spaces | built, M11 part C (ADR-044): CI changes everything and looks that the old values open nothing. Settings can come from secret files; whether a secret manager is needed is decided with the production setup, part E |
| 17 | **Audit log changed** or incomplete | written in the same transaction as the action; application role can only insert; a signed chain of seals, checked daily, with copies at another place | built, M2; search and export since M9, without contents that the reader may not know (ADR-034); seals since M11 (ADR-042): tested with changed, removed and added entries, and with all seals made again. They show a change, they do not prevent it |
| 18 | **Operator misuse** | named accounts with MFA, own program, address and database role without contents of tenants; every action in a log, and in that of the tenant; no access for support | built, M10 (ADR-035): tested with sessions of both sides, and with the role in the database. Creating organizations (ADR-036) is done by a program that accepts no requests; the website and its role in the database can put a person only into an organization that was never open, tested with a manipulated order. The program holds the most powerful passwords, like `tenantctl`. Since M11 all operators are told by email about waves of failed logins and refused links (ADR-039). This does not stop somebody who has the server, the database or the keys: encryption with separate keys, M11 |
| 19 | **Backup stolen or unusable** | encryption for a key that is not on the server; signature; another place and account; protection against deletion by the provider; restore on every change in CI | built, M11 part A (ADR-038): tested with changed, exchanged and missing parts, and by deleting and restoring everything. The place, the protection by the provider and keeping the key safe are up to the operator (`docs/BACKUP.md`). The program for backups can read everything while it runs |
| 20 | **Vulnerable or hostile dependency** | pinned versions and image digests; vulnerability and licence scan in CI; SBOM per release | built; the lists of parts (`make sbom`) are kept by CI for 90 days, and those of a release must be kept with it (part E) |
| 21 | **Overload** by one tenant | rate limits and quotas per tenant; bounded workers; file platform separate per tenant | workers shared fairly and quotas, built in M3; limits for requests by session, tenant and address, built in M11 (ADR-041). Attacks from many addresses must be stopped in front of the DMS |
| 22 | Server fetches an **internal address** (SSRF) through import or connectors | allowlist, no private addresses, no redirects to them | planned, with the first connector |
| 23 | **Monitoring gives away** who the customers are or what they do | numbers for charts name no organization, person or document; own port that is not published, with a token; emails to operators name organizations, but no people or documents | built, M11 part B (ADR-039). Keycloak's own numbers name its realms, and are only in the internal networks |
| 24 | **Somebody listens or changes something between the programs** | TLS with checked certificates on every connection, from an authority of our own; no port without encryption in any network; programs refuse addresses without encryption | built, M11 part C (ADR-043): `make smoke` tries every program with and without encryption and with a wrong authority |
| 25 | **Administration of Keycloak attacked** from the internet | own address, open only on the server itself; the public one passes nothing but the pages for signing in | built, M11 part C (ADR-045): tested by `make smoke` |

## Largest remaining risks
1. **The DMS holds the keys to every tenant's files.** Separate OpenCloud instances do
   not help if the DMS API itself is taken over. Controls: small public surface, secret
   manager with access per tenant, alerts on unusual access, penetration test (M11).
2. **PostgreSQL and Solr are shared.** One wrong query can cross tenants. That is why
   Row Level Security and negative tests are required, not optional.
3. **Upstream fixes arrive with delay.** We depend on OpenCloud releases for the pinned
   line. The private network limits what outsiders can reach.
4. **We patch the OpenCloud image ourselves** (ADR-012). CI rebuilds it every week and
   checks its system packages. Findings in the libraries inside OpenCloud are assessed
   privately, because they cannot be fixed without changing the pinned source.

5. **The text of documents is in PostgreSQL, Solr and their backups** (ADR-027), not only in the file storage.
   All three need the same protection. Destruction removes the text from the first two; backups run out, and a restore repeats the destruction (ADR-038).

## Rules for every feature
- Validate and authorize in the backend. Deny overrides allow.
- Add the cross-tenant negative test together with the feature.
- Write the audit entry in the same transaction as the sensitive action.
- Never log file content, credentials, tokens or signed URLs.
- Use constant-time comparison for secrets, and store only hashes of link tokens.

## When the logs do not fit
The page “Health” or an email says that somebody has changed a log. Nothing stops working. Take it seriously: our programs cannot do this,
so somebody or something with full access to the database did.

1. Do not repair anything yet. Look what does not fit, and since when:

   ```bash
   docker compose run --rm tenantctl log-check
   ```

2. Ask whether there is a harmless reason: somebody worked in the database by hand, `DMS_AUDIT_SECRET` was changed by hand instead of with `scripts/secrets.sh keys`, or the database was
   restored without `scripts/backup.sh restore`.
3. Otherwise treat the server as taken over. Keep a copy of the database as it is, change everything (below, “After a theft”), and look who had access.
4. The number of a seal leads to its entries: column `seal` in `audit_logs` and `platform_logs`. Restore the last backup from before
   on **another** computer (`docs/BACKUP.md`) and compare these entries.
5. When you know enough, say so. Your reason is written into the log of the platform, and a new chain of seals begins:

   ```bash
   docker compose run --rm tenantctl log-accept "What happened, and what was done"
   ```

“New entries of the logs are not protected” means that no seals are made, or that they are not copied. Look at the log of `provisioner`, and
at that of the last `scripts/backup.sh note`.

## Changing passwords, keys and certificates
Once a year, and when somebody with access to the server leaves (ADR-044). The pages are away for one to two minutes each time, so do it at night. Make a backup before.

```bash
scripts/secrets.sh passwords
```

```bash
scripts/secrets.sh keys
```

And on the next day:

```bash
scripts/secrets.sh finish
```

Nobody has to sign in again. If a command stops with an error, repair the reason and go on with `scripts/secrets.sh continue` (if `passwords` stopped before it changed anything: the
same command again). At the end make a backup, because the last one has the old passwords. When everything was changed the last time:

```bash
scripts/secrets.sh list
```

Certificates end after 397 days. Operators get an email 30 days before. This makes new ones, also a new authority:

```bash
scripts/secrets.sh certificates
```

**After a theft**, or if somebody unknown was on the server: do `passwords`, `keys` and `certificates` at once, and then end the old keys without waiting for a day. Everybody must sign in again:

```bash
scripts/secrets.sh finish now
```

Not changed by this: the access to the S3 provider and mail server (change it there and in `.env`, then `docker compose up --detach`), and the keys of the backups (`docs/BACKUP.md`).
If the old authority could have been stolen too, run `certificates` twice, because the last authority is still trusted after the first time.

## Administration of Keycloak
It is at <http://localhost:8081> on the server only (ADR-045). From another computer, through SSH:

```bash
ssh -L 8081:127.0.0.1:8081 SERVER
```

## Before the first customer
Penetration test (`docs/PENETRATION_TEST.md`), restore drill, secret rotation drill, legal review of licences and
retention, and chosen values for RPO, RTO and backup lifetime.
