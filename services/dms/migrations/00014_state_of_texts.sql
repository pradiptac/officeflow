-- +goose Up

-- People see on a document whether the search knows the text of its file. The API can read
-- this state, but never the text: that only leaves the database for the search index.
CREATE POLICY state_for_api ON file_texts FOR SELECT TO dms_app USING (tenant_id = current_tenant_id());
GRANT SELECT (tenant_id, file_id, state, incomplete, problem) ON file_texts TO dms_app;

-- +goose Down
REVOKE SELECT (tenant_id, file_id, state, incomplete, problem) ON file_texts FROM dms_app;
DROP POLICY state_for_api ON file_texts;
