# M11: Hardening and production release

| Acceptance criterion | State | Evidence |
|---|---|---|
| Agreed load targets are met | Part D | |
| Critical and high security issues are resolved | Parts C and E; the penetration test must be done by somebody outside | |
| Tested restore within the agreed time and loss | Restore done in part A; the goals must be confirmed by the owner | `make drill`, `docs/BACKUP.md` |
| The release checklist is signed off | Part E, by the owner | |

## Parts
| Part | Content | State |
|---|---|---|
| A | Backup and restore: encrypted, at another place, with a fixed lifetime; restore drill; runbook (ADR-038) | Done |
| B | Monitoring: numbers about load, queues, errors, storage; dashboards; emails to operators about problems | |
| C | Protection against misuse: limits for requests, audit log that shows changes, copy of it outside, list of parts for each release, changing passwords, daily virus signatures, encrypted connections between the services | |
| D | Load tests with many organizations and documents; changing versions and going back, also of OpenCloud | |
| E | Production setup: certificates, images from a registry, passwords in files, real S3 provider, checklist, last documents | |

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

## Known limits of part A
- Nothing starts the backups in development. In production cron does it (part E).
- One organization alone cannot be restored over the running one.
- The program was tested with a small S3 server, not with a real provider (part E) and not with large amounts (part D).
