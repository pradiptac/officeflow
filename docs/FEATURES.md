# What the DMS can do

A list of everything that works today, in plain words, and of what is missing. How it was decided is in `docs/DECISIONS.md`,
the requests for programs in `docs/API.md`.

**This page must always fit the program.** Whoever adds, changes or removes something that people can do changes this page in
the same commit. A test fails if a page of the website or a permission is missing here.

## Documents

- **Adding.** One or several files at once, with progress. Every file is checked for malware before anybody can open it. Infected files and
  archives with a password are refused, and the person is told why.
- **Numbers.** Each document gets a number such as `ACME/FIN/2026/000125`, in a format that the organization chooses. Numbers have no gaps and are never used twice.
- **Details.** Title, description, owner, department, tags, own fields, and "internal" or "confidential".
- **Versions.** A new file becomes a new version. Old versions stay and can be opened.
- **Looking at files.** Pictures, PDF and plain text are shown in the browser. Everything else can be downloaded.
- **Folders.** Every department can have folders, up to ten inside each other, and everybody can have folders of their own for documents without a department.
  A document is in one folder or in none. It can go into a folder when it is added, or later, also up to 100 documents at once.
  - Folders only sort. They never decide who sees a document.
  - Managers of a department, and people whose role lets them manage documents there, make, rename, move and delete its folders. Whoever may edit a document puts it into a folder.
  - A folder of another department also moves the document to that department. The page says so before.
  - Only an empty folder can be deleted.
- **Finding the place.** Lists of own documents, by folder, by department, shared with me, shared by me, shared by link, archive, period over and trash.
  They can be filtered by template and tag.
- **Trash.** Deleted documents can be restored. Emptying the trash needs two people; see "Destroying".
- **Comments.** Everybody who sees a document reads them. Removed comments leave a trace without the text.

## Templates and tags

- **Templates** give documents their own fields: text, numbers, money, dates, choices, yes or no, person, department, group, other document. Fields can be
  required, have limits and a default, or appear only with a certain answer in another field.
- Templates are built on the website, with a preview. They have a draft and published versions; a document keeps the version it was made with.
- A template can suggest tags, a classification, a workflow and a retention rule.
- **Tags** come from one common list with synonyms. They can belong to a department or be restricted, and two tags can be merged.
- Tags are suggested from the template and the words of the title. No AI is used.

## Search

- Finds words in number, title, description, fields, tags, names and **inside the files**: PDF, Office files, emails, texts, and scanned pages
  and pictures by text recognition, in up to four of 50 languages for each organization.
- Shows the place where a word was found. Words in quotes stay together; a minus excludes a word.
- Filters by owner, department, folder with everything inside it, template, tag, kind of file, classification, workflow and date, and by the fields of a template, for example amounts from-to.
- Shows only what the person may see. A document says so if the text of its file cannot be searched.

## Workflows and tasks

- Steps for approval, review, choice by the values of fields, parallel ways, and waiting. They are built on the website and drawn as they run.
- A step can go to named people, a group, the manager of the department, the owner or a person in a field. One, all, all in order, or a certain number must agree.
- People approve, reject or send back, with a comment. While others decide, the document is locked.
- Nobody approves their own work, unless the step allows it.
- Steps can have a number of days, and people who step in when these are over. Somebody who is away names a deputy.
- The whole history stays and cannot be changed. A workflow can put the document into the archive when it ends well.

## Sharing

- **Inside the organization:** with people, groups or departments, only to read, also to download or also to edit, with or without comments, and with a last day. They get a message.
- **With people outside:** a link for one document, with a password or a code by email, a last day, a limit of visitors and a list of visits. It can be revoked at once.
  Confidential documents always need a code by email. The organization can switch all links off.
- **Reading without a download:** the pages are shown as pictures with the name of the reader across them.

## Keeping and destroying

- **Retention rules** say how long documents are kept, by template or department. The end of a period destroys nothing by itself.
- **Archive:** the content of a document does not change any more.
- **Legal hold:** for the documents of a case. Their details do not change and they cannot be deleted or destroyed, until somebody releases the hold.
- **Destroying** needs a request, the approval of a second person and seven days in which it can be stopped. A certificate stays.
- Messages come 30 days before a period ends.

## Messages

- On the page "Messages", with a number at the top, and by email: tasks, late answers, results, comments, shared documents, ends of periods, requests to destroy.
- Emails about shared documents wait five minutes, so that several shares come as one email. A share with more than 200 people sends no emails, only messages.
- Emails never have the title of a confidential document.
- Everybody can switch off the emails about tasks, results, comments and shared documents.

## People and rights

- People are invited by email and can be disabled at once. They sign in on pages in the look of the DMS.
- Departments below departments, with members and managers; groups across departments.
- Own roles made of the permissions below, for the whole organization or one department, for a person or a group, also until a last day. A role can also deny; denying always wins.
- Managers may look after everything in their department and those below it, without a role. The administrator role has every permission.

| Permission | What it allows |
|---|---|
| `users.manage` | Invite, disable and enable people |
| `departments.manage` | Change departments and their members |
| `groups.manage` | Change groups and their members |
| `roles.manage` | Change roles and give them to people, including every other permission |
| `documents.create` | Upload documents |
| `documents.view` | See all documents, also confidential ones |
| `documents.edit` | Edit documents and add new versions |
| `documents.manage` | Move, hand over, classify, delete and restore documents |
| `documents.share_outside` | Create links for people outside, to documents they may manage |
| `templates.manage` | Create templates and publish new versions |
| `tags.manage` | Create, change, merge and delete tags |
| `workflows.manage` | Create workflows, and look after running ones, with the titles of all their documents |
| `retention.manage` | Say how long documents are kept, and take them out of the archive |
| `legal_holds.manage` | Protect documents with legal holds, and release them. Only for the whole company |
| `documents.destroy` | Ask to destroy documents for good, and approve what others have asked for. Only for the whole company |
| `settings.manage` | Change how documents are numbered, and what links for people outside may do |
| `audit.view` | Search and export the audit log: who did what and when. Only for the whole company |
| `storage.view` | See used storage, and the names of all infected and damaged files |

## Control and safety

- **Audit log:** who did what and when, with search and export as a table. Entries are never removed, and changes to them are noticed.
- **Storage:** used space, and files that are missing, changed or infected. All files are compared with the file storage every day.
- Organizations are strictly separate: each has an address, sign-in, file storage and rights of its own.
- Limits for requests, passwords and codes. All of it is described in `docs/SECURITY.md`.

## For operators of the platform

- A website of their own, with a password and a second factor. Operators cannot read documents of organizations.
- Setting up organizations step by step, renaming, suspending with a reason and activating again.
- Plans with limits for storage, size of a file and number of people; own limits for one organization; reminders before a subscription ends.
- Use of every day and month, with a table for invoices.
- Health of all programs, problems as kinds and numbers, and a log of what operators did. Emails when something is wrong, and charts (`docs/MONITORING.md`).
- Encrypted backups, a tested restore, updates and going back (`docs/BACKUP.md`, `docs/UPDATE.md`), and changing all passwords and keys (`docs/SECURITY.md`).
- `tenantctl`, a tool for the command line; run without arguments it lists what it can do.

## Every page of the website

It works on phones and computers, in light and dark colours. The website is in English only.

| Page | What it is for |
|---|---|
| `/` | Start: what waits for the person, newest documents, uploads that were refused. Without a login the way to the sign-in |
| `/tasks` | Own tasks, and naming a deputy |
| `/documents` | All lists of documents, and the folders |
| `/documents/upload` | Adding files |
| `/documents/[id]` | One document: details, preview, versions, workflow, sharing, links, comments, keeping |
| `/documents/[id]/links/[link]` | Who opened a link for people outside |
| `/search` | Search with filters |
| `/messages` | Messages, and which of them also come by email |
| `/templates` | Templates for documents |
| `/templates/[id]` | Building and publishing one template |
| `/workflows` | Running workflows, for those who look after them |
| `/workflows/[id]` | One workflow with its history; stepping in |
| `/workflows/build` | All workflows that can be started |
| `/workflows/build/[id]` | Building and publishing one workflow |
| `/tags` | The list of tags |
| `/tags/[id]` | Changing or merging one tag |
| `/retention` | Retention rules and legal holds |
| `/retention/[id]` | One retention rule |
| `/retention/holds/[id]` | One legal hold and its documents |
| `/retention/destruction` | Requests to destroy documents |
| `/retention/destruction/new` | Asking for destruction |
| `/retention/destruction/[id]` | One request, its approval and its certificate |
| `/people` | People, inviting and disabling them |
| `/people/[id]/absence` | The deputy of somebody else |
| `/departments` | Departments |
| `/departments/[id]` | One department with its members |
| `/groups` | Groups |
| `/groups/[id]` | One group with its members |
| `/roles` | Roles, and who has them |
| `/roles/[id]` | The permissions of one role |
| `/audit` | Audit log with export |
| `/storage` | Used space and files with problems |
| `/settings` | Document numbers, languages of scans, links for people outside |
| `/link` | For visitors: opening a document with a link |
| `/platform` | Sign-in for operators |
| `/platform/overview` | All organizations together, and what needs attention |
| `/platform/tenants` | List of organizations |
| `/platform/tenants/new` | Setting up an organization |
| `/platform/tenants/[id]` | One organization: state, limits, plan, usage |
| `/platform/plans` | Plans |
| `/platform/plans/[id]` | One plan |
| `/platform/usage` | Use of a month, with the table for invoices |
| `/platform/health` | Programs and problems |
| `/platform/log` | What operators did |

## Not there yet

- **Office files:** no preview and no editing in the browser.
- **Links for people outside:** the DMS does not send them; the person who made the link does. Nobody gets a message when a link is opened.
- **Folders:** a whole folder cannot be shared, uploaded from a computer or downloaded. Nothing can be dragged with the mouse. A folder cannot go to another department.
- **Order:** no favourites, and no action for several documents at once, except moving them and asking for their destruction.
- **Tasks:** no calendar of days when something is due, and no board. Workflows count calendar days, also weekends and holidays.
- **Search:** no total number of results, no saved searches, no search in the trash or in comments. Only the newest fields of a template are offered.
- **Comments:** no answers to one comment, no mentions of people.
- **Uploads:** after an interruption a file starts again from the beginning.
- **Reading without a download** works for PDF and pictures only.
- **Look:** no logo of its own for an organization. Emails about tasks and messages are plain text.
- **Other programs:** no keys for them to use the API.
- **Platform:** all operators have the same rights; organizations can be suspended but not deleted; no prices or payments; it runs on one server.
