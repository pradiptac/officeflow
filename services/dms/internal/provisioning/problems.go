package provisioning

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Problem is something that an operator should look at.
type Problem struct{ Tenant, Text string }

// ProblemKinds lists all kinds of problems. The website has words for each.
var ProblemKinds = []string{"upload_waiting", "upload_failed", "upload_infected", "storage_leftover", "storage_finding", "check_incomplete", "check_late", "read_back_late", "destruction_unconfirmed", "destruction_failing", "destruction_late", "workflow_stuck", "email_waiting", "email_failed", "search_refused", "search_late", "search_check_late", "text_failed", "text_waiting", "pages_failed", "pages_waiting", "setup_waiting"}

// problems has one row or more for each problem that the worker could not solve on its own. The
// texts can name people and files; the website for operators gets only kinds and numbers.
const problems = `
	SELECT tenant_id, 'upload_waiting' AS kind, 1 AS number, received_at AS since,
		format('upload %s is waiting to be stored since %s, %s tries', id, date_trunc('minute', received_at), attempts) AS text
	FROM uploads WHERE state = 'checking' AND received_at < now() - interval '1 hour'
UNION ALL
	SELECT tenant_id, 'upload_failed', 1, updated_at, format('upload %s could not be stored: %s', id, reason)
	FROM uploads WHERE state = 'failed' AND reason = 'STORAGE_UNAVAILABLE' AND updated_at > now() - interval '30 days'
UNION ALL
	SELECT tenant_id, 'upload_infected', 1, updated_at, format('upload %s of user %s is infected: %s', id, user_id, reason)
	FROM uploads WHERE state = 'infected' AND staging_key IS NOT NULL
UNION ALL
	SELECT tenant_id, 'storage_leftover', 1, created_at, format('OpenCloud does not let go of the unused file %s/%s, %s tries', folder, id, tries)
	FROM storage_attempts WHERE outcome = 'removing' AND tries >= 3
UNION ALL
	SELECT tenant_id, 'storage_finding', 1, found_at, format('%s file in OpenCloud: %s (%s)', kind, path, coalesce('file ' || file_id, external_id))
	FROM storage_findings WHERE resolved_at IS NULL
UNION ALL
	SELECT tenant_id, 'check_incomplete', 1, finished_at, format('the last storage check is not complete: %s', error)
	FROM (SELECT DISTINCT ON (tenant_id) * FROM storage_checks ORDER BY tenant_id, finished_at DESC) c WHERE error <> ''
UNION ALL
	SELECT tenant_id, 'check_late', 1, check_due_at, format('no storage check since it was due on %s', date_trunc('minute', check_due_at))
	FROM file_platforms WHERE check_due_at < now() - interval '1 day'
UNION ALL
	SELECT tenant_id, 'read_back_late', count(*), min(verified_at), format('%s files were not read back for more than 45 days', count(*))
	FROM file_verifications WHERE verified_at < now() - interval '45 days' AND verified_at > '-infinity' GROUP BY tenant_id
UNION ALL
	SELECT x.tenant_id, 'destruction_unconfirmed', 1, i.begun_at, format('OpenCloud did not confirm that file %s of the destroyed document %s is gone; look for it as docs/UPSTREAM_OPENCLOUD.md says, then use confirm-destroyed: %s (%s)', x.file_id, i.number, f.external_id, x.problem)
	FROM file_destructions x JOIN files f ON f.tenant_id = x.tenant_id AND f.id = x.file_id
	JOIN destruction_items i ON i.tenant_id = x.tenant_id AND i.request_id = x.request_id AND i.document_id = x.document_id WHERE x.next_try_at = 'infinity'
UNION ALL
	SELECT tenant_id, 'destruction_failing', count(*), min(next_try_at), format('%s files of destroyed documents could not be destroyed yet, such as file %s: %s', count(*), min(file_id::text), min(problem))
	FROM file_destructions WHERE attempts >= 3 AND problem <> '' AND next_try_at < 'infinity' GROUP BY tenant_id
UNION ALL
	SELECT i.tenant_id, 'destruction_late', count(*), min(q.due_at), format('%s documents should be destroyed since %s', count(*), date_trunc('minute', min(q.due_at)))
	FROM destruction_items i JOIN destruction_requests q ON q.tenant_id = i.tenant_id AND q.id = i.request_id
	WHERE i.state = 'waiting' AND q.state = 'approved' AND q.due_at < now() - interval '1 day' GROUP BY i.tenant_id
UNION ALL
	SELECT tenant_id, 'workflow_stuck', 1, fires_at, format('workflow %s cannot go on by itself, %s tries', instance_id, attempts)
	FROM workflow_timers WHERE attempts >= 3
UNION ALL
	SELECT e.tenant_id, 'email_waiting', count(*), min(n.created_at), format('%s emails are waiting for the mail server since %s', count(*), date_trunc('minute', min(n.created_at)))
	FROM notification_emails e JOIN notifications n ON n.tenant_id = e.tenant_id AND n.id = e.notification_id
	WHERE e.state = 'waiting' AND n.created_at < now() - interval '1 hour' GROUP BY e.tenant_id
UNION ALL
	SELECT n.tenant_id, 'email_failed', count(*), max(e.ended_at), format('%s emails to user %s could not be sent: %s', count(*), n.user_id, max(e.problem))
	FROM notification_emails e JOIN notifications n ON n.tenant_id = e.tenant_id AND n.id = e.notification_id
	WHERE e.state = 'failed' AND e.ended_at > now() - interval '30 days' GROUP BY n.tenant_id, n.user_id
UNION ALL
	SELECT tenant_id, 'search_refused', count(*), min(next_try_at), format('the search index refuses %s documents, such as %s: %s', count(*), min(document_id::text), max(problem))
	FROM search_entries WHERE indexed < wanted AND attempts >= 3 GROUP BY tenant_id
UNION ALL
	SELECT tenant_id, 'search_late', count(*), min(next_try_at), format('%s documents are waiting for the search index since %s', count(*), date_trunc('minute', min(next_try_at)))
	FROM search_entries WHERE indexed < wanted AND attempts < 3 AND next_try_at < now() - interval '1 hour' GROUP BY tenant_id
UNION ALL
	SELECT tenant_id, 'search_check_late', 1, due_at, format('the search index was not compared since it was due on %s', date_trunc('minute', due_at))
	FROM search_checks WHERE due_at < now() - interval '1 day'
UNION ALL
	SELECT tenant_id, 'text_failed', count(*), max(finished_at), format('the text of %s files could not be read, such as file %s: %s', count(*), max(file_id::text), problem)
	FROM file_texts WHERE state = 'failed' AND finished_at > now() - interval '30 days' GROUP BY tenant_id, problem
UNION ALL
	SELECT tenant_id, 'text_waiting', count(*), min(next_try_at), format('%s files are waiting for their text to be read since %s', count(*), date_trunc('minute', min(next_try_at)))
	FROM file_texts WHERE state = 'waiting' AND next_try_at < now() - interval '1 hour' GROUP BY tenant_id
UNION ALL
	SELECT tenant_id, 'pages_failed', count(*), max(finished_at), format('the pages of %s files could not be drawn, such as file %s: %s', count(*), max(file_id::text), problem)
	FROM file_pages WHERE state = 'failed' AND problem = 'DRAWING_STOPPED' GROUP BY tenant_id, problem
UNION ALL
	SELECT tenant_id, 'pages_waiting', count(*), min(requested_at), format('%s files are waiting for their pages to be drawn since %s', count(*), date_trunc('minute', min(requested_at)))
	FROM file_pages WHERE state = 'waiting' AND requested_at < now() - interval '1 hour' GROUP BY tenant_id
UNION ALL
	SELECT tenant_id, 'setup_waiting', 1, begun_at, format('setting it up does not go on, %s tries: %s', attempts, problem)
	FROM tenant_setups WHERE NOT stopped AND problem <> '' AND (todo = '{}' OR begun_at < now() - interval '15 minutes')
`

// Queues lists what can be waiting. The website has words for each.
var Queues = []string{"uploads", "texts", "pages", "search", "emails", "timers", "destruction", "setups", "tasks", "tasks_overdue"}

// queues counts it for all tenants together. The last two wait for people, the others for our
// programs. Work that is tried again later counts, but not as old.
const queues = `
	SELECT 'uploads', count(*), min(received_at) FROM uploads WHERE state = 'checking'
UNION ALL SELECT 'texts', count(*), min(next_try_at) FILTER (WHERE next_try_at <= now()) FROM file_texts WHERE state = 'waiting'
UNION ALL SELECT 'pages', count(*), min(requested_at) FROM file_pages WHERE state = 'waiting'
UNION ALL SELECT 'search', count(*), min(next_try_at) FILTER (WHERE next_try_at <= now()) FROM search_entries WHERE indexed < wanted
UNION ALL SELECT 'emails', count(*), min(n.created_at) FROM notification_emails e JOIN notifications n ON n.tenant_id = e.tenant_id AND n.id = e.notification_id WHERE e.state = 'waiting'
UNION ALL SELECT 'timers', count(*), min(fires_at) FROM workflow_timers WHERE fires_at <= now()
UNION ALL SELECT 'destruction', count(*), min(next_try_at) FROM file_destructions WHERE next_try_at <= now()
UNION ALL SELECT 'setups', count(*), min(begun_at) FROM tenant_setups WHERE todo <> '{}' AND NOT stopped
UNION ALL SELECT 'tasks', count(*), min(created_at) FROM workflow_tasks WHERE state = 'open'
UNION ALL SELECT 'tasks_overdue', count(*), min(s.due_at) FROM workflow_tasks t JOIN workflow_steps s ON s.tenant_id = t.tenant_id AND s.id = t.step_id WHERE t.state = 'open' AND s.due_at < now()`

// Problems lists them for tenantctl.
func (s *Service) Problems(ctx context.Context) ([]Problem, error) {
	rows, err := s.DB.Query(ctx, `SELECT t.slug, p.text FROM tenants t JOIN (`+problems+`) p ON p.tenant_id = t.id ORDER BY t.slug, p.since`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Problem])
}
