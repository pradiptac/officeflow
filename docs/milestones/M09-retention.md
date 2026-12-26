# M9: Retention, archive and legal hold

| Acceptance criterion | State | Evidence |
|---|---|---|
| A legal hold blocks destruction | Done | `TestLegalHolds`, `TestWhatMustNotBeDestroyed`, `TestHoldAgainstDestruction`, `make smoke` |
| The end of a period never deletes silently | Done: it only sends a message | ADR-032, ADR-033, `TestReminders` |
| All sensitive changes of the lifecycle are auditable | Done | `TestRetentionRules`, `TestArchive`, `TestLegalHolds`, `TestDestroyedDocumentsLeaveOnlyTheCertificate` |

## Parts
| Part | Content | State |
|---|---|---|
| A | Retention rules, archive, legal holds (ADR-032) | Done |
| B | Reminders before a period ends; destruction with request, approval by a second person and certificate; emptying the trash (ADR-033) | Done |
| C | Searching and exporting the audit log (ADR-034) | Done |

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

## Criteria for part B
| Criterion | Evidence |
|---|---|
| Nothing is destroyed without a second person, also not with changed requests to the API or the database | `TestWhoMayDestroy`, `TestTheDatabaseGuardsDestruction`, `make smoke` |
| Nothing of a destroyed document is left in the database, the search or the file storage, except the certificate and the audit log | `TestDestroyedDocumentsLeaveOnlyTheCertificate`, `TestContractTrashAndPurge`, `make smoke` |
| Whatever is decided at the last moment counts: a hold, a restored document, stopping the request | `TestHoldAgainstDestruction`, `TestStoppingAgainstDestruction`, `make e2e` |
| The certificate is not complete before OpenCloud has confirmed that every file is gone | `TestDestructionDuringFailures`, `make smoke` |
| The API cannot destroy files | `TestContractDailyAccountHasFewRights` |
| Requests of other tenants cannot be reached | `TestDestructionOfOthersIsOutOfReach`, `make smoke` |
| Reminders come once for each end of a period, to the right people | `TestReminders` |

## Criteria for part C
| Criterion | Evidence |
|---|---|
| Only people with `audit.view` for the whole tenant see the log | `TestWhoSeesTheAuditLog`, `make smoke` |
| Nobody learns a title, a legal hold or a reason from the log that they may not know | `TestWhoSeesTheAuditLog`, `TestExportOfTheAuditLog` |
| Entries are found by time, person, action and document, also after the document was destroyed; pages miss nothing | `TestLookingThroughTheAuditLog`, `make smoke`, `make e2e` |
| An export is complete or fails, is written into the log, and runs no formulas in a spreadsheet | `TestExportOfTheAuditLog`, `make e2e` |
| Every action that is written can be looked for and has words on the page | every database test, `TestActionsMatchOpenAPI`, `audit.test.ts` |
| The log of other tenants cannot be reached | `TestAuditLogOfOthersIsOutOfReach`, `make smoke` |

## Limits of part C
- There is no search for words in the details, and no total number of entries.
- Entries from before part C about deleted roles, groups, departments and tags do not say their names.
- See also the consequences of ADR-034.

## Limits of part B
- Documents are chosen from the lists "Period over" and "Trash", up to 200 for each request.
- The seven days, the 30 days in the trash and the 30 days of the reminder are fixed.
- The certificate is a page and an entry in the audit log, not yet a file.
- See also the consequences of ADR-033: backups, traces on disk, restoring.

## Limits of part A
- Documents go under a hold one by one, on their page. There is no way yet to put all results of a search under one.
- A single document cannot have its own last day; it needs a rule.
- Documents without a template and without a department get no rule by themselves.
- Lists can show the archive or finished periods, but the search has no filter for them.
- Merging or renaming tags also reaches archived and held documents.
- This is not storage that nobody can change (WORM).
