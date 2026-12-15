package tui

import (
	"testing"

	"clankerv2/data"
)

func TestPromptQueueFIFOOrder(t *testing.T) {
	q := newPromptQueue()
	q.pushPermission(data.PermissionRequest{ID: "p1", Tool: "a"})
	q.pushPermission(data.PermissionRequest{ID: "p2", Tool: "b"})
	q.pushAsk(data.AskUserRequest{ID: "a1", Questions: []data.AskUserQuestion{{ID: "q", Prompt: "t", Type: "select", Options: []data.AskOption{{Label: "x"}, {Label: "y"}}}}})

	if q.len() != 3 {
		t.Fatalf("len = %d, want 3", q.len())
	}
	if q.head().kind != entryPermission || q.head().perm.ID != "p1" {
		t.Fatalf("head = %+v, want p1", q.head())
	}
	q.popHead()
	if q.head().kind != entryPermission || q.head().perm.ID != "p2" {
		t.Fatalf("head = %+v, want p2", q.head())
	}
	q.popHead()
	if q.head().kind != entryAsk || q.head().ask.request.ID != "a1" {
		t.Fatalf("head = %+v, want a1", q.head())
	}
}

func TestPromptQueueRemoveByID(t *testing.T) {
	q := newPromptQueue()
	q.pushPermission(data.PermissionRequest{ID: "p1", Tool: "a"})
	q.pushPermission(data.PermissionRequest{ID: "p2", Tool: "b"})
	if !q.removeByPermID("p1") {
		t.Fatal("expected removeByPermID to hit p1")
	}
	if q.head().perm.ID != "p2" {
		t.Fatalf("head = %+v, want p2", q.head())
	}
	if q.removeByPermID("nope") {
		t.Fatal("removeByPermID should miss")
	}
}
