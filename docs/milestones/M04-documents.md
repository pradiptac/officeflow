# M4: Document registry and file explorer

| Acceptance criterion | State | Evidence |
|---|---|---|
| The full journey from upload to registration to retrieval works | API done; pages in part B | `make smoke`, `TestRegister`, `TestTheWorkerFinishesTheRequest` |
| Numbering concurrency tests pass | Done | `TestNumbersWithManyDocumentsAtOnce`: two tenants with the same pattern, no gap, no duplicate |
| Permission checks cover every operation | Done for the API so far | `TestWhoMayDoWhat`, `TestAccessAgreesWithTheRules`, `TestNobodyReachesDocumentsOfOtherTenants` |

## Parts
| Part | Content | State |
|---|---|---|
| A | Registry, numbers, versions, access rules, trash; API only | Done, ADR-019 |
| B | Pages: upload, My documents, departments, one document with versions, preview, trash, number settings | Next |
| C | Sharing inside the organization, "Shared with me" | Open |

## Limits of part A
- There are no pages yet, only the API.
- A stored file for which nobody asks for a document stays and counts for the quota. The
  website always asks before it sends the content.
- To upload a new version one needs `documents.create` or `documents.edit` somewhere; being
  the owner is not enough.
- The search in lists looks at title and number only. Content, tags and fields come with M7.
