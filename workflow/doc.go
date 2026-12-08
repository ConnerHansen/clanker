// Package workflow implements the executable state-machine runner for
// declarative job definitions. A workflow is a tree of nodes — sequence,
// parallel, loop, state — executable by the harness without arbitrary
// embedded code (states are argv invocations, sandboxed code blocks,
// blocking model sub-agents, or human gates). The JSON document is the
// contract for the static mermaid diagram, the launch viewport, and the
// UI statusbar; it is validated structurally at launch.
package workflow

// Workflow is the JSON document describing one executable job.
type Workflow struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Executor    Executor  `json:"executor"`
	Run         RunConfig `json:"run"`
	AutoApprove bool      `json:"auto_approve,omitempty"`
	Root        *Node     `json:"root"`
}

// Language is the code-state language (node | python | bash | iex).
type Executor struct {
	Language string `json:"language"`
}

// RunConfig holds workflow-wide limits.
type RunConfig struct {
	TimeoutMs int64 `json:"timeout_ms,omitempty"`
}

// Node is one element of the workflow tree. Kind is the structural type
// ("sequence" | "parallel" | "loop" | "state"); per-kind field values are
// validated in validate.go. Distinct node kinds use disjoint fields; the
// flat struct keeps JSON parsing simple.
type Node struct {
	Type string          `json:"type"` // "sequence" | "parallel" | "loop" | "state"
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name,omitempty"`
	Body *Node           `json:"body,omitempty"`  // loop body (exactly one child)
	Root *Node           `json:"-"`               // internal: root back-pointer, never serialized
	Children []*Node     `json:"children,omitempty"` // sequence children, non-empty

	// Parallel-only
	Branches     []*Branch `json:"branches,omitempty"` // parallel lanes
	Join         string    `json:"join,omitempty"`     // "wait" (default) | "race"
	Outcomes     string    `json:"outcomes,omitempty"` // "fail_on_error" (default) | "any_success"
	AbortStrategy string   `json:"abort_strategy,omitempty"` // "greedy" (default) | "deferred"

	// Loop-only
	MaxIterations int    `json:"max_iterations,omitempty"` // default 1; -1 = infinite (warns)
	OnExhausted   string `json:"on_exhausted,omitempty"`   // sibling node id

	// Routing: sibling node id within the same enclosing sequence.
	OnError string `json:"on_error,omitempty"`

	// State-only
	Kind              string            `json:"kind,omitempty"` // "argv" | "code" | "model" | "gate"
	OutputKey         string            `json:"-"`               // outputs.<state_id>; ignored, derived
	TimeoutMs         int64             `json:"timeout_ms,omitempty"`
	Command          []string          `json:"command,omitempty"` // argv
	Inline           string            `json:"inline,omitempty"`  // code (single source; one of inline/file required)
	File             string            `json:"file,omitempty"`    // code (single source)
	Model            string            `json:"model,omitempty"`   // model: inherit (default) | <id> | <profile>
	Profile          string            `json:"profile,omitempty"` // model: reuse known subagent profile
	DisallowedTools  []string          `json:"disallowed_tools,omitempty"`
	Subkind          string            `json:"subkind,omitempty"`  // gate: "permission" | "ask"
	Prompt           string            `json:"prompt,omitempty"`   // gate: descriptor for permission / ask
	Questions        []GateQuestion    `json:"questions,omitempty"`// gate ask
	OptionsFrom      []string          `json:"options_from,omitempty"` // gate: outputs.<state_id> -> dynamic options
	OnApprove        string            `json:"on_approve,omitempty"`   // gate: sibling node id
	OnReject         string            `json:"on_reject,omitempty"`    // gate: sibling node id
	Input            []string          `json:"input,omitempty"`        // declared inputs: outputs.<state_id>
	Env              []string          `json:"env,omitempty"`          // passthrough allowlist (PATH, HOME, ...)
	Wrap             []string          `json:"wrap,omitempty"`         // hook argv run as wrap + -- + argv (default)
	FailureMode      string            `json:"failure_mode,omitempty"` // "abort_on_failure" (default) | "continue_on_failure"
}

// Branch is one parallel lane: an id plus a single body node (sequence,
// loop, state, or another parallel).
type Branch struct {
	ID   string `json:"id"`
	Body *Node  `json:"body"`
}

// GateQuestion is one question inside a gate-ask state. Type is
// "confirm" | "select" | "multi-select" | "free-response". Options are
// static labels; OptionsFrom pulls dynamic options from an earlier state's
// recorded output ("outputs.<state_id>").
type GateQuestion struct {
	ID           string   `json:"id"`
	Prompt       string   `json:"prompt"`
	Type         string   `json:"type"`
	Options      []string `json:"options,omitempty"`
	OptionsFrom  []string `json:"options_from,omitempty"`
	AllowFreeForm bool    `json:"allow_free_form,omitempty"`
}

// Node-type constants.
const (
	NodeSequence = "sequence"
	NodeParallel = "parallel"
	NodeLoop     = "loop"
	NodeState    = "state"
)

// State-kind constants.
const (
	KindArgv  = "argv"
	KindCode  = "code"
	KindModel = "model"
	KindGate  = "gate"
)

// Gate subkind constants.
const (
	GatePermission = "permission"
	GateAsk        = "ask"
)

// Parallel join constants.
const (
	JoinWait = "wait"
	JoinRace = "race"
)

// Parallel outcomes constants.
const (
	OutcomeFailOnError = "fail_on_error"
	OutcomeAnySuccess  = "any_success"
)

// Parallel abort strategy constants.
const (
	AbortGreedy   = "greedy"
	AbortDeferred = "deferred"
)

// Failure mode constants.
const (
	FailureAbortOnFailure    = "abort_on_failure"
	FailureContinueOnFailure = "continue_on_failure"
)

// Languages supported by the executor (code states).
const (
	LangNode   = "node"
	LangPython = "python"
	LangBash   = "bash"
	LangIEx    = "iex"
)
