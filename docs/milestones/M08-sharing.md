# M8: Sharing, external links, comments and viewing

| Acceptance criterion | State | Evidence |
|---|---|---|
| Permission and expiry tests pass | Done for links; internal shares since M4 | `TestExternalLinks`, `TestWhenLinksStop`, `TestWhoMayMakeLinks`, `TestShares` |
| External access is auditable | Done | `TestExternalLinks`, `make e2e` (`links.spec.ts`) |
| An editor saves only a new, controlled version | Open, part D (optional) | |

## Parts
| Part | Content | State |
|---|---|---|
| A | Links for people outside: password or code by email, last day, limit, revocation, log of visits, settings (ADR-029) | Done |
| B | Viewing without download, for shares and links: the server turns pages into pictures with a watermark | Next |
| C | Comments on documents, and the levels view, download and comment for shares | Planned |
| D | Editing Office files in the browser, optional: the owner decides whether it is wanted | Planned |

## Criteria for part A
| Criterion | Evidence |
|---|---|
| An expired or revoked link is denied at once, also during a visit | `TestWhenLinksStop`, `TestExternalLinks`, `make smoke`, `make e2e` |
| A link stops when its maker loses the right to it, and when the document is in the trash or becomes confidential | `TestWhenLinksStop` |
| Only people with the permission make links, and only to documents they manage; a denial wins; nothing crosses tenants | `TestWhoMayMakeLinks`, `make smoke` |
| Passwords and codes cannot be guessed, also not with many attempts at once | `TestPasswordsOfLinks`, `TestPasswords`, `TestCodesForVisitors` |
| Nobody learns who is on the list of a link, nor anything about the document before the password or code | `TestCodesForVisitors`, `TestPasswordsOfLinks` |
| The limit of visitors holds, also with many at once | `TestHowOftenAFileIsLoaded` |
| The secret of a link is in no database, log or address that is sent | `TestExternalLinks`, `make smoke`, `make e2e` |

## Limits of part A
- Whoever can look at a file has it. A link without download needs part B.
- A link is for one document, not for a folder or several documents.
- The DMS does not send the link, and tells nobody when it is opened.
- After ten wrong passwords the link is closed for everybody for up to 15 minutes, except for those who have it open.
- Codes and visits have limits for each link, not for each sender. General request limits come with M11.
- IP addresses are not stored.
- Codes need a mail server; the worker sends them within a few seconds.
