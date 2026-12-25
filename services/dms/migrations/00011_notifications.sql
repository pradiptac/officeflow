-- +goose Up

-- What a person should know (ADR-025). It is written in the transaction of the event itself,
-- so there is no message without the event and no event without the message.
--   task      they have to do something
--   overdue   an answer is late; with a task: theirs
--   stuck     nobody was found for a step, and they can choose somebody
--   finished  a workflow of their document has ended
CREATE TABLE notifications (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL,
    user_id      uuid NOT NULL, -- who gets it
    kind         text NOT NULL CHECK (kind IN ('task', 'overdue', 'stuck', 'finished')),
    document_id  uuid NOT NULL,
    instance_id  uuid NOT NULL,
    step_id      uuid,
    task_id      uuid,
    from_user_id uuid, -- who gave them the task; empty: the workflow
    created_at   timestamptz NOT NULL DEFAULT now(),
    read_at      timestamptz,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, from_user_id) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    FOREIGN KEY (tenant_id, instance_id) REFERENCES workflow_instances (tenant_id, id),
    FOREIGN KEY (tenant_id, step_id) REFERENCES workflow_steps (tenant_id, id),
    FOREIGN KEY (tenant_id, task_id) REFERENCES workflow_tasks (tenant_id, id),
    CHECK (kind <> 'task' OR task_id IS NOT NULL)
);
CREATE INDEX notifications_by_user ON notifications (tenant_id, user_id, id);
CREATE INDEX notifications_unread ON notifications (tenant_id, user_id, document_id) WHERE read_at IS NULL;

-- The outbox: one email for each message, until the mail server has taken it.
--   dropped  not needed any more when it was about to be sent
--   failed   the mail server did not take it, also not later
CREATE TABLE notification_emails (
    tenant_id       uuid NOT NULL,
    notification_id uuid NOT NULL,
    state           text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'sent', 'dropped', 'failed')),
    attempts        integer NOT NULL DEFAULT 0, -- also tells which worker has it now
    next_try_at     timestamptz NOT NULL DEFAULT now(),
    problem         text NOT NULL DEFAULT '', -- of the last attempt, without the address
    ended_at        timestamptz,
    PRIMARY KEY (tenant_id, notification_id),
    FOREIGN KEY (tenant_id, notification_id) REFERENCES notifications (tenant_id, id),
    CHECK ((state = 'waiting') = (ended_at IS NULL))
);
CREATE INDEX notification_emails_next ON notification_emails (tenant_id, next_try_at) WHERE state = 'waiting';

-- Which messages a person also wants by email. Without a row: all.
CREATE TABLE notification_preferences (
    tenant_id     uuid NOT NULL,
    user_id       uuid NOT NULL,
    email_tasks   boolean NOT NULL, -- something to do: task, overdue, stuck
    email_results boolean NOT NULL, -- finished
    PRIMARY KEY (tenant_id, user_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id)
);

ALTER TABLE notifications ENABLE ROW LEVEL SECURITY;
ALTER TABLE notification_emails ENABLE ROW LEVEL SECURITY;
ALTER TABLE notification_preferences ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON notifications TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON notification_emails TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON notification_preferences TO dms_app, dms_worker USING (tenant_id = current_tenant_id());

GRANT SELECT, INSERT ON notifications TO dms_app, dms_worker;
GRANT UPDATE (read_at) ON notifications TO dms_app;
GRANT INSERT ON notification_emails TO dms_app;
GRANT SELECT, INSERT, UPDATE (state, next_try_at, problem, ended_at) ON notification_emails TO dms_worker;
GRANT SELECT, INSERT, UPDATE (email_tasks, email_results) ON notification_preferences TO dms_app;
GRANT SELECT ON notification_preferences TO dms_worker;

-- Before it sends something, the worker checks whether the person may still see the document.
CREATE POLICY worker_isolation ON document_shares TO dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT ON document_shares TO dms_worker;

-- Whether any email can be sent now. Then the worker connects to the mail server.
CREATE FUNCTION notification_emails_due() RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        SELECT EXISTS (SELECT FROM public.notification_emails e JOIN public.tenants t ON t.id = e.tenant_id AND t.status = 'active'
            WHERE e.state = 'waiting' AND e.next_try_at <= now())
    $$;

-- Reserves the next email for some time. The tenants take turns, so that one with many
-- messages does not hold up the others. This is the only way for the worker to an address,
-- and it only gets those that it needs now.
CREATE FUNCTION claim_notification_email(after_tenant uuid, lease interval)
    RETURNS TABLE (tenant uuid, slug text, tenant_name text, notification uuid, attempt integer, address text)
    LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        WITH next AS (
            SELECT e.tenant_id, e.notification_id FROM public.notification_emails e
            JOIN public.tenants t ON t.id = e.tenant_id AND t.status = 'active'
            WHERE e.state = 'waiting' AND e.next_try_at <= now()
            ORDER BY e.tenant_id > after_tenant DESC, e.tenant_id, e.next_try_at LIMIT 1
            FOR UPDATE OF e SKIP LOCKED
        )
        UPDATE public.notification_emails e SET attempts = e.attempts + 1, next_try_at = now() + lease
        FROM next, public.notifications n, public.users u, public.tenants t
        WHERE e.tenant_id = next.tenant_id AND e.notification_id = next.notification_id
            AND n.tenant_id = e.tenant_id AND n.id = e.notification_id
            AND u.tenant_id = n.tenant_id AND u.id = n.user_id AND t.id = e.tenant_id
        RETURNING e.tenant_id, t.slug, t.name, e.notification_id, e.attempts, u.email
    $$;
REVOKE EXECUTE ON FUNCTION notification_emails_due(), claim_notification_email(uuid, interval) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION notification_emails_due(), claim_notification_email(uuid, interval) TO dms_worker;

-- +goose Down
DROP FUNCTION notification_emails_due(), claim_notification_email(uuid, interval);
REVOKE ALL ON document_shares FROM dms_worker;
DROP POLICY worker_isolation ON document_shares;
DROP TABLE notification_preferences, notification_emails, notifications;
