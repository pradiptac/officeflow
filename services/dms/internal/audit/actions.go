package audit

import "slices"

// Group is a part of the log that people look for.
type Group struct {
	Name    string
	Actions []string
}

// Groups lists every action that is written. Tests fail if one is missing, because then
// nobody could look for it and the website would not know how to say it.
var Groups = []Group{
	{"access", []string{"user.login", "user.logout", "user.session_ended"}},
	{"people", []string{
		"user.invited", "user.enabled", "user.disabled",
		"role.created", "role.changed", "role.deleted", "role.granted", "role.revoked",
		"group.created", "group.changed", "group.deleted", "group.member_added", "group.member_removed",
		"department.created", "department.changed", "department.deleted", "department.member_set", "department.member_removed",
		"absence.set", "absence.ended",
	}},
	{"documents", []string{
		"document.registered", "document.version_added", "document.changed", "document.moved", "document.trashed", "document.restored",
		"document.read", "document.previewed", "document.downloaded", "document.commented", "document.comment_removed",
		"folder.created", "folder.changed", "folder.deleted",
	}},
	{"sharing", []string{
		"document.shared", "document.unshared",
		"external_link.created", "external_link.revoked", "external_link.opened", "external_link.read", "external_link.viewed", "external_link.downloaded",
	}},
	{"workflows", []string{
		"workflow.started", "workflow.step_started", "workflow.way_chosen", "workflow.waiting", "workflow.wait_over", "workflow.step_done",
		"workflow.task_approved", "workflow.task_reviewed", "workflow.task_rejected", "workflow.task_returned", "workflow.task_corrected", "workflow.sent_back",
		"workflow.overdue", "workflow.escalated", "workflow.reassigned", "workflow.person_added", "workflow.finished", "workflow.cancelled",
	}},
	{"retention", []string{
		"document.archived", "document.unarchived", "document.retention_set", "document.hold_placed", "document.hold_ended",
		"retention.rule_created", "retention.rule_changed", "retention.rule_given", "department.retention_set",
		"legal_hold.created", "legal_hold.released",
	}},
	{"destruction", []string{
		"destruction.requested", "destruction.approved", "destruction.rejected", "destruction.cancelled",
		"document.destruction_begun", "document.destruction_refused", "document.destroyed", "file.destruction_confirmed",
	}},
	{"settings", []string{
		"template.created", "template.changed", "template.published", "template.deleted",
		"workflow_template.created", "workflow_template.changed", "workflow_template.published", "workflow_template.deleted",
		"tag.created", "tag.changed", "tag.deleted", "tag.merged",
		"document_settings.changed", "external_link_settings.changed",
	}},
	{"operation", []string{
		"audit.exported",
		"file.stored", "upload.infected", "upload.unchecked", "upload.quarantine_ended",
		"storage.missing", "storage.changed", "storage.unknown",
		"files.connected", "files.limits_changed", "files.check_requested", "files.reread_requested", "search.reindex_requested",
		"tenant.created", "tenant.activated", "tenant.suspended", "tenant.renamed", "tenant.setup_continued", "tenant.setup_stopped", "tenant.invitation_repeated", "tenant.subscription_changed",
	}},
}

// Actions returns the actions of a group, or the action itself if it has this name, or nil.
func Actions(name string) []string {
	for _, g := range Groups {
		if g.Name == name {
			return g.Actions
		}
		if slices.Contains(g.Actions, name) {
			return []string{name}
		}
	}
	return nil
}
