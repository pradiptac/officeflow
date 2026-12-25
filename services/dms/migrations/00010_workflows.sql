-- +goose Up

-- What happens with a document, step by step. Only the draft can be changed (ADR-024).
CREATE TABLE workflow_templates (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants (id),
    name            text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    active          boolean NOT NULL DEFAULT true, -- false: cannot be started; running ones go on
    current_version integer, -- empty: never published
    draft           jsonb,   -- empty: nothing has changed since the last publication
    revision        integer NOT NULL DEFAULT 1, -- against lost updates
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    CHECK (current_version IS NOT NULL OR draft IS NOT NULL)
);
CREATE UNIQUE INDEX workflow_templates_name ON workflow_templates (tenant_id, lower(name));

-- What was published stays as it is: running workflows point to the version they began with.
CREATE TABLE workflow_template_versions (
    tenant_id    uuid NOT NULL,
    template_id  uuid NOT NULL,
    number       integer NOT NULL CHECK (number > 0),
    definition   jsonb NOT NULL,
    published_by uuid NOT NULL,
    published_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, template_id, number),
    FOREIGN KEY (tenant_id, template_id) REFERENCES workflow_templates (tenant_id, id),
    FOREIGN KEY (tenant_id, published_by) REFERENCES users (tenant_id, id)
);
ALTER TABLE workflow_templates ADD CONSTRAINT workflow_templates_current_version
    FOREIGN KEY (tenant_id, id, current_version) REFERENCES workflow_template_versions (tenant_id, template_id, number);

-- One workflow of one document.
--   running    somebody or a timer has to do something
--   returned   the author corrects the document
--   approved   finished, and somebody has approved
--   completed  finished without a step that approves
--   rejected, cancelled
-- Everything that changes an instance locks its row first.
CREATE TABLE workflow_instances (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL,
    document_id      uuid NOT NULL,
    template_id      uuid NOT NULL,
    template_version integer NOT NULL,
    document_version integer NOT NULL, -- what the people decide about
    round            integer NOT NULL DEFAULT 1, -- begins again after each correction
    state            text NOT NULL DEFAULT 'running' CHECK (state IN ('running', 'returned', 'approved', 'completed', 'rejected', 'cancelled')),
    started_by       uuid NOT NULL,
    started_at       timestamptz NOT NULL DEFAULT now(),
    ended_at         timestamptz,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, document_id, document_version) REFERENCES document_versions (tenant_id, document_id, number),
    FOREIGN KEY (tenant_id, template_id, template_version) REFERENCES workflow_template_versions (tenant_id, template_id, number),
    FOREIGN KEY (tenant_id, started_by) REFERENCES users (tenant_id, id),
    CHECK ((state IN ('running', 'returned')) = (ended_at IS NULL))
);
CREATE UNIQUE INDEX workflow_instances_one ON workflow_instances (tenant_id, document_id) WHERE ended_at IS NULL;
CREATE INDEX workflow_instances_by_document ON workflow_instances (tenant_id, document_id, id);

-- A step of the definition that has begun. After "back to an earlier step" it can begin again.
CREATE TABLE workflow_steps (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL,
    instance_id  uuid NOT NULL,
    round        integer NOT NULL,
    key          text NOT NULL,
    name         text NOT NULL,
    type         text NOT NULL,
    state        text NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'done', 'refused', 'stopped')),
    mode         text NOT NULL DEFAULT '', -- how several people decide
    quorum       integer NOT NULL DEFAULT 0,
    missing      integer NOT NULL DEFAULT 0, -- people that were not found; without them it cannot be done
    branch       integer, -- the way that a choice took
    due_at       timestamptz,
    escalated_at timestamptz, -- since then other people decide
    started_at   timestamptz NOT NULL DEFAULT now(),
    ended_at     timestamptz,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, instance_id) REFERENCES workflow_instances (tenant_id, id),
    CHECK ((state = 'active') = (ended_at IS NULL))
);
CREATE UNIQUE INDEX workflow_steps_once ON workflow_steps (tenant_id, instance_id, key) WHERE state IN ('active', 'done');

-- What one person has to do. A decision is never changed.
--   waiting  others come first
--   closed   no longer needed, or given to somebody else
CREATE TABLE workflow_tasks (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL,
    instance_id uuid NOT NULL,
    step_id     uuid, -- empty: correct the document
    kind        text NOT NULL CHECK (kind IN ('approve', 'review', 'correct')),
    user_id     uuid NOT NULL,
    for_user_id uuid NOT NULL, -- who it was meant for, before a deputy or somebody else got it
    position    integer NOT NULL,
    escalated   boolean NOT NULL DEFAULT false,
    state       text NOT NULL CHECK (state IN ('waiting', 'open', 'approved', 'reviewed', 'returned', 'rejected', 'corrected', 'closed')),
    comment     text NOT NULL DEFAULT '' CHECK (char_length(comment) <= 2000),
    created_at  timestamptz NOT NULL DEFAULT now(),
    ended_at    timestamptz,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, instance_id) REFERENCES workflow_instances (tenant_id, id),
    FOREIGN KEY (tenant_id, step_id) REFERENCES workflow_steps (tenant_id, id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, for_user_id) REFERENCES users (tenant_id, id),
    CHECK ((kind = 'correct') = (step_id IS NULL)),
    CHECK ((state IN ('waiting', 'open')) = (ended_at IS NULL))
);
-- One person, one voice.
CREATE UNIQUE INDEX workflow_tasks_one_voice ON workflow_tasks (tenant_id, step_id, user_id) WHERE state <> 'closed';
CREATE INDEX workflow_tasks_by_instance ON workflow_tasks (tenant_id, instance_id);
CREATE INDEX workflow_tasks_by_user ON workflow_tasks (tenant_id, user_id, id);

-- The history. Entries are only added.
CREATE TABLE workflow_events (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL,
    instance_id   uuid NOT NULL,
    occurred_at   timestamptz NOT NULL DEFAULT now(),
    actor_user_id uuid, -- empty: the DMS itself
    kind          text NOT NULL,
    step          text NOT NULL DEFAULT '', -- key
    details       jsonb NOT NULL DEFAULT '{}',
    FOREIGN KEY (tenant_id, instance_id) REFERENCES workflow_instances (tenant_id, id),
    FOREIGN KEY (tenant_id, actor_user_id) REFERENCES users (tenant_id, id)
);
CREATE INDEX workflow_events_by_instance ON workflow_events (tenant_id, instance_id, id);

-- When the worker has to look at a step: a wait is over, or a decision is overdue.
CREATE TABLE workflow_timers (
    tenant_id   uuid NOT NULL,
    step_id     uuid NOT NULL,
    instance_id uuid NOT NULL,
    fires_at    timestamptz NOT NULL,
    attempts    integer NOT NULL DEFAULT 0, -- that failed
    PRIMARY KEY (tenant_id, step_id),
    FOREIGN KEY (tenant_id, step_id) REFERENCES workflow_steps (tenant_id, id),
    FOREIGN KEY (tenant_id, instance_id) REFERENCES workflow_instances (tenant_id, id)
);
CREATE INDEX workflow_timers_next ON workflow_timers (fires_at);

-- While somebody is away, new tasks go to the deputy.
CREATE TABLE absences (
    tenant_id uuid NOT NULL,
    user_id   uuid NOT NULL,
    deputy_id uuid NOT NULL,
    first_day date NOT NULL,
    last_day  date NOT NULL,
    PRIMARY KEY (tenant_id, user_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, deputy_id) REFERENCES users (tenant_id, id),
    CHECK (user_id <> deputy_id),
    CHECK (first_day <= last_day)
);

ALTER TABLE workflow_templates ENABLE ROW LEVEL SECURITY;
ALTER TABLE workflow_template_versions ENABLE ROW LEVEL SECURITY;
ALTER TABLE workflow_instances ENABLE ROW LEVEL SECURITY;
ALTER TABLE workflow_steps ENABLE ROW LEVEL SECURITY;
ALTER TABLE workflow_tasks ENABLE ROW LEVEL SECURITY;
ALTER TABLE workflow_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE workflow_timers ENABLE ROW LEVEL SECURITY;
ALTER TABLE absences ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON workflow_templates TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON workflow_template_versions TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON workflow_instances TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON workflow_steps TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON workflow_tasks TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON workflow_events TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON workflow_timers TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON absences TO dms_app, dms_worker USING (tenant_id = current_tenant_id());

-- Nobody can change what was published, what was started, whose task it was, or the history.
GRANT SELECT, INSERT, UPDATE, DELETE ON workflow_templates TO dms_app;
GRANT SELECT, INSERT ON workflow_template_versions TO dms_app;
GRANT SELECT ON workflow_template_versions TO dms_worker;
GRANT SELECT, UPDATE (state, round, document_version, ended_at) ON workflow_instances TO dms_app, dms_worker;
GRANT INSERT ON workflow_instances TO dms_app;
GRANT SELECT, INSERT, UPDATE (state, ended_at, escalated_at, missing) ON workflow_steps TO dms_app, dms_worker;
GRANT SELECT, INSERT, UPDATE (state, comment, ended_at) ON workflow_tasks TO dms_app, dms_worker;
GRANT SELECT, INSERT ON workflow_events TO dms_app, dms_worker;
GRANT SELECT, INSERT, DELETE ON workflow_timers TO dms_app, dms_worker;
GRANT UPDATE (fires_at, attempts) ON workflow_timers TO dms_worker;
GRANT SELECT, INSERT, UPDATE, DELETE ON absences TO dms_app;
GRANT SELECT ON absences TO dms_worker;

-- The worker finds out who comes next when a timer ends.
CREATE POLICY worker_isolation ON users TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY worker_isolation ON department_members TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY worker_isolation ON group_members TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY worker_isolation ON roles TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY worker_isolation ON role_permissions TO dms_worker USING (tenant_id = current_tenant_id());
CREATE POLICY worker_isolation ON role_grants TO dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT (tenant_id, id, status) ON users TO dms_worker;
GRANT SELECT ON department_members, group_members, roles, role_permissions, role_grants TO dms_worker;

-- The timers that have ended, of all active tenants, the oldest first.
CREATE FUNCTION workflow_timers_due(most integer) RETURNS TABLE (tenant uuid, instance uuid, step uuid)
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        SELECT t.tenant_id, t.instance_id, t.step_id FROM public.workflow_timers t
        JOIN public.tenants n ON n.id = t.tenant_id AND n.status = 'active'
        WHERE t.fires_at <= now() ORDER BY t.fires_at LIMIT most
    $$;
REVOKE EXECUTE ON FUNCTION workflow_timers_due(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workflow_timers_due(integer) TO dms_worker;

-- +goose Down
DROP FUNCTION workflow_timers_due(integer);
DROP POLICY worker_isolation ON users;
DROP POLICY worker_isolation ON department_members;
DROP POLICY worker_isolation ON group_members;
DROP POLICY worker_isolation ON roles;
DROP POLICY worker_isolation ON role_permissions;
DROP POLICY worker_isolation ON role_grants;
REVOKE ALL ON users, department_members, group_members, roles, role_permissions, role_grants FROM dms_worker;
REVOKE ALL (tenant_id, id, status) ON users FROM dms_worker;
DROP TABLE absences, workflow_timers, workflow_events, workflow_tasks, workflow_steps, workflow_instances;
ALTER TABLE workflow_templates DROP CONSTRAINT workflow_templates_current_version;
DROP TABLE workflow_template_versions, workflow_templates;
