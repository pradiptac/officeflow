-- +goose Up

CREATE TABLE departments (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants (id),
    parent_id  uuid, -- empty at the top
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, parent_id) REFERENCES departments (tenant_id, id),
    CHECK (parent_id <> id)
);
CREATE UNIQUE INDEX departments_name ON departments (tenant_id, parent_id, lower(name)) NULLS NOT DISTINCT;

CREATE TABLE department_members (
    tenant_id     uuid NOT NULL,
    department_id uuid NOT NULL,
    user_id       uuid NOT NULL,
    manager       boolean NOT NULL DEFAULT false, -- may manage this department and those below it
    PRIMARY KEY (tenant_id, department_id, user_id),
    CONSTRAINT department_members_department FOREIGN KEY (tenant_id, department_id) REFERENCES departments (tenant_id, id),
    CONSTRAINT department_members_user FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id)
);
CREATE INDEX department_members_by_user ON department_members (tenant_id, user_id);

CREATE TABLE groups (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants (id),
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX groups_name ON groups (tenant_id, lower(name));

CREATE TABLE group_members (
    tenant_id uuid NOT NULL,
    group_id  uuid NOT NULL,
    user_id   uuid NOT NULL,
    PRIMARY KEY (tenant_id, group_id, user_id),
    CONSTRAINT group_members_group FOREIGN KEY (tenant_id, group_id) REFERENCES groups (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT group_members_user FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id)
);
CREATE INDEX group_members_by_user ON group_members (tenant_id, user_id);

CREATE TABLE roles (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants (id),
    name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    administrator boolean NOT NULL DEFAULT false, -- built in: has every permission, also future ones
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX roles_name ON roles (tenant_id, lower(name));
CREATE UNIQUE INDEX roles_administrator ON roles (tenant_id) WHERE administrator;

CREATE TABLE role_permissions (
    tenant_id  uuid NOT NULL,
    role_id    uuid NOT NULL,
    permission text NOT NULL,
    PRIMARY KEY (tenant_id, role_id, permission),
    FOREIGN KEY (tenant_id, role_id) REFERENCES roles (tenant_id, id) ON DELETE CASCADE
);

-- Who has a role, where and until when. "deny" takes the permissions of the role away,
-- no matter what else allows them.
CREATE TABLE role_grants (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL,
    role_id       uuid NOT NULL,
    user_id       uuid,
    group_id      uuid,
    department_id uuid, -- this department and those below it; empty: whole tenant
    effect        text NOT NULL DEFAULT 'allow' CHECK (effect IN ('allow', 'deny')),
    expires_at    timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CHECK (num_nonnulls(user_id, group_id) = 1),
    CONSTRAINT role_grants_unique UNIQUE NULLS NOT DISTINCT (tenant_id, role_id, user_id, group_id, department_id, effect),
    CONSTRAINT role_grants_role FOREIGN KEY (tenant_id, role_id) REFERENCES roles (tenant_id, id),
    CONSTRAINT role_grants_user FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id),
    CONSTRAINT role_grants_group FOREIGN KEY (tenant_id, group_id) REFERENCES groups (tenant_id, id),
    CONSTRAINT role_grants_department FOREIGN KEY (tenant_id, department_id) REFERENCES departments (tenant_id, id)
);
CREATE INDEX role_grants_by_user ON role_grants (tenant_id, user_id);
CREATE INDEX role_grants_by_group ON role_grants (tenant_id, group_id);

ALTER TABLE departments ENABLE ROW LEVEL SECURITY;
ALTER TABLE department_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE groups ENABLE ROW LEVEL SECURITY;
ALTER TABLE group_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE roles ENABLE ROW LEVEL SECURITY;
ALTER TABLE role_permissions ENABLE ROW LEVEL SECURITY;
ALTER TABLE role_grants ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON departments TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON department_members TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON groups TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON group_members TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON roles TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON role_permissions TO dms_app USING (tenant_id = current_tenant_id());
CREATE POLICY tenant_isolation ON role_grants TO dms_app USING (tenant_id = current_tenant_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON departments, department_members, groups TO dms_app;
GRANT SELECT, INSERT, DELETE ON group_members, role_permissions, role_grants TO dms_app;
-- The DMS cannot create a second administrator role or turn a role into one.
GRANT SELECT, DELETE, INSERT (id, tenant_id, name), UPDATE (name, updated_at) ON roles TO dms_app;

-- Existing tenants: so far every user is a first administrator, invited by an operator.
INSERT INTO roles (id, tenant_id, name, administrator) SELECT gen_random_uuid(), id, 'Administrator', true FROM tenants;
INSERT INTO role_grants (id, tenant_id, role_id, user_id)
    SELECT gen_random_uuid(), u.tenant_id, r.id, u.id FROM users u JOIN roles r ON r.tenant_id = u.tenant_id;

-- +goose Down
DROP TABLE role_grants, role_permissions, roles, group_members, groups, department_members, departments;
