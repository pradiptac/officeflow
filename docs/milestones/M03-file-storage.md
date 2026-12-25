# M3: Storing files through OpenCloud

| Acceptance criterion | State | Evidence |
|---|---|---|
| The DMS can upload, retrieve and version-reference files | Done | `TestUploadAndDownload`, `make smoke`. The table `files` never changes and gives versions (M4) something to point to |
| Tenant isolation tests pass at both layers | Done | OpenCloud: `TestContractTenantsAreSeparate`; S3 keys: `make smoke`; database: every table, for the roles of API and worker; endpoints: `TestNobodyReachesFilesOfOthers` |
| Failure recovery demonstrated | Done | `TestNoFalseSuccess` and others in `internal/files`; `make smoke` with real failures. The daily check finds missing, changed and unknown files: `TestDailyCheck...` |
| No direct writes to the storage of OpenCloud | Done | The DMS uses only `/graph` and `/dav`, in one package: `internal/opencloud` |

## Parts
| Part | Content | State |
|---|---|---|
| A | One OpenCloud, bucket and S3 key per tenant; `tenantctl connect`; adapter; contract tests | Done, ADR-016 |
| B | Upload, malware scan, worker, checksum, registration, download, recovery | Done, ADR-017 |
| C | Reconciliation, quota, size limits, page for storage | Done, ADR-018 |

## How part B behaves
| Situation | Result |
|---|---|
| Upload interrupted, or the answer got lost | Send it again; there is still only one file |
| Scanner, OpenCloud or object storage down | The file waits. Tries after 5 seconds, then less often, at least every 10 minutes. After 7 days it has failed, and `tenantctl problems` shows it |
| Worker dies | Another one continues after at most one minute; after a normal stop at once |
| Malware | State `infected`, locked in staging for 30 days, then deleted; both in the audit log |
| Archive too deep or too large to unpack | State `failed`, reason `CANNOT_BE_CHECKED` |
| Content in OpenCloud was changed | The download breaks off before the end |

## How part C behaves
| Situation | Result |
|---|---|
| No space left | The upload is refused at its start with `QUOTA_EXCEEDED`; nothing is transferred |
| Many uploads at once | They start one after the other per tenant, so together they never exceed the quota |
| File missing, changed or unknown in OpenCloud | Reported once, in the audit log, on the storage page (not unknown files) and by `tenantctl problems` |
| OpenCloud down, refuses the login, or its space cannot be found | The check is incomplete, reports no file as missing and is repeated after an hour |
| Worker dies during a check | Another one starts the check again after at most one minute |

A list of 1500 files in one folder took 0.3 seconds in the development stack.

## Limits of M3
- There is no page for uploads yet. It comes with the document explorer in M4.
- ClamAV cannot look into archives with a password and reports them as clean. A rule for
  them belongs to the document policies (M5).
- The signatures are as old as the ClamAV image. Production must update them every day (M11).
- A part of a file (`Range`) is sent without checking the checksum of the whole file.
- Administrators see infected and damaged files on the website; there are no emails yet.
- What takes space is counted by the size of the files, not by what the object storage uses.

## Deliberately not in M3
| Item | Where it belongs |
|---|---|
| Storage chosen by department, document type or classification | M4 and M5, when documents and policies exist |
| `posix` storage of OpenCloud | not planned; our image supports S3 only |
| Large files in resumable pieces | later, when somebody needs it |
| Google Drive and MEGA | separate feasibility study |
