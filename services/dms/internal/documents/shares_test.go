package documents_test

import (
	"testing"
	"time"
	"uuid"
)

func TestShares(t *testing.T) {
	s := start(t)
	a, other := s.tenant("acme"), s.tenant("other")
	sales := a.department("Sales", "", nil)
	owner, ben, eve := a.person("owner"), a.person("Ben"), a.person("eve")
	a.grant(a.role("documents.create"), owner, nil, "allow")
	group := a.group(eve)
	id, _ := owner.document("Plan", nil, "confidential")
	owner.document("Other", nil, "internal")
	path := "/documents/" + id + "/shares"
	list := func() []any { return owner.want("200", "GET", path, nil)["shares"].([]any) }
	day := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)

	for _, wrong := range []obj{
		{}, {"user_id": ben.id, "group_id": group}, {"user_id": owner.id}, {"user_id": uuid.NewV7()}, {"user_id": other.admin.id}, {"group_id": uuid.NewV7()},
		{"group_id": other.group()}, {"department_id": other.department("x", "", nil)}, {"user_id": ben.id, "expires_at": time.Now().Add(-time.Minute)},
	} {
		owner.want("400", "POST", path, wrong)
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("shares: %v", got)
	}

	// The same person again changes the share instead of adding one.
	owner.want("204", "POST", path, obj{"user_id": ben.id, "can_edit": true})
	owner.want("204", "POST", path, obj{"user_id": ben.id, "expires_at": day})
	owner.want("204", "POST", path, obj{"group_id": group})
	owner.want("204", "POST", path, obj{"department_id": sales})
	got := list()
	if len(got) != 3 {
		t.Fatalf("shares: %v", got)
	}
	first := got[1].(obj) // ordered by name, and the group is called after its ID
	if first["kind"] != "user" || first["with"].(obj)["name"] != "Ben" || first["can_edit"] != false || first["expires_at"] != day.Format(time.RFC3339) || first["created_by"].(obj)["name"] != "owner" {
		t.Errorf("first: %v", first)
	}
	if got[0].(obj)["kind"] != "group" || got[2].(obj)["kind"] != "department" || got[2].(obj)["with"].(obj)["name"] != "Sales" {
		t.Errorf("others: %v", got)
	}
	for who, want := range map[string][2]string{"owner": {"", "Plan"}, "ben": {"Plan", ""}, "eve": {"Plan", ""}, "admin": {"", ""}} {
		p := map[string]person{"owner": owner, "ben": ben, "eve": eve, "admin": a.admin}[who]
		if with, by := p.titles("?shared=with_me"), p.titles("?shared=by_me"); with != want[0] || by != want[1] {
			t.Errorf("%s: with %q, by %q", who, with, by)
		}
	}

	// In the trash the shares are asleep.
	owner.want("204", "DELETE", "/documents/"+id, nil)
	ben.want("404", "GET", "/documents/"+id, nil)
	owner.want("409", "POST", path, obj{"user_id": eve.id})
	owner.want("204", "POST", "/documents/"+id+"/restore", nil)
	ben.want("200", "GET", "/documents/"+id, nil)

	// The end of a share counts at once, and it is gone from every list.
	s.db.Exec(t, `UPDATE document_shares SET expires_at = now() WHERE user_id = $1`, ben.id.String())
	ben.want("404", "GET", "/documents/"+id, nil)
	if got := list(); len(got) != 2 || ben.titles("?shared=with_me") != "" {
		t.Errorf("after the end: %v", got)
	}
	for _, sh := range list() {
		owner.want("204", "DELETE", path+"/"+sh.(obj)["id"].(string), nil)
		owner.want("404", "DELETE", path+"/"+sh.(obj)["id"].(string), nil)
	}
	eve.want("404", "GET", "/documents/"+id, nil)
	if owner.titles("?shared=by_me") != "" {
		t.Error("nothing is shared any more")
	}

	// A share of another document cannot be ended through this one.
	second, _ := owner.document("Second", nil, "internal")
	owner.want("204", "POST", "/documents/"+second+"/shares", obj{"user_id": eve.id})
	foreign := owner.want("200", "GET", "/documents/"+second+"/shares", nil)["shares"].([]any)[0].(obj)["id"].(string)
	owner.want("404", "DELETE", path+"/"+foreign, nil)
	eve.want("200", "GET", "/documents/"+second, nil)

	// Whoever becomes the owner and gives the document away keeps no old share.
	owner.want("204", "POST", path, obj{"user_id": ben.id, "can_edit": true})
	revision := func() int { return s.db.Count(t, `SELECT revision FROM documents WHERE id = $1`, id) }
	owner.want("204", "PATCH", "/documents/"+id, obj{"revision": revision(), "owner_id": ben.id})
	ben.want("204", "PATCH", "/documents/"+id, obj{"revision": revision(), "owner_id": eve.id})
	ben.want("404", "GET", "/documents/"+id, nil)

	// The owner's own documents are not "shared with me", even through a group.
	eve.want("204", "POST", path, obj{"group_id": group})
	if got := eve.titles("?shared=with_me"); got != "Second" {
		t.Errorf("shared with the owner: %s", got)
	}

	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document.shared' AND resource_id = $1`, id); n != 6 {
		t.Errorf("%d entries for sharing", n)
	}
	if n := s.db.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'document.unshared' AND details ->> 'group_id' = $1`, group); n != 1 {
		t.Errorf("%d entries for ending the share of the group", n)
	}

	s.db.Exec(t, `UPDATE users SET status = 'disabled' WHERE id = $1`, ben.id.String())
	eve.want("400", "POST", path, obj{"user_id": ben.id})
}

func TestSharesHaveALimit(t *testing.T) {
	s := start(t)
	a := s.tenant("acme")
	s.db.Exec(t, `INSERT INTO groups (id, tenant_id, name) SELECT gen_random_uuid(), $1, 'g' || n FROM generate_series(1, 199) n`, a.id.String())
	var people []person // made first, so that the requests really come together
	for range 8 {
		people = append(people, a.person(uuid.NewV7().String()))
	}
	for range 5 {
		id, _ := a.admin.document("Plan", nil, "internal")
		s.db.Exec(t, `INSERT INTO document_shares (id, tenant_id, document_id, group_id, can_edit, created_by) SELECT gen_random_uuid(), $1, $2, id, false, $3 FROM groups`, a.id.String(), id, a.admin.id.String())
		results := make(chan int)
		for _, p := range people {
			go func() { results <- a.admin.send("POST", "/documents/"+id+"/shares", obj{"user_id": p.id}).Code }()
		}
		codes := map[int]int{}
		for range people {
			codes[<-results]++
		}
		if codes[204] != 1 || codes[409] != len(people)-1 {
			t.Errorf("answers: %v", codes)
		}
	}
}
