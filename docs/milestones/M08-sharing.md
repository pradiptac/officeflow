# M8: Sharing, external links, comments and viewing

| Acceptance criterion | State | Evidence |
|---|---|---|
| Permission and expiry tests pass | Done for links; internal shares since M4 | `TestExternalLinks`, `TestWhenLinksStop`, `TestWhoMayMakeLinks`, `TestShares`, `TestReadingWithoutDownload`, `TestWhoMayDownload`, `TestWhoMayComment` |
| External access is auditable | Done | `TestExternalLinks`, `make e2e` (`links.spec.ts`) |
| An editor saves only a new, controlled version | Does not apply: no editor, by decision of the owner (2026-12-26) | |

## Parts
| Part | Content | State |
|---|---|---|
| A | Links for people outside: password or code by email, last day, limit, revocation, log of visits, settings (ADR-029) | Done |
| B | Viewing without download, for shares and links: the server turns pages into pictures with a watermark (ADR-030) | Done |
| C | Comments on documents, and who may write them (ADR-031) | Done |
| D | Editing Office files in the browser, optional: the owner decides whether it is wanted | Left out for now by decision of the owner (2026-12-26) |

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
- Whoever can download a file has it. Links only for reading came with part B.
- A link is for one document, not for a folder or several documents.
- The DMS does not send the link, and tells nobody when it is opened.
- After ten wrong passwords the link is closed for everybody for up to 15 minutes, except for those who have it open.
- Codes and visits have limits for each link, not for each sender. General request limits come with M11.
- IP addresses are not stored.
- Codes need a mail server; the worker sends them within a few seconds.

## Criteria for part B
| Criterion | Evidence |
|---|---|
| Who may only read never gets the file, also not an old version or the preview | `TestReadingWithoutDownload`, `TestLinksForReading`, `make smoke`, `make e2e` |
| Any other way to the document that gives a download still gives it; a denial wins | `TestWhoMayDownload` |
| Every page carries the name of the person who reads it, and nobody keeps it on the way | `TestMark`, `TestPagesForAnEmailAddress`, `make smoke` |
| Reading ends at once when a share or link ends; other tenants get nothing | `TestReadingWithoutDownload`, `TestLinksForReading`, `make smoke` |
| Hostile, broken and huge files do not stop the worker or harm it | `internal/pages/render` |
| Drawing goes on after a crash, a full or a lost storage | `TestDrawingPages` |
| Pictures that nobody uses are removed | `TestUnusedPagesAreRemoved` |
| Reading is in the audit log | `TestReadingWithoutDownload`, `TestLinksForReading` |

## Limits of part B
- A photo or a picture of the screen is always possible. The name on it is a deterrent, not a lock.
- Office files, TIFF and text files cannot be read without a download. Making a PDF first helps.
- The search shows lines from the text of a document also to people who may only read it.
- The pictures cannot be read by a screen reader, and nobody can search or copy text in them.
- The first look at a file takes some seconds. Very large pages are drawn less sharply.
- If one page cannot be drawn, the pages after it are not shown either.
- Letters outside Latin, Greek and Cyrillic appear as "?" in the name on the page. Email addresses rarely have them.
- The pictures do not count for the quota.

## Criteria for part C
| Criterion | Evidence |
|---|---|
| Whoever sees a document reads its comments, and nobody else does; nothing crosses tenants | `TestWhoMayComment`, `TestCommentsOfOthersAreOutOfReach`, `make smoke` |
| A share can leave out writing; any other way to the document still gives it; a denial wins | `TestWhoMayComment`, `TestAccessAgreesWithTheRules`, `make e2e` |
| Only authors and people who manage the document remove a comment, and then its text is gone | `TestComments`, `make smoke` |
| Owner and earlier writers get one message until they have read it, also when many write at once | `TestMessagesAboutComments`, `TestCommentsAtTheSameTime`, `make e2e` |
| No text of a comment in emails or in the audit log | `TestMessagesAboutComments`, `TestComments` |

## Limits of part C
- No answers to a single comment, no marks on a place in the page, no mentions of people and no changes to a comment.
- The search does not look into comments.
- People with a role that shows them documents can always write; only shares leave it out.
- At most 50 people get a message about one comment: the owner and those who have written last.
- A removed text stays in backups until they expire.
