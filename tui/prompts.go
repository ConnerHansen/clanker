package tui

import (
	"clankerv2/data"
)

// pendingPromptQueue is the ordered FIFO of blocking prompts awaiting a
// response. Subagents and the main agent both enqueue; the head is the only
// prompt the overlay renders and the only one resolvable via the key map.
// Each entry owns a small state machine so the queue can hold a permission, an
// ask form, or a stale (auto-resolved) entry without the UI desyncing.
type pendingPromptQueue struct {
	entries []pendingPromptEntry
}

type pendingPromptEntry struct {
	kind     promptEntryKind
	perm     *data.PermissionRequest
	ask      *AskState
	selected int // for permissions: 0 = Allow, 1 = Deny (default 0)
}

type promptEntryKind int

const (
	entryPermission promptEntryKind = iota
	entryAsk
)

func newPromptQueue() *pendingPromptQueue {
	return &pendingPromptQueue{}
}

func (q *pendingPromptQueue) len() int { return len(q.entries) }

func (q *pendingPromptQueue) head() *pendingPromptEntry {
	if len(q.entries) == 0 {
		return nil
	}
	return &q.entries[0]
}

func (q *pendingPromptQueue) pushPermission(req data.PermissionRequest) {
	q.ensure()
	q.entries = append(q.entries, pendingPromptEntry{kind: entryPermission, perm: &req, selected: 0})
}

func (q *pendingPromptQueue) pushAsk(req data.AskUserRequest) {
	q.ensure()
	q.entries = append(q.entries, pendingPromptEntry{kind: entryAsk, ask: newAskState(req), selected: 0})
}

func (q *pendingPromptQueue) ensure() *pendingPromptQueue {
	if q == nil {
		return newPromptQueue()
	}
	return q
}

// popHead drops the head entry. The caller owns resolving (and the resulting
// UI teardown); after the pop, the next entry becomes the head.
func (q *pendingPromptQueue) popHead() {
	if len(q.entries) == 0 {
		return
	}
	q.entries = q.entries[1:]
}

// removeByPermID drops the entry whose permission ID matches (used when an
// auto-resolve raced ahead of the user); returns whether anything was removed.
func (q *pendingPromptQueue) removeByPermID(id string) bool {
	for i, e := range q.entries {
		if e.kind == entryPermission && e.perm != nil && e.perm.ID == id {
			q.entries = append(q.entries[:i], q.entries[i+1:]...)
			return true
		}
	}
	return false
}

// removeByAskID drops the entry whose ask ID matches; returns whether removed.
func (q *pendingPromptQueue) removeByAskID(id string) bool {
	for i, e := range q.entries {
		if e.kind == entryAsk && e.ask != nil && e.ask.request != nil && e.ask.request.ID == id {
			q.entries = append(q.entries[:i], q.entries[i+1:]...)
			return true
		}
	}
	return false
}
