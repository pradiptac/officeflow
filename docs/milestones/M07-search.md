# M7: Search, OCR and processing

| Acceptance criterion | State | Evidence |
|---|---|---|
| Search by name, ID, metadata and tag works | Done | `TestSearch`, `TestSearchByFields`, `make smoke`, `make e2e` |
| Search by extracted text works | Done | `make e2e`, `TestTextOfVersions`, `TestRealReader` with real files, `make smoke` with a scanned page |
| Unauthorized results and snippets never leak | Done | `TestTheIndexNeverDecides`, `TestTextOfVersions`, `TestAccessAgreesWithTheRules` (index and database agree for random organizations), `make smoke` |
| Failed indexing can be retried | Done | `TestIndexDuringFailures`, `TestIndexRepairsItself`, `TestReadingDuringFailures`, `TestReread`; `make smoke` stops Solr and the reader, and empties the index |

## Parts
| Part | Content | State |
|---|---|---|
| A | Index in Solr, search API with permissions and filters, outbox, repair, writing the index again (ADR-026) | Done |
| B | Text from files, with text recognition (OCR) for scans, for every version, in a container without network access; choice of languages; snippets from the content (ADR-027) | Done |
| C | Search pages, and advanced filters that also compare the values of fields (`POST /api/v1/search/advanced`, ADR-028); a note on documents without searchable text; removing NATS | Done |

## Criteria for part B
| Criterion | Evidence |
|---|---|
| The text of PDF, Office, email and plain text files is found, and that of scanned pages | `TestRealReader` reads one real file of each kind; `make smoke` finds a scanned page |
| Each text belongs to one version of a document. A new version never shows the old text | `TestTextOfVersions`, `make smoke` while the reader is stopped |
| A hostile file can stop only its own processing. The program that reads files reaches no other service and no other file | `TestReadingDuringFailures`; `TestRealReader` with a file that unpacks to 200 MB and one that asks for a file of the container; `make smoke` tries to reach five other addresses from the reader |
| A file that cannot be read is listed for operators, can be repeated, and stays usable | `TestReread`, `TestProblems`, `make smoke` with a PDF that has a password |
| The languages for recognition are a setting of the tenant | `TestLanguagesOfTexts`, `make e2e`; `TestRealReader` uses each of the 50 languages |

By hand: a reading process was killed in the middle of a file. Only this file got an error, and the
next one was read after 1.5 seconds.

## Criteria for part C
| Criterion | Evidence |
|---|---|
| People find documents from every page, see why something was found, and can narrow it down | `make e2e` (`search.spec.ts`), `TestWhySomethingIsFound` |
| Number, amount and date fields can be searched from-to, choices by value | `TestSearchByFields` with borders, negative numbers, old versions of a template and other tenants; `make e2e`, `make smoke` |
| People see on a document that its text cannot be searched, and why | `TestReadingDuringFailures`, `make e2e`; `TestRolesOfAPIAndWorker` proves that the API cannot read the text itself |
| Without the index the page explains it and everything else works | `make smoke` stops Solr |
| Nothing needs NATS any more | `make smoke`, all health checks |

## Limits of part A
- A change can be found after one to two seconds, because the index is updated afterwards.
  Permissions count at once.
- The whole word or its beginning is found, not a part in the middle, and no other forms of a word.
- There is no total number of results. It would also count what others have.
- The trash cannot be searched.
- If more than 20,000 single documents are shared with somebody, the search finds the newest of
  them. Documents of whole departments do not count here.
- Values of fields that name a person, group, department or document are not found as words.

## Limits of part B
- Recognition takes one to two seconds for each scanned page, and two files are read at the same time. A
  large archive that is added at once can take days; new files come first.
- Bad scans and handwriting give wrong or no words. Straight printed text works well.
- Videos, archives and files above 200 MB are not read, and of a text only the first million characters.
- With 50 results that each have a million characters, a search takes about a second.

## Limits of part C
- The page offers the fields and options of the newest version of a template, and only of templates that are switched
  on. Older ones are found with words, or through the API.
- Fields of several templates cannot be compared in one search.
- No total number of results, no saved searches, and results cannot be exported.

Measured on a development machine with 30,000 documents, for part A: a search takes 0.03 to 0.3 seconds, also
for somebody with 30,000 single shares; writing the whole index takes 9 seconds.

Not planned for M7: a page where somebody corrects values that were read from a file
automatically. Values are not filled in automatically yet, so there is nothing to correct.
