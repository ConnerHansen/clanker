package agent

import (
	"encoding/json"
	"log"
	"strconv"
	"sync"
)

// prompts.go is the shared plumbing behind every blocking UI prompt — today
// permission approvals and system-ask questions, tomorrow any other prompt a
// tool or hook wants to surface. Multiple requests from concurrent agents
// (main + subagents) queue in the registry; each entry carries its owning
// agent ID so a kill can auto-resolve the right ones.
//
// Result delivery is FIRST-RESPONSE-WINS: the entry is removed from the
// registry under lock before the result is sent, so exactly one resolver can
// ever unblock the waiting tool goroutine; racing resolvers are dropped with
// a log line.

type PromptKind string

const (
	PromptPermission PromptKind = "permission"
	PromptAsk        PromptKind = "ask"
)

type pendingPrompt struct {
	Kind    PromptKind
	AgentID string
	Result  chan any
}

var (
	promptMu  sync.Mutex
	prompts   = make(map[string]*pendingPrompt)
	idCounter int
)

func nextPromptID(kind PromptKind) string {
	promptMu.Lock()
	defer promptMu.Unlock()
	idCounter++
	return string(kind) + "-" + strconv.Itoa(idCounter)
}

// presentPrompt registers the pending entry, emits the payload on the UI
// channel, and returns the result channel the caller blocks on.
// agentID identifies the owning run (empty for the main runtime); it is stored
// with the entry so kill paths can resolve only that agent's prompts.
func presentPrompt(kind PromptKind, id string, agentID string, channel chan any, payload any) <-chan any {
	entry := &pendingPrompt{Kind: kind, AgentID: agentID, Result: make(chan any, 1)}

	promptMu.Lock()
	if _, dup := prompts[id]; dup {
		promptMu.Unlock()
		log.Printf("prompt %s (%s): duplicate id ignored", id, kind)
		// Nothing registered: return a channel no one will ever send on so the
		// caller blocks visibly instead of silently continuing.
		return make(chan any)
	}
	prompts[id] = entry
	promptMu.Unlock()

	respondState(channel, "waiting")
	channel <- payload
	log.Printf("prompt %s (%s): waiting for UI response", id, kind)
	return entry.Result
}

// deliverPromptResult resolves one pending prompt with its final result.
// First delivery wins: the entry is removed under lock before the send, so a
// racing second resolver finds nothing and is dropped here instead of
// double-resolving or re-using the prompt. Returns whether this call won.
func deliverPromptResult(kind PromptKind, id string, result any) bool {
	promptMu.Lock()
	entry, ok := prompts[id]
	if !ok || entry.Kind != kind {
		promptMu.Unlock()
		log.Printf("prompt %s (%s): no pending request to resolve", id, kind)
		return false
	}
	delete(prompts, id)
	promptMu.Unlock()

	entry.Result <- result // buffered (1) with a single winner sender: cannot block
	return true
}

// resolveAgentPrompts delivers result to every pending prompt owned by agentID
// (without blocking the caller on each delivery). Used by subagent kill to
// unblock a run stuck on a permission/ask prompt. Returns the number resolved.
func resolveAgentPrompts(agentID string, resultFn func(kind PromptKind) (any, bool)) int {
	promptMu.Lock()
	ids := make([]string, 0)
	for id, entry := range prompts {
		if entry.AgentID == agentID {
			ids = append(ids, id)
		}
	}
	promptMu.Unlock()

	n := 0
	for _, id := range ids {
		// Re-check and resolve per kind so the right envelope is sent.
		promptMu.Lock()
		entry, ok := prompts[id]
		promptMu.Unlock()
		if !ok {
			continue
		}
		res, deliver := resultFn(entry.Kind)
		if !deliver {
			continue
		}
		if deliverPromptResult(entry.Kind, id, res) {
			n++
		}
	}
	if n > 0 {
		log.Printf("agent %s: resolved %d pending prompt(s)", agentID, n)
	}
	return n
}

// Resolve entry points (exported for UI backends: TUI, Wails app). All prompt
// exits live here so the registry has a single surface.

func ResolvePermission(id string, allowed bool) {
	if deliverPromptResult(PromptPermission, id, allowed) {
		log.Printf("permission %s: resolved (allowed=%v)", id, allowed)
	}
}

func ResolveAsk(id string, answers map[string]string) {
	out := askSuccessEnvelope(answers)
	if deliverPromptResult(PromptAsk, id, out) {
		log.Printf("system-ask: request %s resolved with %d answer(s)", id, len(answers))
	}
}

func CancelAsk(id string) {
	if deliverPromptResult(PromptAsk, id, askCancelledEnvelope()) {
		log.Printf("system-ask: request %s cancelled", id)
	}
}

// Result envelopes (ask kind): the exact JSON strings the tool layer hands to
// the model. Kept in one place so every UI backend produces identical output.

func askSuccessEnvelope(answers map[string]string) string {
	out, err := json.Marshal(map[string]any{
		"status":  "success",
		"answers": answers,
	})
	if err != nil {
		log.Printf("system-ask: failed to encode answers: %v", err)
		return `{"status":"error","error":"failed to encode answers"}`
	}
	return string(out)
}

func askCancelledEnvelope() string {
	return `{"status":"cancelled"}`
}

