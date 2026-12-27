-- People learn that a document was shared with them (ADR-053).

-- +goose Up
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task', 'overdue', 'stuck', 'finished', 'comment', 'ending', 'ending_own', 'destruction', 'destruction_answer', 'destruction_own', 'shared'));
ALTER TABLE notifications DROP CONSTRAINT notifications_about;
ALTER TABLE notifications ADD CONSTRAINT notifications_about CHECK (
    (document_id IS NOT NULL) = (kind IN ('task', 'overdue', 'stuck', 'finished', 'comment', 'shared'))
    AND (instance_id IS NOT NULL) = (kind IN ('task', 'overdue', 'stuck', 'finished'))
    AND (comment_id IS NOT NULL) = (kind = 'comment')
    AND (request_id IS NOT NULL) = (kind IN ('destruction', 'destruction_answer', 'destruction_own')));

-- The version before this one cannot read messages of the new kind. If somebody goes back to it
-- (ADR-047) it does not see them. This policy can go with the version after this one.
CREATE POLICY known_kinds ON notifications AS RESTRICTIVE FOR SELECT TO dms_app
    USING (kind <> 'shared' OR current_setting('dms.knows', true) = 'shared');

ALTER TABLE notification_preferences ADD email_shares boolean NOT NULL DEFAULT true;
GRANT UPDATE (email_shares) ON notification_preferences TO dms_app;

-- One email can stand for several shares. The others are "dropped" and say which one that is, so
-- that it still names them if it has to be written again.
ALTER TABLE notification_emails ADD sent_with uuid;
GRANT UPDATE (sent_with) ON notification_emails TO dms_worker;

-- +goose Down
DELETE FROM notification_emails e USING notifications n WHERE n.tenant_id = e.tenant_id AND n.id = e.notification_id AND n.kind = 'shared';
DELETE FROM notifications WHERE kind = 'shared';
ALTER TABLE notification_emails DROP sent_with;
ALTER TABLE notification_preferences DROP email_shares;
DROP POLICY known_kinds ON notifications;
ALTER TABLE notifications DROP CONSTRAINT notifications_about, DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check
    CHECK (kind IN ('task', 'overdue', 'stuck', 'finished', 'comment', 'ending', 'ending_own', 'destruction', 'destruction_answer', 'destruction_own'));
ALTER TABLE notifications ADD CONSTRAINT notifications_about CHECK (
    (document_id IS NOT NULL) = (kind IN ('task', 'overdue', 'stuck', 'finished', 'comment'))
    AND (instance_id IS NOT NULL) = (kind IN ('task', 'overdue', 'stuck', 'finished'))
    AND (comment_id IS NOT NULL) = (kind = 'comment')
    AND (request_id IS NOT NULL) = (kind IN ('destruction', 'destruction_answer', 'destruction_own')));
