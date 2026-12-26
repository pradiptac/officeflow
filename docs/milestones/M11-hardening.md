# M11: Hardening and production release

| Acceptance criterion | State | Evidence |
|---|---|---|
| Agreed load targets are met | Met on 4 cores and 16 GB; the goal must be confirmed by the owner (ADR-046) | `make load`, `docs/LOAD.md` |
| Critical and high security issues are resolved | None is known in our code; the penetration test must be done by somebody outside | CI, `docs/PENETRATION_TEST.md` |
| Tested restore within the agreed time and loss | Restore done in part A; the goals must be confirmed by the owner | `make drill`, `docs/BACKUP.md` |
| The release checklist is signed off | The list is there; the owner signs it off | `scripts/production.sh check`, `docs/PRODUCTION.md` |

The new design of the website (ADR-040) was made between part B and part C, because the owner asked for it.

## Parts
| Part | Content | State |
|---|---|---|
| A | Backup and restore: encrypted, at another place, with a fixed lifetime; restore drill; runbook (ADR-038) | Done |
| B | Monitoring: numbers about load, queues, errors, storage; dashboards; emails to operators about problems (ADR-039) | Done |
| C | Protection against misuse: limits for requests, audit log that shows changes, copy of it outside, list of parts for each release, changing passwords, daily virus signatures, encrypted connections between the services, paper for the penetration test (ADR-041 to ADR-045) | Done |
| D | Load tests with many organizations and documents; changing versions and going back, also of OpenCloud (ADR-046, ADR-047) | Done |
| E | Production setup: certificates, images from a registry, passwords in files, timers, checklist, last documents (ADR-048) | Built; a real server is still missing |

## Criteria for part A
| Criterion | Evidence |
|---|---|
| After everything is deleted, a backup brings back sign-in, documents, search and passwords | `make drill` |
| A backup during work is complete: uploads in between are in it and are stored later | `TestUploadsInFlightAreInTheBackup`, `TestFilesThatChangeWhileTheyArePacked`, `make drill` |
| A backup that fails anywhere does not look like one, and removes nothing | `TestFailedBackupChangesNothing` |
| Nothing in the store can be read without the key, and the key is not on the server | `TestBackupAndRestore`, `make drill` |
| Every change, exchange or loss of a part is noticed; a damaged database is not used | `TestChangedBackupsAreNoticed`, `TestOnlyNewFilesAreStored` |
| Unchanged files are stored once; what was lost in the store is stored again | `TestOnlyNewFilesAreStored`, `make drill` |
| After the chosen number of days nothing is left of a destroyed file | `TestOldBackupsAreRemoved` |
| What was destroyed after the backup is destroyed again, with its certificate, also under a hold that had ended | `TestDestroyAgainAfterRestore`, `make drill` |
| Nobody but the owner of the database can use this way around the checks | `TestDestroyAgainAfterRestore`, `TestRoleForBackups` |
| After a restore all files are where the database says; this is compared only when everything runs again | `TestAfterRestore`, `make drill` |
| Sessions from before a restore are worthless | `TestAfterRestore`, `make drill` |
| A restore never writes over anything | `TestBackupAndRestore`, `make drill` |
| The role for backups reads all tables and can change none | `TestRoleForBackups` |
| Operators see that there is no fresh backup | `TestHealth`, `make e2e` |

## Criteria for part B
| Criterion | Evidence |
|---|---|
| Operators learn within minutes that a program is silent or cannot reach a service, and when it is over | `TestUrgent`, `make test-monitoring` |
| Nobody gets a flood of emails: two minutes of patience, ten minutes between emails, others once a day | `TestUrgent`, `TestOthersOnceADay` |
| Several copies send one email; one that dies while sending does not stop the others | `TestSeveralAtOnce` |
| If the mail server is away or refuses an address, the others are told, and later | `TestMailServerIsAway` |
| The public status is not `ok` when nobody would be told | `TestNobodyLooks`, `TestMailServerIsAway` |
| Every kind of problem has words in the emails, on the website and in the API description | `TestWords`, `TestRoutesMatchOpenAPI`, `platform.test.ts` |
| Failed logins and refused links are counted and told | `TestFailures`, `TestLimits`, `TestPasswordsOfLinks`, `make test-monitoring` |
| Numbers only with the token; no organization, person or document in them | `TestHandler`, `TestHealth`, `make test-monitoring` |
| Every number in the charts exists, and every number is in a chart | `make test-monitoring` |
| The role of `platform` can write only its alerts | `TestRoleOfThePlatform` |

## Criteria for part C, first half
| Criterion | Evidence |
|---|---|
| Too many requests are refused: by session, organization and address; strangers do not disturb people who are signed in | `TestTooManyRequests` (identity, tenants), `make smoke` |
| An invented address or session is no way around it | `TestTooManyRequests`, `make smoke` |
| Several copies share the counts; without Valkey each counts for itself | `TestSeveralCopiesCountTogether`, `TestWithoutValkeyEachCopyCountsAlone` |
| A changed, removed or added entry of a log is noticed, also when somebody has full access to the database | `TestEveryChangeIsNoticed`, `make smoke` |
| It is noticed when somebody makes all seals again with the key | `TestCopiesOfSeals` |
| Findings stay until an operator accepts them with a reason | `TestAccepting`, `make smoke` |
| After a restore the logs fit | `make drill` |
| Operators are told | `TestLogs`, `TestHealth` |
| Signatures of ClamAV that are too old are noticed | `TestFreshSignatures` |
| Every image has a list of its parts | `make sbom`, in CI |

## Criteria for part C, second half
| Criterion | Evidence |
|---|---|
| Every program answers only with encryption and a certificate that ours trust | `make smoke` |
| A program refuses an address without encryption, unless it is on this computer | `TestNothingGoesOutWithoutEncryption` |
| Strangers' certificates, and those for another name, are refused | `TestCertificates`, `make smoke` |
| Making new certificates breaks nothing, and operators are told before old ones end | `TestCertificatesAreKept`, `make rotation`, `TestCertificatesEnd` |
| All passwords can be changed; the old ones open nothing, people stay signed in | `make rotation` |
| All keys can be changed; the old ones count until `finish`, then no more | `TestPreviousSecret`, `TestSecretsDuringAChange`, `make rotation` |
| Old seals of the logs stay valid, but nobody can make new ones with an old key | `TestAnotherKey`, `make rotation` |
| The administration of Keycloak is not at its public address | `make smoke` |
| Operators see what was changed and when, never a value | `TestSecretsAreLogged`, `make rotation` |
| A tester from outside knows what to test, and where the report goes | `docs/PENETRATION_TEST.md` |

## Known limits of part C
- The penetration test itself must be ordered by the owner.
- Certificates between the programs are not renewed by themselves.
- Browsers reach the development stack without encryption. A real server has HTTPS (ADR-048).
- Getting new signatures for ClamAV is shown by the log of each CI run, but no test fails without them, because that depends on a server of ClamAV.
- The limits were chosen without real traffic (part D).
- The list of parts of the website has what its image contains. Libraries that are built into its scripts are in `apps/web/pnpm-lock.yaml`.

## Known limits of part B
- The limits for alerts were chosen without real traffic.
- A dead server or database is only noticed by a watcher outside, which the owner must set up.
- Emails are the only way: no text messages, no choice for single operators.
- Prometheus and Grafana are not part of the images that CI scans. Whoever uses them must update them regularly.
- The charts have no numbers of PostgreSQL, Solr, Keycloak and OpenCloud themselves, only how they answer to the DMS.

## Known limits of part A
- Nothing starts the backups in development. In production systemd does it (ADR-048).
- One organization alone cannot be restored over the running one.
- The program was tested with a small S3 server, not with a real provider and not with large amounts (`docs/LOAD.md`).

## Criteria for part D
| Criterion | Evidence |
|---|---|
| With 100 organizations, 1 million documents and 300 people at once, 95 of 100 pages take less than 1 second and none fails | `make load`, `docs/LOAD.md` |
| The faster lists show exactly what the rules allow | `TestAccessAgreesWithTheRules`, `TestLists`, `TestShares`, `TestWhatMustNotBeDestroyed` |
| An error does not count as a fast page | `TestWhatCountsAsAPage` |
| An update keeps documents, versions, trash, sessions and files on their way | `scripts/upgrade.py dms`, in CI |
| The previous version works with the new database, and nothing from in between is lost | `scripts/upgrade.py dms`, in CI |
| The same for OpenCloud, for one organization alone | `scripts/upgrade.py opencloud`, in CI |

Not tested: 100 OpenClouds at once, backups of a million documents, days under load.

## Criteria for part E
| Criterion | Evidence |
|---|---|
| A server can be set up with nothing but the guide, a tag and the images from a registry | `scripts/production-test.py`, in CI |
| One certificate for all names comes and is renewed by itself; a wrong one changes nothing; before it ends operators are told | the same, `TestCertificatesEnd` |
| Browsers use only HTTPS; cookies are never sent without it | the same |
| Emails go through a mail server with a login and a certificate of the company | the same |
| Nobody can pretend to come from another address | the same |
| Backups and other repeated work run by themselves, also after a reboot | the same |
| An update and the way back keep everything and need one command | the same |
| A lost server is restored with its certificate | the same |
| Development commands and tests cannot destroy a real server | the same |
| What is not right on a server is found | the same: `scripts/production.sh check` |
| A version is only made if CI is green | `.github/workflows/release.yml`, not used yet |

Not tested: a real domain, provider for DNS, mail and S3, and the workflow for versions, because they need accounts of the owner.
