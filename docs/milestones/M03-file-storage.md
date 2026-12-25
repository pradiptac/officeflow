# M3: Storing files through OpenCloud

| Acceptance criterion | State | Evidence |
|---|---|---|
| The DMS can upload, retrieve and version-reference files | Partly | The adapter stores, reads and removes files by permanent ID: `make contract`. The way for users is part B |
| Tenant isolation tests pass at both layers | Partly | OpenCloud: `TestContractTenantsAreSeparate`; S3 keys: `make smoke`; database: every table. Upload endpoints: part B |
| Failure recovery demonstrated | Open | part B |
| No direct writes to the storage of OpenCloud | Done | The DMS uses only `/graph` and `/dav`, in one package: `internal/opencloud` |

## Parts
| Part | Content | State |
|---|---|---|
| A | One OpenCloud, bucket and S3 key per tenant; `tenantctl connect`; adapter; contract tests | Done, ADR-016 |
| B | Upload, malware scan, worker, checksum, registration, download, recovery | Next, ADR-017 |
| C | Reconciliation, quota, size limits, page for storage | After B |

## Deliberately not in M3
| Item | Where it belongs |
|---|---|
| Storage chosen by department, document type or classification | M4 and M5, when documents and policies exist |
| `posix` storage of OpenCloud | not planned; our image supports S3 only |
| Large files in resumable pieces | later, when somebody needs it |
| Google Drive and MEGA | separate feasibility study |
