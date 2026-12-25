-- +goose Up

-- What people write about a document (ADR-031). It belongs to a version, but all are shown
-- together. Comments are never changed. When one is removed, its text is gone, and the
-- row stays to show that something was there.
CREATE TABLE document_comments (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL,
    document_id uuid NOT NULL,
    version     integer NOT NULL, -- the one that the author was looking at
    text        text NOT NULL,
    author_id   uuid NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    removed_at  timestamptz,
    removed_by  uuid,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, document_id) REFERENCES documents (tenant_id, id),
    CONSTRAINT document_comments_version FOREIGN KEY (tenant_id, document_id, version) REFERENCES document_versions (tenant_id, document_id, number),
    FOREIGN KEY (tenant_id, author_id) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, removed_by) REFERENCES users (tenant_id, id),
    CHECK ((removed_at IS NULL) = (removed_by IS NULL)),
    CHECK (CASE WHEN removed_at IS NULL THEN char_length(text) BETWEEN 1 AND 4000 ELSE text = '' END)
);
CREATE INDEX document_comments_by_document ON document_comments (tenant_id, document_id, id);

ALTER TABLE document_comments ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON document_comments TO dms_app, dms_worker USING (tenant_id = current_tenant_id());
GRANT SELECT, INSERT, UPDATE (text, removed_at, removed_by) ON document_comments TO dms_app;
GRANT SELECT (id, tenant_id, document_id, author_id, created_at, removed_at) ON document_comments TO dms_worker; -- not the text

-- Everybody who can see a document can read its comments. A share decides whether they can
-- also write some. Shares from before allow it.
ALTER TABLE document_shares ADD can_comment boolean NOT NULL DEFAULT true;
ALTER TABLE document_shares ADD CONSTRAINT document_shares_editors_comment CHECK (can_comment OR NOT can_edit);
GRANT UPDATE (can_comment) ON document_shares TO dms_app;

-- Messages can now be about a comment, and then about no workflow:
--   comment   others have written about their document, or where they have written too. It
--             stands for the comment and all that come until it is read.
ALTER TABLE notifications ADD comment_id uuid;
ALTER TABLE notifications ALTER instance_id DROP NOT NULL;
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('task', 'overdue', 'stuck', 'finished', 'comment'));
ALTER TABLE notifications ADD CONSTRAINT notifications_about CHECK (CASE kind WHEN 'comment' THEN comment_id IS NOT NULL AND instance_id IS NULL ELSE comment_id IS NULL AND instance_id IS NOT NULL END);
ALTER TABLE notifications ADD FOREIGN KEY (tenant_id, comment_id) REFERENCES document_comments (tenant_id, id);
ALTER TABLE notification_preferences ADD email_comments boolean NOT NULL DEFAULT true;
GRANT UPDATE (email_comments) ON notification_preferences TO dms_app;

-- +goose Down
DELETE FROM notification_emails e USING notifications n WHERE n.tenant_id = e.tenant_id AND n.id = e.notification_id AND n.kind = 'comment';
DELETE FROM notifications WHERE kind = 'comment';
ALTER TABLE notification_preferences DROP email_comments;
ALTER TABLE notifications DROP CONSTRAINT notifications_about, DROP CONSTRAINT notifications_kind_check, DROP comment_id;
ALTER TABLE notifications ALTER instance_id SET NOT NULL;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('task', 'overdue', 'stuck', 'finished'));
ALTER TABLE document_shares DROP can_comment;
DROP TABLE document_comments;
