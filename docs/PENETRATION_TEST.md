# Penetration test

What a tester from outside needs before the first customer (`docs/SECURITY.md`). The owner orders the test; whoever has written the
code should not do it. Expect 10 to 15 days of work for the whole scope.

## Scope
| In scope | How it is reached |
|---|---|
| Website and API of the organizations | `https://ORGANIZATION.DOMAIN`, API at `/api/v1`, described in `services/dms/api/openapi/openapi.yaml` |
| External links | `https://ORGANIZATION.DOMAIN/link`, the token is behind the `#` |
| Administration of the platform | `https://platform.DOMAIN`, `services/dms/api/openapi/platform.yaml` |
| Signing in | `https://auth.DOMAIN` (Keycloak, unmodified) |
| The programs behind the proxy | second stage, from a container in each of the internal networks (`compose.yaml`) |
| Uploaded files on their way through scanner, reader and preview | with files that the tester makes |

Not in scope: the providers of server, S3 and mail; attacks that only overload; tricking people. The unmodified code of Keycloak, OpenCloud, Solr and PostgreSQL is only in scope as far as our settings are.

## Environment
A copy of production with the same settings on a server of its own, with invented organizations and documents. **Never the real one**, because the test may destroy data.
Test on a fixed version, with its list of parts (`make sbom`). The tester gets the source code: that finds more in the same time.

For the first days, warnings and limits stay on. It is worth knowing which attack the operators notice. Afterwards the tester may ask for higher limits (`DMS_LIMIT_...`).

## Accounts
| Organization | Accounts |
|---|---|
| A | administrator; person with `workflows.manage`; person with the permissions for retention and holds; two normal people in different departments; one without any role; one disabled |
| B | administrator; one normal person |
| Suspended organization C | administrator |
| Platform | one operator with a second factor |
| Without an account | one link to a document with a password, one with a code by email, one expired, one revoked |

Each organization gets some documents of every classification, a shared one, one in the trash, one in the archive, one under a legal hold and a running workflow.

## What to try
The numbers are the threats in `docs/SECURITY.md`.

| Goal | Threats | Good starting points |
|---|---|---|
| See or change anything of organization B from A | 1, 2, 3 | IDs of B in every request; host name, `X-Forwarded-Host`; session of A at the address of B; search, suggestions and error texts; time that answers take |
| See a document without permission in the same organization | 3, 9 | search with filters and comparisons, texts of older versions, notices, history, comments, lists of workflows, previews |
| Get more rights | 3, 18 | roles and groups, deputies, handing over, giving a permission that one does not have |
| Become an operator, or reach their pages with a session of an organization | 18, 25 | host names, cookies, the realm of operators, second factor |
| Take over a session or an account | 5, 6, 7 | sign-in and sign-out, invitations, old tokens, another website, scripts in names, tags, templates, comments and file names |
| Get in with an external link | 10 | guessing, passwords and codes, expired and revoked links, download limits, what a link shows of the organization |
| Use a file as a weapon | 8 | archives in archives, very large pictures, PDFs with scripts, wrong types, file names, documents that load something from outside |
| Destroy or change without permission | 11, 12, 13 | holds and archive while another request runs, one person as both approvers, repeated and simultaneous requests |
| Change something without a trace | 14, 17 | every sensitive action without an entry in the log; with access to the database: changing old entries |
| Go around the DMS | 4, 16, 24 | from each internal network: OpenCloud, S3, Solr, Valkey, PostgreSQL, Keycloak's administration, connections without encryption |
| Learn who the customers are | 23 | answers for unknown organizations, certificates, the public status, numbers for charts |
| Stop others from working | 21 | only with agreement: many requests, uploads and searches from one organization |

## Rules
- Written permission from the owner, with dates, addresses from which the tests come, and a phone number on both sides.
- If the tester finds real data or a critical hole, they stop and call at once.
- Passwords and documents of the test are deleted afterwards, also the reports on the tester's computers after the agreed time.

## Results
The report contains for each finding: how to repeat it, what an attacker gains, how bad it is (CVSS 4.0), and an idea for the repair.

- **The report never goes into this repository**, nor into public issues. The repository is public. Repairs describe the change, not the attack, until they are installed everywhere.
- Critical and high findings are repaired and tested again before the first customer. For the others the owner decides, with a date.
- Every repair gets a test that fails without it.
- Holes in the programs of others go to their makers in private. We do not publish them.

Again after a year, and after large changes of sign-in, permissions, external links or the file platform.
