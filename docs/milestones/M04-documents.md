# M4: Document registry and file explorer

| Acceptance criterion | State | Evidence |
|---|---|---|
| The full journey from upload to registration to retrieval works | Done | `make e2e` uploads, finds, shows, changes and restores documents in a browser; `make smoke`; `TestRegister`, `TestTheWorkerFinishesTheRequest` |
| Numbering concurrency tests pass | Done | `TestNumbersWithManyDocumentsAtOnce`: two tenants with the same pattern, no gap, no duplicate |
| Permission checks cover every operation | Done | `TestWhoMayDoWhat`, also for every kind of share; `TestShares`, `TestAccessAgreesWithTheRules`, `TestNobodyReachesDocumentsOfOtherTenants` |

## Parts
| Part | Content | State |
|---|---|---|
| A | Registry, numbers, versions, access rules, trash; API only | Done, ADR-019 |
| B | Pages: upload, My documents, departments, one document with versions, preview, trash, number settings | Done |
| C | Sharing inside the organization, "Shared with me", "Shared by me" | Done, ADR-020 |

## Preview
Only PNG, JPEG, GIF, WebP, PDF and plain text are shown inside a page. Everything that can
contain a program, such as HTML and SVG, can only be downloaded. The answer names a fixed type,
allows only pages of the same website around it, and runs nothing; images and text are also in
a sandbox. A PDF is shown by the viewer of the browser. Every look is in the audit log.

## Limits
- The PDF preview was checked by hand in Chrome. The automatic browser test has no PDF viewer
  and checks only that the file arrives. Firefox and Safari were not tested. Phones may only
  offer to open the file.
- Office files have no preview.
- Whoever can see a document can also download it. Limits on this and comments come with
  M8, which already has links for people outside the organization.
- Nobody gets an email when something is shared with them. That comes with notifications.
- There are no folders (ADR-019), no favourites and no action for several documents at once.
- An interrupted transfer starts again from the beginning. After closing the page while a file
  is being sent, the file has to be chosen again.
- Who closed the page early finds refused files on the start page for seven days. Emails about
  it come with notifications.
- A stored file for which nobody asks for a document stays and counts for the quota. The
  website always asks before it sends the content.
- The search in lists looks at title and number only. Content, tags and fields come with M7.
