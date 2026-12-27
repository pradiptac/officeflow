# M6: Workflows

| Acceptance criterion | State | Evidence |
|---|---|---|
| Workflow survives API and worker restart | Done | `make smoke` kills both in the middle of a workflow; `TestTimers` begins with a new worker each time |
| Duplicate commands are idempotent | Done | `TestApproval`, `TestTimers` (four workers for one timer), `TestManyDecideAtOnce` (everybody answers twice) |
| Concurrent approval tests pass | Done | `TestManyDecideAtOnce` for every way to decide, also starting twice and changing the document meanwhile |
| Workflow history is immutable and complete | Done | The database roles can only add events, `TestRolesOfAPIAndWorker`; every action adds one in the same transaction |

`TestRandomWorkflowsAlwaysEnd` runs random workflows with random answers: at every moment
somebody can do something or a timer runs, and at the end nothing is left open.

## Parts
| Part | Content | State |
|---|---|---|
| A | Engine, versions, rules for people, timers, deputies, API; archives with a password (ADR-023) | Done, ADR-024 |
| B | Pages: my tasks, starting, progress and history on the document, absence; a suggested workflow for a document template | Done, `make e2e` |
| C | Pages to build a workflow: the plan is drawn as it runs, a click on a step opens its settings; versions | Done, `make e2e` |
| D | Messages in the DMS and by email | Done, ADR-025, `make e2e`, `make smoke` |

## Limits
- Every message is an email of its own; there is no daily summary. Only shares of a few minutes come together (ADR-053).
- If everybody who could still answer was switched off, nobody gets a message. The workflow is
  listed for those who manage workflows.
- Steps are moved with buttons, not by dragging, and only within their row.
- The builder offers the fields of the version of a template that is in use. The API also knows
  fields of older versions.
- The suggested workflow of a template is chosen in advance, but somebody has to start it.
- Times are counted in calendar days, without holidays or weekends.
- A step can have up to 200 people. If its groups have more, nobody gets it, and it is listed
  for those who manage workflows.
- When somebody is away, only new tasks go to the deputy. Tasks that are already there can be
  given to somebody else.
- When a workflow is escalated, one of the new people decides for the whole step, also if a
  number of people was needed before.
