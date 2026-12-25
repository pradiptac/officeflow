# M5: Templates and tag library

| Acceptance criterion | State | Evidence |
|---|---|---|
| Tenant admin creates templates without code changes | Done | `make e2e` builds, publishes and uses a template in a browser; `TestTemplates` |
| Document retains exact template version used | Done | `TestDocumentsKeepTheirTemplateVersion`, also when the worker registers it later; the database role cannot change versions |
| Metadata validation tests pass | Done | `TestDefinitions`, `TestValues`, `TestConditionsAndDefaults`, `TestFieldsThatPointToSomething` |

## Parts
| Part | Content | State |
|---|---|---|
| A | Templates with versions, fields and their checks, tags, suggestions; API only | Done, ADR-021 and ADR-022 |
| B | Pages: template builder, fields when uploading and on a document, tag library | Done |

## Limits
- The blueprint wants default workflows and retention rules in templates. Neither exists yet.
  They are added with M6 and M9, not before, because a setting without effect would mislead.
- Lists can be filtered by template and tag, but not by the values of fields. That is M7.
- The pattern of a text field is checked when the form is sent, not while typing.
- A template can only suggest tags that count for all departments, chosen on its page.
- Several files uploaded together get the same fields and tags.
- Moving a document to the current version of its template is done one by one.
