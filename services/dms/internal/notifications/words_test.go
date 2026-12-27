package notifications

import (
	"strings"
	"testing"
	"uuid"
)

func TestWords(t *testing.T) {
	id := uuid.NewV7()
	base := facts{number: "2026-1", title: "Lease", document: &id, about: &id, tenant: "Acme", url: func(p string) string { return "https://acme.dms.example" + p }}
	for _, c := range []struct {
		change        func(*facts)
		subject, text string
	}{
		{func(f *facts) { f.kind, f.task, f.step, f.due = Task, "approve", "Legal check", "3 January 2027" }, "To approve: 2026-1 Lease", "Due on: 3 January 2027"},
		{func(f *facts) { f.kind, f.task, f.title = Task, "review", "" }, "To review: 2026-1", "Document: 2026-1\r\n"},
		{func(f *facts) { f.kind, f.task, f.escalated = Task, "approve", true }, "To approve: 2026-1 Lease", "others have not answered"},
		{func(f *facts) { f.kind, f.task = Task, "correct" }, "To correct: 2026-1 Lease", "sent back to you"},
		{func(f *facts) { f.kind, f.task = Overdue, "approve" }, "Overdue, to approve: 2026-1 Lease", "This is overdue. Please approve"},
		{func(f *facts) { f.kind = Overdue }, "Overdue: 2026-1 Lease", "An answer about this document is overdue"},
		{func(f *facts) { f.kind, f.document = Ending, nil }, "Retention periods end soon", "https://acme.dms.example/documents?place=ending\r\n"},
		{func(f *facts) { f.kind, f.document = EndingOwn, nil }, "Retention periods of your documents end soon", "/documents?place=my-ending"},
		{func(f *facts) { f.kind, f.document = Destruction, nil }, "To approve: destroy documents", "https://acme.dms.example/retention/destruction/" + id.String()},
		{func(f *facts) { f.kind, f.document, f.state = DestructionAnswer, nil, "rejected" }, "Rejected: destroy documents", "They stay."},
		{func(f *facts) { f.kind, f.document, f.destroyed = DestructionOwn, nil, "3 January 2027" }, "Documents of yours will be destroyed", "not before 3 January 2027."},
		{func(f *facts) { f.kind = Stuck }, "Nobody found: 2026-1 Lease", "https://acme.dms.example/workflows/" + id.String()},
		{func(f *facts) { f.kind = Comment }, "New comment: 2026-1 Lease", "Somebody has written a comment"},
		{func(f *facts) { f.kind, f.state = Finished, "rejected" }, "Rejected: 2026-1 Lease", "has ended: rejected.\r\n"},
		{func(f *facts) { f.kind, f.state, f.title = Finished, "approved", strings.Repeat("ä", 500) }, "Approved: 2026-1 " + strings.Repeat("ä", 132) + "…", strings.Repeat("ä", 500)},
	} {
		f := base
		c.change(&f)
		if subject, text := f.words(); subject != c.subject || !strings.Contains(text, c.text) || !strings.Contains(text, "https://acme.dms.example/messages") {
			t.Errorf("%s\n%s", subject, text)
		}
	}
}

func TestWordsAboutShares(t *testing.T) {
	url := func(p string) string { return "https://acme.dms.example" + p }
	id := uuid.NewV7()
	one := sharedDocument{id, "2026-1", "Lease", "Ada"}
	subject, text := wordsAboutShares([]sharedDocument{one}, "Acme", url)
	if subject != "Shared with you: 2026-1 Lease" || !strings.Contains(text, "Ada has shared") || !strings.Contains(text, "https://acme.dms.example/documents/"+id.String()+"\r\n") {
		t.Errorf("%s\n%s", subject, text)
	}
	if subject, _ := wordsAboutShares([]sharedDocument{{id, "2026-1", strings.Repeat("ä", 500), "Ada"}}, "Acme", url); len([]rune(subject)) != longestSubject {
		t.Error(subject)
	}
	many := []sharedDocument{one, {id, "2026-2", "", "Ben"}}
	subject, text = wordsAboutShares(many, "Acme", url)
	if subject != "2 documents were shared with you" || !strings.Contains(text, "- 2026-1 Lease, by Ada\r\n- 2026-2, by Ben\r\n\r\nOpen it: https://acme.dms.example/documents?place=shared\r\n") {
		t.Errorf("%s\n%s", subject, text)
	}
	for len(many) < 25 {
		many = append(many, one)
	}
	if _, text = wordsAboutShares(many, "Acme", url); strings.Count(text, "\r\n- ") != mostNamed+1 || !strings.Contains(text, "- and 5 more\r\n") {
		t.Error(text)
	}
}
