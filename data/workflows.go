package data

import (
	"fmt"
	"path/filepath"
	"sort"

	"clankerv2/workflow"
)

// ReloadResult summarizes an in-place workflow reload.
type WorkflowReloadResult struct {
	Added   []string
	Removed []string
	Updated []string
	Total   int
}

// loadWorkflowsLayer scans one layer's workflows directory using the workflow
// package's loader (parse + structural validation). Returns the raw roster
// (invalid docs included, with their diagnostics); the caller owns diagnostics.
func loadWorkflowsLayer(layerRoot string) []*workflow.DiscoveredWorkflow {
	wfDir := filepath.Join(layerRoot, "workflows")
	return workflow.ScanWorkflows(wfDir)
}

// collectWorkflowDiagnostics builds the top-level diagnostic list from a merged
// roster (whose entries carry their own per-file diagnostics). Returned as a
// fresh slice — do not mutate the roster.
func collectWorkflowDiagnostics(roster []*workflow.DiscoveredWorkflow) []string {
	var out []string
	for _, wf := range roster {
		for _, d := range wf.Diagnostics {
			out = append(out, fmt.Sprintf("workflow %s: %s", wf.Name, d))
		}
	}
	return out
}

// ReloadWorkflows re-scans both layers' workflows/ dirs and replaces the roster
// on cfg (local shadows global by name, like skills). Diagnostics are stored in
// cfg.WorkflowDiagnostics for the caller to flush. The returned diff covers the
// full roster.
func (cfg *AppConfig) ReloadWorkflows() *WorkflowReloadResult {
	if cfg == nil {
		return nil
	}
	oldByName := make(map[string]*workflow.DiscoveredWorkflow, len(cfg.Workflows))
	for _, wf := range cfg.Workflows {
		oldByName[wf.Name] = wf
	}

	cfg.WorkflowDiagnostics = nil
	cfg.Workflows = nil
	global := loadWorkflowsLayer(GlobalConfigDir())
	local := loadWorkflowsLayer(".clanker")
	merged := workflow.MergeWorkflows(global, local)
	cfg.Workflows = merged
	cfg.WorkflowDiagnostics = collectWorkflowDiagnostics(merged)

	res := &WorkflowReloadResult{}
	newByName := make(map[string]*workflow.DiscoveredWorkflow, len(merged))
	for _, wf := range merged {
		newByName[wf.Name] = wf
		old, ok := oldByName[wf.Name]
		if !ok {
			res.Added = append(res.Added, wf.Name)
			continue
		}
		if !sameWorkflows(old, wf) {
			res.Updated = append(res.Updated, wf.Name)
		}
	}
	for name := range oldByName {
		if _, ok := newByName[name]; !ok {
			res.Removed = append(res.Removed, name)
		}
	}
	// Sort the diff lists for stable output.
	sort.Strings(res.Added)
	sort.Strings(res.Removed)
	sort.Strings(res.Updated)
	res.Total = len(merged)
	return res
}

// sameWorkflows reports whether two roster entries carry the same doc and
// diagnostics — i.e. an "unchanged" entry is not listed as updated.
func sameWorkflows(a, b *workflow.DiscoveredWorkflow) bool {
	if a == nil || b == nil {
		return false
	}
	if a.Path != b.Path {
		return false
	}
	if a.Usable() != b.Usable() {
		return false
	}
	if len(a.Diagnostics) != len(b.Diagnostics) {
		return false
	}
	for i := range a.Diagnostics {
		if a.Diagnostics[i] != b.Diagnostics[i] {
			return false
		}
	}
	return true
}


