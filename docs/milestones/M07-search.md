# M7: Search, OCR and processing

| Acceptance criterion | State | Evidence |
|---|---|---|
| Search by name, ID, metadata and tag works | Done in the API | `TestSearch`, `make smoke`; pages follow in part C |
| Search by extracted text works | Part B | |
| Unauthorized results and snippets never leak | Done for part A | `TestTheIndexNeverDecides`, `TestAccessAgreesWithTheRules` (index and database agree for random organizations), `make smoke` |
| Failed indexing can be retried | Done for part A | `TestIndexDuringFailures`, `TestIndexRepairsItself`; `make smoke` stops Solr and empties the index |

## Parts
| Part | Content | State |
|---|---|---|
| A | Index in Solr, search API with permissions and filters, outbox, repair, writing the index again (ADR-026) | Done |
| B | Text from files, with text recognition (OCR) for scans, for every version, in a container without network access; choice of languages; snippets from the content | Next |
| C | Search pages, and advanced filters that also compare the values of fields (`POST /api/v1/search/advanced`) | Planned |

## Criteria for part B
- The text of PDF, Office, email and plain text files is found, and that of scanned pages.
- Each text belongs to one version of a document. A new version never shows the old text.
- A hostile file can stop only its own processing. The program that reads files reaches no
  other service and no other file.
- A file that cannot be read is listed for operators, can be repeated, and stays usable.
- The languages for recognition are a setting of the tenant.

## Criteria for part C
- People find documents from every page, see why something was found, and can narrow it down.
- Number, amount and date fields can be searched from–to, choices by value.
- `make e2e` tests this in a real browser.

## Limits of part A
- A change can be found after one to two seconds, because the index is updated afterwards.
  Permissions count at once.
- The whole word or its beginning is found, not a part in the middle, and no other forms of a word.
- There is no total number of results. It would also count what others have.
- The trash cannot be searched.
- If more than 20,000 single documents are shared with somebody, the search finds the newest of
  them. Documents of whole departments do not count here.
- Values of fields that name a person, group, department or document are not found as words.

Measured on a development machine with 30,000 documents: a search takes 0.03 to 0.3 seconds, also
for somebody with 30,000 single shares; writing the whole index takes 9 seconds.

Not planned for M7: a page where somebody corrects values that were read from a file
automatically. Values are not filled in automatically yet, so there is nothing to correct.
