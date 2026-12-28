# API

Everything the website can do goes through this API. This page says how it works and lists every request. The exact
form of every answer is in two files that other tools can read (OpenAPI 3.1):
`services/dms/api/openapi/openapi.yaml` and `services/dms/api/openapi/platform.yaml`.

**This page must always fit the program.** After a change of the API, change the OpenAPI file and run `make api-docs`.
Tests fail if a request is missing in the OpenAPI file or if this page is out of date. The text above the
list is written by hand: change it when one of its rules changes.

## Two APIs

| For | Address | In development |
|---|---|---|
| People of an organization, and visitors with a link | `https://SHORT-NAME.DOMAIN/api/v1` | `http://dev.localhost:8080/api/v1` |
| Operators of the platform | `https://platform.DOMAIN/api/v1` | `http://platform.localhost:8080/api/v1` |

The host name decides which organization is meant. No request names it, and nothing of another organization can be
reached. An unknown or suspended organization answers `404 TENANT_NOT_FOUND`. In this document and in the code, "tenant" means organization.

## Signing in

The browser opens `/auth/login`, the person signs in at Keycloak and comes back with a cookie: `__Host-dms_session`,
on http://localhost `dms_session`. It is sent with every request. A session ends after 12 hours, for operators after 8. Without a valid one the answer is `401 NOT_LOGGED_IN`.

There are no keys for other programs yet: the API can only be used by somebody who has signed in, and by visitors of a link.

Requests that change something are refused with `403 CROSS_ORIGIN` if a browser sends them from another website.

## Who may do what

The server checks every request, whatever the website shows. Rights come from roles, from being the manager or a member of a
department, from owning a document, from a share or from a task. A role that denies something always wins. The names of the
permissions, such as `documents.create`, are explained in `docs/FEATURES.md`.

What somebody may not see answers `404 NOT_FOUND`, the same as something that does not exist.

## Form of requests and answers

- Requests and answers are JSON; send `Content-Type: application/json`. Up to 1 MB, except files. Unknown fields are refused.
- IDs are UUIDs. Moments are RFC 3339 (`2026-12-31T09:30:00Z`), days are `2026-12-31`. Money and decimals are texts, such as `"12.50"`.
- Every answer has the header `X-Request-ID`. It helps to find the request in the logs.

**Lists** come in pages. `limit` is 1 to 200, normally 50. If there is more, `next_cursor` is not `null`: send it as `cursor`.

**Changes at the same time.** Many things have a `revision`. Send the one that you have loaded. If somebody has changed the
thing since, the answer is `409 CHANGED_MEANWHILE`: load it again.

## Errors

```json
{ "error": { "code": "QUOTA_EXCEEDED", "message": "Your organization does not have enough space for this file.", "request_id": "0198…" } }
```

Programs should look at `code`, which stays the same. `message` is for people and can change.

| Status | Meaning | Examples of codes |
|---|---|---|
| 400 | The request is wrong | `INVALID_REQUEST`, `SIZE_MISMATCH` |
| 401 | Not signed in, or the visit has ended | `NOT_LOGGED_IN`, `VISIT_ENDED` |
| 403 | Known, but not allowed | `FORBIDDEN`, `DOWNLOAD_NOT_ALLOWED`, `SAME_PERSON` |
| 404 | Does not exist, or must not be seen | `NOT_FOUND`, `LINK_NOT_USABLE` |
| 409 | Not possible in the present state | `CHANGED_MEANWHILE`, `IN_WORKFLOW`, `LEGAL_HOLD`, `ARCHIVED`, `NAME_TAKEN` |
| 413, 415 | File too large, or a wrong type | `FILE_TOO_LARGE`, `NO_PREVIEW`, `JSON_REQUIRED` |
| 429 | Too many requests or attempts | `TOO_MANY_REQUESTS`, `TOO_MANY_ATTEMPTS` |
| 500 | A mistake of ours; it is in the logs | `INTERNAL_ERROR` |
| 503 | A part does not work at the moment; try again later | `SEARCH_UNAVAILABLE`, `FILE_UNAVAILABLE`, `IDENTITY_UNAVAILABLE` |

**Limits.** Per minute: 1,200 requests for one session, 12,000 for all people of an organization, 600 for an address without a valid
session. Operators can change these numbers. Above them the answer is `429 TOO_MANY_REQUESTS` with the seconds to wait in `Retry-After`.

## Example: adding a document

1. Announce the file. The `Idempotency-Key` is a new text for every file, best a random one; the same key again returns the same upload.

   ```http
   POST /api/v1/uploads
   Idempotency-Key: contract-upload-1
   Content-Type: application/json

   { "name": "contract.pdf", "size": 48213 }
   ```

2. Send the content with the `id` from the answer: `PUT /api/v1/uploads/ID/content`, with exactly the announced size.
3. Say what it shall become. This can be sent at any time after the first step.

   ```http
   POST /api/v1/documents
   Content-Type: application/json

   { "upload_id": "ID", "title": "Contract with Example Ltd", "classification": "confidential" }
   ```

The file is checked for malware before anybody can open it. Until then the third step answers 202 with `"document": null`; the
document appears by itself. `GET /api/v1/uploads/ID` says how far it is: `waiting`, `checking`, `stored`, `infected`, `failed` or `expired`.

## About the lists below

All paths begin with `/api/v1`. "Send" names the fields of the request; those in brackets can be left out. If nothing else
is said, a request needs somebody who is signed in, and it gives and changes only what this person may see and change.

## Inside the servers only

Every program also answers `/healthz`, `/readyz` and `/metrics` on a port that cannot be reached from outside; see `docs/MONITORING.md`.

<!-- Everything below is written by: make api-docs -->

## For the people of an organization and their visitors

### Signing in and state

| Request | What it does | Good to know |
|---|---|---|
| `GET /system/status` | Overall state of the system | Without a login. Public. Answers 200 in every state, so the frontend can explain it. |
| `GET /auth/login` | Send the browser to the login page of the tenant | Without a login. In the address: `return_to`. |
| `GET /auth/callback` | Return address for Keycloak, not for direct use | Without a login. In the address: `state`, `code`. |
| `POST /auth/logout` | End the session here and in Keycloak | Without a login. Works without a session too. |
| `GET /me` | The logged-in user and the tenant |  |

### Files and storage

| Request | What it does | Good to know |
|---|---|---|
| `GET /uploads` | Own uploads of the last seven days that did not become a file, or not yet |  |
| `POST /uploads` | Announce a file | Needs documents.create, for the whole tenant or any department, or a document that the user may edit. Then send the content. The size counts for the quota at once (409 QUOTA_EXCEEDED). If the answer gets lost, repeat the request with the same Idempotency-Key: it returns the same upload. An upload without content ends after 24 hours. Header: `Idempotency-Key`. Send: `name`, `size`. |
| `GET /uploads/{id}` | How far one's own upload is |  |
| `PUT /uploads/{id}/content` | Send the content of one's own upload | Content-Length must be the announced size. After an interruption send everything again. The first complete content counts, later ones are ignored. A worker then checks and stores the file; ask for the upload to see the result. Send: the file. |
| `GET /storage` | Used space, the last check and files with problems | Needs storage.view for the whole tenant. The lists hold the newest 50 entries. |

### Documents

| Request | What it does | Good to know |
|---|---|---|
| `GET /documents` | Documents that the user may see, newest first | In the address: `limit`, `cursor`, `owner`, `shared`, `department`, `folder`, `q`, `template`, `tag`, `trash`, `archive`, `retention`, `destruction`, `retention_policy`, `hold`. |
| `POST /documents` | Make a document of an upload | Needs documents.create for the department, or anywhere if there is none. Can be sent as soon as the upload exists. If the file is still being checked, the request is kept (202) and the document appears when the file is stored; sending it again until then replaces it. Afterwards the same upload always returns the same document (200). Send: `upload_id`, [`title`], [`description`], [`classification`], [`department_id`], [`folder_id`], [`owner_id`], [`template_id`], [`fields`], [`tags`]. |
| `POST /documents/move` | Put documents into a folder or take them out | Within a department, or among one's own folders, this needs documents.edit. It changes only where a document is found, so it is possible at any time. A folder of another department also moves the document to that department: this needs documents.manage and, there, documents.create, and it is refused with IN_WORKFLOW during a workflow. Only documents that the user owns can go to the user's own folders (NOT_YOURS); they then have no department. What cannot be moved is listed in refused, and the others are moved. Send: `document_ids`, `folder_id`. |
| `GET /folders` | All folders of a department, or one's own | Folders sort documents and never decide who sees them. The folders of a department are visible to everybody who can see all its internal documents; for others the list is empty. In the address: `department`. |
| `POST /folders` | Make a folder | Needs documents.manage for the department; for own folders nothing. Up to 10 can be inside each other (FOLDERS_TOO_DEEP), and up to 1,000 in one department or of one person (TOO_MANY_FOLDERS). NAME_TAKEN if there is one with this name at this place. Send: `name`, [`department_id`], [`parent_id`]. |
| `PATCH /folders/{id}` | Rename a folder or put it inside another one | Needs documents.manage for the department. A folder stays in its department. Errors include NAME_TAKEN, FOLDER_CIRCLE and FOLDERS_TOO_DEEP. Send: [`name`], [`parent_id`]. |
| `DELETE /folders/{id}` | Delete an empty folder | Needs documents.manage for the department. FOLDER_NOT_EMPTY if it has folders or documents, also documents that the user cannot see. Documents in the trash do not count; restored, they are in no folder. |
| `GET /documents/{id}` | One document |  |
| `PATCH /documents/{id}` | Change details | Title, description, template, fields and tags need documents.edit, the rest documents.manage, and another department also documents.create there. The number never changes. 409 LEGAL_HOLD and 409 ARCHIVED for everything that needs documents.edit; the rest still works then. Send: `revision`, [`title`], [`description`], [`classification`], [`department_id`], [`owner_id`], [`template_id`], [`fields`], [`tags`]. |
| `DELETE /documents/{id}` | Put a document into the trash | Needs documents.manage. Nothing is destroyed. 409 LEGAL_HOLD under a legal hold, and 409 ARCHIVED in the archive. |
| `POST /documents/{id}/restore` | Take a document out of the trash | Needs documents.manage. |
| `GET /documents/{id}/content` | Load the current version | Supports Range and If-None-Match. If the stored content does not have the registered checksum, the transfer breaks off before the end. |
| `GET /documents/{id}/versions` | All versions, newest first |  |
| `POST /documents/{id}/versions` | Make a new version of an upload | Needs documents.edit. Works like `POST /documents`. Send: `upload_id`, [`comment`]. |
| `GET /documents/{id}/versions/{number}/content` | Load any version |  |
| `GET /documents/{id}/versions/{number}/preview` | Show a version inside a page | Only for images, PDF and plain text; everything else is 415 NO_PREVIEW. Always the whole file. |
| `GET /documents/{id}/versions/{number}/pages` | How many pages of a version can be shown as pictures | For people who may see the document, also without can_download. The first request has the pages drawn; ask again until the state is not waiting any more. Only for PDF, PNG, JPEG, GIF and WebP; everything else is 415 NO_PAGES. |
| `GET /documents/{id}/versions/{number}/pages/{page}` | One page as a picture | The email address of the user and the time are a part of the picture. 409 PAGE_NOT_READY if it is not drawn yet. Reading on within an hour makes no new entry in the audit log. |
| `GET /document-settings` | How documents are numbered | Needs settings.manage. |
| `PUT /document-settings` | Change how future documents are numbered | Needs settings.manage. Existing numbers stay. Send: `company_code`, `number_format`, `time_zone`, `financial_year_start`, `text_languages`. |

### Archive, retention rules and legal holds

| Request | What it does | Good to know |
|---|---|---|
| `PUT /departments/{id}/retention-policy` | Choose the retention rule for new documents of a department | Needs retention.manage for the department. It also counts for the departments below that have none, and only if the template of a document has none. Documents that are there already keep what they have. Send: `policy_id`. |
| `POST /documents/{id}/archive` | Put a document into the archive | Needs documents.manage, and no unfinished workflow or upload. From then on only owner, department, classification and sharing change. Everybody who could see it still can. A workflow can do the same when it has ended well. |
| `DELETE /documents/{id}/archive` | Take a document out of the archive | Needs retention.manage for its department. A period that began with archiving begins again next time. |
| `PUT /documents/{id}/retention-policy` | Choose the retention rule of a document | Needs retention.manage for its department. Also for archived documents and those in the trash. Send: `policy_id`. |
| `GET /documents/{id}/legal-holds` | The legal holds that a document belongs to | Needs legal_holds.manage for the whole tenant. Without those that were released. |
| `POST /documents/{id}/legal-holds` | Put a document under a legal hold | Needs legal_holds.manage for the whole tenant. Until the last hold ends, the document cannot go into the trash, its details do not change, and no comment is removed. New versions and comments can be added. Send: `hold_id`. |
| `DELETE /documents/{id}/legal-holds/{hold}` | Take a document out of a legal hold | Needs legal_holds.manage for the whole tenant. The hold goes on for its other documents. |
| `GET /retention-policies` | Rules that say how long documents are kept | For everybody. The end of a period never destroys a document by itself. In the address: `all`. |
| `POST /retention-policies` | Add a retention rule | Needs retention.manage for the whole tenant. Send: `name`, [`description`], `period`. |
| `GET /retention-policies/{id}` | One retention rule |  |
| `PATCH /retention-policies/{id}` | Change a retention rule | Needs retention.manage for the whole tenant. It counts at once for all documents that have the rule. A rule cannot be deleted, only switched off. Send: `revision`, [`name`], [`description`], [`period`], [`active`]. |
| `POST /retention-policies/{id}/documents` | Give a rule to documents that have none | Needs retention.manage for the whole tenant. It reaches all documents, also those that the user cannot see and those in the trash. Send: [`department_id`], [`template_id`]. |
| `GET /legal-holds` | Legal holds, the newest first | Needs legal_holds.manage for the whole tenant, like everything about them. In the address: `released`, `limit`, `cursor`. |
| `POST /legal-holds` | Begin a legal hold | It has no documents yet. Neither name nor reason can be changed. Send: `name`, `reason`. |
| `GET /legal-holds/{id}` | One legal hold |  |
| `POST /legal-holds/{id}/release` | Release a legal hold for all its documents | It cannot be undone. Documents that belong to another hold stay protected. Send: `reason`. |

### Destroying documents

| Request | What it does | Good to know |
|---|---|---|
| `GET /destruction-requests` | Requests to destroy documents, the newest first | This and everything else about destruction needs documents.destroy for the whole tenant. In the address: `show`, `limit`, `cursor`. |
| `POST /destruction-requests` | Ask for the destruction of documents | Another person must approve it. 409 NOT_DESTROYABLE: for one of the documents the retention period is not over, or it has no retention rule and was not in the trash for 30 days, or a legal hold, a running workflow or a version on its way protects it. 409 ALREADY_REQUESTED: one is part of another request. GET /documents?destruction=possible lists the documents that can be named. Send: `document_ids`, `reason`. |
| `GET /destruction-requests/{id}` | A request with its documents, and the certificate of those that are destroyed |  |
| `POST /destruction-requests/{id}/approve` | Approve the destruction | The documents are destroyed 7 days later, if nothing speaks against it then. What must stay already now is taken out of the request; 409 NOTHING_TO_DESTROY if that is everything. 403 SAME_PERSON: whoever has asked cannot approve. 403 NOT_VISIBLE: the user does not have access to all documents. |
| `POST /destruction-requests/{id}/reject` | Reject the request | Send: `reason`. |
| `POST /destruction-requests/{id}/cancel` | Withdraw a request, or stop an approved one | It reaches all documents whose destruction has not begun. Send: `reason`. |

### Sharing and comments

| Request | What it does | Good to know |
|---|---|---|
| `GET /documents/{id}/shares` | With whom a document is shared | Only for people who may manage the document. Shares that have ended are left out. |
| `POST /documents/{id}/shares` | Share a document with a person, a group or a department | Only for people who may manage the document. Whoever it is shared with can see it, also if it is confidential, unless a role denies it. Without can_download they see only its pages as pictures, unless they can reach the document in another way. Sharing again with the same person, group or department replaces the earlier share. A department means its own members, not those of departments below it. Whoever could not reach the document by a share before gets a message, and some minutes later an email if they want it and are no more than 200. Send: [`user_id`], [`group_id`], [`department_id`], [`can_download`], [`can_comment`], [`can_edit`], [`expires_at`]. |
| `DELETE /documents/{id}/shares/{share}` | Stop sharing | Only for people who may manage the document. It counts at once. |
| `GET /documents/{id}/comments` | What people wrote about a document, the newest first | For everybody who can see the document, also in the trash. Comments about all versions are together. Of removed ones only the text is missing. Visitors of external links never see them. In the address: `limit`, `cursor`. |
| `POST /documents/{id}/comments` | Write a comment | Needs can_comment, also while a workflow is running. The owner and those who have written before get a message, if they can see the document. A comment cannot be changed. Send: `text`, [`version`]. |
| `DELETE /documents/{id}/comments/{comment}` | Remove a comment | For its author and people who may manage the document. The text is deleted for good. Who wrote it, who removed it and when stays visible. |

### Links for people outside

| Request | What it does | Good to know |
|---|---|---|
| `GET /documents/{id}/external-links` | Links for people outside | Only for people who may manage the document. The newest 200, also those that do not work any more. |
| `POST /documents/{id}/external-links` | Make a link with which people without an account can load the document | Needs documents.share_outside for the department of the document, and only for people who may manage the document. The link works only as long as the person who made it could make it again. The address is in this answer and nowhere else: only a hash of its secret is stored. The secret stands after "#", so browsers never send it. Send: [`name`], [`newest`], [`password`], [`emails`], `expires_at`, [`can_download`], [`max_loads`]. |
| `DELETE /documents/{id}/external-links/{link}` | Revoke a link | Only for people who may manage the document. It counts at once, also for visitors who have it open. |
| `GET /documents/{id}/external-links/{link}/visits` | Who opened a link, the newest first | Only for people who may manage the document. In the address: `limit`, `cursor`. |
| `POST /external-links/open` | Open a link, for people without an account | Without a login. With a token only, the answer says whether a password or a code is needed, and nothing about the document. A link that does not work is 404 LINK_NOT_USABLE, whatever the reason. Otherwise: 403 WRONG_PASSWORD, 403 WRONG_CODE and 429 TOO_MANY_ATTEMPTS, which comes after 10 wrong passwords in 15 minutes. A code allows 5 attempts. Send: `token`, [`password`], [`challenge`], [`code`]. |
| `POST /external-links/codes` | Send a code to an email address | Without a login. The answer is the same whether the address is on the list of the link or not. The code works once and for 10 minutes. 5 codes for one address and 100 for one link in an hour. Send: `token`, `email`. |
| `GET /external-links/visits/{visit}` | The document of a visit | For visitors with the cookie of their visit. Needs the cookie of the visit; otherwise 401 VISIT_ENDED. |
| `GET /external-links/visits/{visit}/content` | Download the file of a visit | For visitors with the cookie of their visit. The first download, preview or page of a visit counts for max_loads. 403 DOWNLOAD_NOT_ALLOWED if the link is only for reading. |
| `GET /external-links/visits/{visit}/preview` | Show the file of a visit inside a page | For visitors with the cookie of their visit. Like `GET /documents/{id}/versions/{number}/preview`. |
| `GET /external-links/visits/{visit}/pages` | How many pages of the file of a visit can be shown | For visitors with the cookie of their visit. Like `GET /documents/{id}/versions/{number}/pages`. |
| `GET /external-links/visits/{visit}/pages/{page}` | One page of the file of a visit as a picture | For visitors with the cookie of their visit. Like `GET /documents/{id}/versions/{number}/pages/{page}`, with the confirmed email address of the visitor, or otherwise the code of the visit. |
| `GET /external-link-settings` | What links for people outside may do | Needs settings.manage. |
| `PUT /external-link-settings` | Change what links for people outside may do | Needs settings.manage. Switching links off stops all of them at once; the other two count for new links. Send: `enabled`, `max_days`, `protected`. |

### Search

| Request | What it does | Good to know |
|---|---|---|
| `GET /search` | Search documents | Finds documents with all words in their number, title, description, fields, tags, file name, template, department, owner or in the file of the current version, including scanned pages. The beginning of a word is enough. Words in quotes must stand next to each other; a minus before a word excludes it. Without words the filters alone decide. Only documents that the user may see at this moment are returned, and none from the trash. A change can be found after a few seconds. There is no total, because it would also count what others have. 503 SEARCH_UNAVAILABLE: everything else keeps working. In the address: `limit`, `cursor`, `q`, `owner`, `department`, `folder`, `template`, `tag`, `classification`, `kind`, `workflow`, `created_from`, `created_before`, `sort`. |
| `POST /search/advanced` | Search documents and compare their fields | Like GET /search, but the request is in the body and can also compare the fields of one template. Everything is optional, and an empty value is like none. A document must meet all conditions. A field can also be from an older version of the template. In the address: `limit`, `cursor`. Send: [`q`], [`owner`], [`department`], [`folder`], [`template`], [`tag`], [`classification`], [`kind`], [`workflow`], [`created_from`], [`created_before`], [`sort`], [`fields`]. |

### Templates for documents

| Request | What it does | Good to know |
|---|---|---|
| `GET /document-templates` | Templates for new documents | In the address: `all`. |
| `POST /document-templates` | Create a template with an empty draft | Needs templates.manage. Nobody else sees it before it is published. Send: `name`, [`code`]. |
| `GET /document-templates/{id}` | One template |  |
| `PATCH /document-templates/{id}` | Change a template or its draft | Needs templates.manage. A draft has no effect before it is published. Send: `revision`, [`name`], [`code`], [`active`], [`draft`]. |
| `DELETE /document-templates/{id}` | Delete a template that was never published | Needs templates.manage. |
| `POST /document-templates/{id}/publish` | Make a new version of the draft | Needs templates.manage. New documents use it; existing ones keep their version. Send: `revision`. |
| `GET /document-templates/{id}/versions/{number}` | A published version, which never changes |  |

### Tags

| Request | What it does | Good to know |
|---|---|---|
| `GET /tags` | Tags by name | In the address: `limit`, `cursor`, `q`. |
| `POST /tags` | Create a tag | Needs tags.manage for the department, or for the whole tenant if there is none. Send: `name`, [`synonyms`], [`department_id`], [`restricted`]. |
| `GET /tags/suggestions` | Up to 10 tags that the user can add to a document | In the address: `q`, `text`, `department`, `template`. |
| `GET /tags/{id}` | One tag |  |
| `PATCH /tags/{id}` | Change a tag | Needs tags.manage for it. Documents keep the tag. Send: [`name`], [`synonyms`], [`restricted`], [`active`]. |
| `DELETE /tags/{id}` | Delete a tag that no document has | Needs tags.manage for it. |
| `POST /tags/{id}/merge` | Turn a tag into another one | Needs tags.manage for both. Its documents get the other tag, and its names become synonyms of the other one. This cannot be undone. Send: `into`. |

### Workflows and tasks

| Request | What it does | Good to know |
|---|---|---|
| `GET /workflow-templates` | Workflows that can be started | In the address: `all`. |
| `POST /workflow-templates` | Create a workflow with an empty draft | Needs workflows.manage for the whole tenant. Send: `name`. |
| `GET /workflow-templates/{id}` | One workflow |  |
| `PATCH /workflow-templates/{id}` | Change a workflow or its draft | Needs workflows.manage. Running ones and those that begin before the next publication are not affected by the draft. Send: `revision`, [`name`], [`active`], [`draft`]. |
| `DELETE /workflow-templates/{id}` | Delete a workflow that was never published | Needs workflows.manage. |
| `POST /workflow-templates/{id}/publish` | Make a new version of the draft | Needs workflows.manage. Running ones keep the version they began with. Send: `revision`. |
| `GET /workflow-templates/{id}/versions/{number}` | A published version, which never changes |  |
| `GET /documents/{id}/workflows` | What has happened with a document, the newest first |  |
| `POST /documents/{id}/workflows` | Start a workflow | Needs documents.edit. A document has one at a time; otherwise 409 IN_WORKFLOW. While it runs nobody can change the document, except its tags and shares. Send: `workflow_id`. |
| `GET /workflow-instances` | What people with workflows.manage look after, the newest first | Contains the titles of documents that they may not open. In the address: `show`, `limit`, `cursor`. |
| `GET /workflow-instances/{id}` | One workflow with its whole history | For everybody who sees the document, and for people with workflows.manage for its department. |
| `POST /workflow-instances/{id}/cancel` | End a workflow without a result | Needs documents.manage or workflows.manage for the document. The owner may do it too. Send: `reason`. |
| `POST /workflow-instances/{id}/steps/{step}/people` | Give one more person a part in an active step | Needs workflows.manage. Mostly because nobody was found for it. Send: `user_id`. |
| `GET /workflow-tasks` | Tasks of the logged-in user | open: the oldest first. done: the newest first. In the address: `show`, `document`, `limit`, `cursor`. |
| `POST /workflow-tasks/{id}/approve` | Approve | Sending the same answer again changes nothing. Another one gives 409 TASK_CLOSED. Before the turn of this person it is 409 NOT_YOUR_TURN. Send: [`comment`]. |
| `POST /workflow-tasks/{id}/reject` | Reject, which ends the workflow if the step ends with it | Only if the step allows it. Needs a comment. Send: `comment`. |
| `POST /workflow-tasks/{id}/return` | Send back to the author or to an earlier step | Only if the step allows it. Needs a comment. Send: `comment`. |
| `POST /workflow-tasks/{id}/complete` | Finish a review or a correction | After a correction all steps begin again with the current version. Send: [`comment`]. |
| `POST /workflow-tasks/{id}/reassign` | Give a task to somebody else | For the person who has it, and with workflows.manage for all. Send: `user_id`, [`comment`]. |
| `GET /users/{id}/absence` | Who gets new tasks while somebody is away | For oneself, and with workflows.manage for everybody. |
| `PUT /users/{id}/absence` | Name a deputy | Tasks that are already there stay. Reassign them if needed. Send: `deputy_id`, `first_day`, `last_day`. |
| `DELETE /users/{id}/absence` | Come back early |  |

### Messages

| Request | What it does | Good to know |
|---|---|---|
| `GET /notifications` | My messages, the newest first | About tasks, workflows, comments, shared documents, retention periods and destruction. Everybody only gets their own. In the address: `show`, `document`, `limit`, `cursor`. |
| `GET /notifications/count` | How many messages are unread and still matter |  |
| `POST /notifications/read` | Mark messages as read | Send one of the two: a document, or the ID of the newest message that was shown. Send: [`document_id`], [`up_to`]. |
| `GET /notification-settings` | Which messages I also get by email |  |
| `PUT /notification-settings` | Choose which messages I also get by email | Send: `email_tasks`, `email_results`, `email_comments`, `email_shares`. |

### People, departments and groups

| Request | What it does | Good to know |
|---|---|---|
| `GET /users` | People of the tenant, sorted by email address | In the address: `limit`, `cursor`, `q`, `department`, `group`. |
| `GET /users/count` | How many people there are and may be | Needs users.manage. Disabled people do not count. |
| `POST /users/invitations` | Add a person and send the link to set a password | Needs users.manage. Can be repeated after a minute until the person has signed in. Errors include USER_EXISTS, PEOPLE_LIMIT, TOO_MANY_INVITATIONS and INVITATION_NOT_SENT. Send: `email`. |
| `GET /users/{id}` | One person |  |
| `PATCH /users/{id}` | Disable or enable a person | Needs users.manage, and roles.manage too if the person has a role. Disabling ends all sessions at once. Enabling gives 409 PEOPLE_LIMIT if there would be too many people. Send: `status`. |
| `GET /departments` | All departments |  |
| `POST /departments` | Add a department | Needs departments.manage for the parent department, or for the whole tenant at the top level. Send: `name`, [`code`], [`parent_id`]. |
| `PATCH /departments/{id}` | Rename or move a department | Moving needs departments.manage at the old and the new place. Errors include NAME_TAKEN and DEPARTMENT_CIRCLE. Send: [`name`], [`code`], [`parent_id`]. |
| `DELETE /departments/{id}` | Delete an empty department | DEPARTMENT_IN_USE if it still has documents (also in the trash), departments, members or roles. |
| `POST /departments/{id}/members` | Add a member or change whether the member is a manager | Managers have departments.manage here and in all departments below. Send: `user_id`, [`manager`]. |
| `DELETE /departments/{id}/members/{user}` | Remove a member |  |
| `GET /groups` | Groups, sorted by name | In the address: `limit`, `cursor`. |
| `POST /groups` | Add a group | Needs groups.manage. Send: `name`. |
| `GET /groups/{id}` | One group |  |
| `PATCH /groups/{id}` | Rename a group | Needs groups.manage, and roles.manage too if the group has a role. The same holds for all changes below. Send: `name`. |
| `DELETE /groups/{id}` | Delete a group | GROUP_IN_USE if it still has a role. |
| `POST /groups/{id}/members` | Add a member | Send: `user_id`. |
| `DELETE /groups/{id}/members/{user}` | Remove a member |  |

### Roles

| Request | What it does | Good to know |
|---|---|---|
| `GET /roles` | All roles and the permissions they can contain | Needs roles.manage, like everything about roles. |
| `POST /roles` | Add a role | Send: `name`, `permissions`. |
| `PUT /roles/{id}` | Change name and permissions | BUILT_IN_ROLE for the administrator role. Send: `name`, `permissions`. |
| `DELETE /roles/{id}` | Delete a role that nobody has |  |
| `GET /role-grants` | Who has which role | In the address: `limit`, `cursor`, `role`. |
| `POST /role-grants` | Give a role to a user or a group, or deny it | A deny overrides every allow. LAST_ADMINISTRATOR if nobody could manage roles any more. Send: `role_id`, [`user_id`], [`group_id`], [`department_id`], [`effect`], [`expires_at`]. |
| `DELETE /role-grants/{id}` | Take a role back |  |

### Audit log

| Request | What it does | Good to know |
|---|---|---|
| `GET /audit-events` | What people and programs have done, the newest first | Needs audit.view for the whole tenant. Everybody with it sees who did what and when. details is null if the user may not know more: about documents that they cannot see, legal holds without legal_holds.manage, requests to destroy documents without documents.destroy, and findings in the storage without storage.view. In the address: `from`, `before`, `actor`, `action`, `outcome`, `document`, `limit`, `cursor`. |
| `GET /audit-events/export` | The same as a table for spreadsheets | Needs audit.view for the whole tenant. The export itself is written into the audit log. 409 TOO_MANY_ENTRIES: more than 100,000. Names that begin like a formula get an apostrophe in front. If something goes wrong on the way, the connection is cut, so that the table does not look complete. In the address: `from`, `before`, `actor`, `action`, `outcome`, `document`. |

## For operators

### Signing in and state

| Request | What it does | Good to know |
|---|---|---|
| `GET /system/status` | Whether this program works | Without a login. |
| `GET /auth/login` | Send the browser to the login page of the operators | Without a login. In the address: `return_to`. |
| `GET /auth/callback` | Return address for Keycloak, not for direct use | Without a login. In the address: `state`, `code`. |
| `POST /auth/logout` | End the session here and in Keycloak | Without a login. Works without a session too. |
| `GET /platform/me` | Who is logged in |  |

### Organizations

| Request | What it does | Good to know |
|---|---|---|
| `GET /platform/tenants` | Tenants, in the order of their short names | In the address: `q`, `status`, `plan`, `limit`, `cursor`. |
| `POST /platform/tenants` | Order a new tenant | The answer comes at once, with the status provisioning. Another program prepares the login and the file storage and then invites the first administrator; setup of the tenant says how far it is. It gets either a plan or limits of its own. 409 SLUG_TAKEN if there is a tenant with this short name, 409 PLAN_NOT_OFFERED if nobody else can get the plan. Send: `slug`, `name`, `admin_email`, [`plan_id`], [`quota_gb`], [`max_file_mb`], [`most_people`]. |
| `GET /platform/tenants/{id}` | One tenant |  |
| `PATCH /platform/tenants/{id}` | Change the name of a tenant | The login page gets the new name a little later. Send: `name`. |
| `PUT /platform/tenants/{id}/limits` | Give a tenant limits of its own | Less than the tenant has already deletes nothing and locks nobody out; it can only not get more. If it has a plan, its limits do not follow the plan any more (own_limits). Send: `quota_gb`, `max_file_mb`, [`most_people`]. |
| `PUT /platform/tenants/{id}/subscription` | Give a tenant a plan, or take it away | Without own_limits the tenant gets the limits of the plan at once and follows it when it changes. Without a plan the limits stay as they are. Nothing happens by itself after the last day; the overview tells about it. 409 PLAN_NOT_OFFERED if nobody else can get the plan. Send: `plan_id`, [`own_limits`], [`ends_on`], [`reference`]. |
| `POST /platform/tenants/{id}/suspend` | Lock everybody out of a tenant at once | Nothing is deleted. 409 WRONG_STATUS if the tenant is not active. The tenant can read in its own audit log that it was suspended, but not the reason and not by whom. Send: `reason`. |
| `POST /platform/tenants/{id}/activate` | End a suspension | Everybody logs in again. 409 WRONG_STATUS if the tenant is not suspended. Send: `reason`. |
| `POST /platform/tenants/{id}/setup/continue` | Try again now, or go on after a stop | 409 WRONG_STATUS if nothing is left to do, or if the first administrator was added already and admin_email is given. Send: [`admin_email`]. |
| `POST /platform/tenants/{id}/setup/stop` | Do nothing more for a tenant that is not active yet | Nothing is deleted. 409 WRONG_STATUS if it is stopped or active already. |
| `POST /platform/tenants/{id}/invitation` | Send the invitation of the first administrator again | To the address that was entered in the beginning, and only as long as this person has no password. 409 WRONG_STATUS if the tenant is not active or was not created here. |

### Plans

| Request | What it does | Good to know |
|---|---|---|
| `GET /platform/plans` | All plans, in the order of their names |  |
| `POST /platform/plans` | Add a plan | 409 NAME_TAKEN if there is a plan with this name. Send: `name`, `quota_gb`, `max_file_mb`, [`most_people`]. |
| `PUT /platform/plans/{id}` | Change a plan | All tenants that follow the plan get the new limits at once. Less than a tenant has already deletes nothing. A plan cannot be deleted, only not be offered any more. 409 NAME_TAKEN if another plan has this name. Send: `name`, `offered`, `quota_gb`, `max_file_mb`, [`most_people`]. |

### Overview, usage and health

| Request | What it does | Good to know |
|---|---|---|
| `GET /platform/events` | What operators have done, the newest entries first | In the address: `tenant`, `limit`, `cursor`. |
| `GET /platform/overview` | All tenants together, and what an operator should look at |  |
| `GET /platform/usage/days` | What was used on each of the last days | Of each tenant the highest values of the day (UTC), measured about every minute. A day that was not measured is left out. In the address: `days`, `tenant`. |
| `GET /platform/usage/month` | What each tenant has used in a month | In the address: `month`, `limit`, `cursor`. |
| `GET /platform/usage/export` | Every day of a month of every tenant, for invoices | The columns are day_utc, short_name, name, reference, plan, stored_bytes, files, people. The command "tenantctl usage" gives the same to other systems. It is written into the log. In the address: `month`. |
| `GET /platform/health` | Which programs run, what they can reach, and what needs attention |  |
