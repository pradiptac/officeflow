# M9: Retention, archive and legal hold

| Acceptance criterion | State | Evidence |
|---|---|---|
| A legal hold blocks destruction | Trash blocked; destruction comes with part B | `TestLegalHolds`, `TestHoldsAtTheSameTime`, `make smoke` |
| The end of a period never deletes silently | Done: nothing is deleted | ADR-032 |
| All sensitive changes of the lifecycle are auditable | Done for part A | `TestRetentionRules`, `TestArchive`, `TestLegalHolds` |

## Parts
| Part | Content | State |
|---|---|---|
| A | Retention rules, archive, legal holds (ADR-032) | Done |
| B | Reminders before a period ends; destruction with request, approval by a second person and certificate; emptying the trash | Next |
| C | Searching and exporting the audit log | |

## Criteria for part A
| Criterion | Evidence |
|---|---|
| Periods end on the right day, also in February, in other time zones and with a financial year | `TestHowPeriodsAreCounted` |
| A document gets the rule of its template, otherwise of the nearest department, and keeps it when it moves | `TestWhichRuleADocumentGets` |
| A change of a rule counts at once and is in the audit log | `TestRetentionRules` |
| Nobody changes an archived document, also not at the same moment as it is archived | `TestArchive`, `TestHoldsAtTheSameTime`, `make e2e` |
| A workflow archives a document only when it ends well, also through the worker | `TestWorkflowsArchive` |
| While one hold lasts, nothing of the document gets lost; name and reason stay with the people who look after holds | `TestLegalHolds`, `make smoke`, `make e2e` |
| Rules, holds and documents of other tenants cannot be reached | `TestKeepingOfOthersIsOutOfReach`, `TestOtherTenantIsOutOfReachInEveryTable`, `make smoke` |
| The database refuses to delete rules and holds, and the worker cannot see holds | `TestRolesOfAPIAndWorker` |

## Limits of part A
- Documents go under a hold one by one, on their page. There is no way yet to put all results of a search under one.
- A single document cannot have its own last day; it needs a rule.
- Documents without a template and without a department get no rule by themselves.
- Lists can show the archive or finished periods, but the search has no filter for them.
- Merging or renaming tags also reaches archived and held documents.
- This is not storage that nobody can change (WORM).
