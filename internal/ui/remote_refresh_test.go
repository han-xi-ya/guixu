package ui

import (
	"strings"
	"testing"
)

func TestRemoteRefreshPreservesRowsAndIsolatesRequests(t *testing.T) {
	m := &Model{}
	pending := map[string]func(RemoteVersions){}
	m.SetRemoteLoader(func(id string, deliver func(RemoteVersions)) {
		if pending[id] != nil {
			t.Fatalf("started a duplicate request for %q", id)
		}
		pending[id] = deliver
	})
	complete := func(id string, result RemoteVersions) {
		t.Helper()
		deliver := pending[id]
		if deliver == nil {
			t.Fatalf("no request for %q", id)
		}
		delete(pending, id)
		deliver(result)
	}

	first := m.remoteVersions("first", false)
	m.remoteVersions("first", true)
	second := m.remoteVersions("second", false)
	if !first.loading || !second.loading {
		t.Fatal("both requests should be loading before either completes")
	}

	complete("second", RemoteVersions{FetchedAt: "10:30", Source: "second source"})
	if second.loading || !first.loading {
		t.Fatal("completion of the second request changed the first")
	}
	if got := (&VersionTable{FetchedAt: second.FetchedAt}).emptyText(); !strings.Contains(got, "上游没有任何版本记录") {
		t.Fatalf("successful empty list got wrong message: %q", got)
	}

	complete("first", RemoteVersions{FetchedAt: "10:29", Rows: []VersionRow{{Version: "1.0.0"}}})
	m.remoteVersions("first", false)
	if pending["first"] != nil {
		t.Fatal("reopening a loaded page started another request")
	}
	m.remoteVersions("first", true)
	if !first.loading || len(first.Rows) != 1 {
		t.Fatal("refresh dropped the last list before the result arrived")
	}
	complete("first", RemoteVersions{FetchErr: "offline"})
	if first.loading || first.FetchErr != "offline" || !first.FromCache ||
		first.FetchedAt != "10:29" || len(first.Rows) != 1 || first.Rows[0].Installable() {
		t.Fatalf("failed refresh did not preserve and mark the last list: %+v", first)
	}

	m.remoteVersions("first", true)
	complete("first", RemoteVersions{FetchedAt: "10:31", Rows: []VersionRow{{Version: "2.0.0"}}})
	if first.loading || first.FetchErr != "" || first.FromCache ||
		first.FetchedAt != "10:31" || len(first.Rows) != 1 || first.Rows[0].Version != "2.0.0" || !first.Rows[0].Installable() {
		t.Fatalf("successful retry did not replace stale data: %+v", first)
	}
}
