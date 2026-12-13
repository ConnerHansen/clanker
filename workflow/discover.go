package workflow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DiscoveredWorkflow is one workflow document found on disk. Name is the
// filename stem (the argument to `/workflow <name>`); Doc is the parsed and
// validated document, nil when the file is unusable. Diagnostics carries the
// problems (parse error, validation errors, collision).
type DiscoveredWorkflow struct {
	Name        string
	Title       string
	Path        string
	Doc         *Workflow
	Diagnostics []string
}

// ValidName reports whether a filename stem is usable as a workflow name.
func ValidName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "/\\ ")
}

// LoadWorkflowFile reads, parses and structurally validates one workflow JSON
// document. Invalid/unreadable docs are returned with Doc == nil and reasons
// in Diagnostics — callers decide what to do with them.
func LoadWorkflowFile(path string) *DiscoveredWorkflow {
	base := filepath.Base(path)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	d := &DiscoveredWorkflow{Name: stem, Title: stem, Path: path}

	b, err := os.ReadFile(path)
	if err != nil {
		d.Diagnostics = append(d.Diagnostics, fmt.Sprintf("workflow %q: %v", path, err))
		return d
	}

	var wf Workflow
	if err := json.Unmarshal(b, &wf); err != nil {
		d.Diagnostics = append(d.Diagnostics, fmt.Sprintf("workflow %q: %v", path, err))
		return d
	}
	res := Validate(&wf)
	if !res.OK() {
		d.Diagnostics = append(d.Diagnostics, res.SortedErrors()...)
		return d
	}
	if wf.Name == "" && wf.ID == "" {
		d.Title = stem
	} else if wf.Name != "" {
		d.Title = wf.Name
	} else {
		d.Title = wf.ID
	}
	if wf.ID == "" {
		wf.ID = stem
	}
	if wf.Name == "" {
		wf.Name = stem
	}
	d.Doc = &wf
	return d
}

// ScanWorkflows collects one layer's workflow files: every direct child of
// dir with a .json extension and no leading dot. Name collisions within the
// layer reject ALL colliding files (reported once with the count). Malformed
// files are kept — their Diagnostics carry the reason — but never reach a
// roster's name-set via MergeWorkflows' caller (use Usable() to filter).
func ScanWorkflows(dir string) []*DiscoveredWorkflow {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // missing workflows dir: fine
	}
	var loaded []*DiscoveredWorkflow
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		wf := LoadWorkflowFile(path)
		if wf.Doc != nil || len(wf.Diagnostics) > 0 {
			loaded = append(loaded, wf)
		}
	}
	counts := map[string]int{}
	for _, wf := range loaded {
		counts[wf.Name]++
	}
	reported := map[string]bool{}
	var kept []*DiscoveredWorkflow
	for _, wf := range loaded {
		if counts[wf.Name] > 1 {
			if !reported[wf.Name] {
				reported[wf.Name] = true
				wf.Diagnostics = append(wf.Diagnostics,
					fmt.Sprintf("workflow name collision: %q claimed by %d files; none of them is loaded", wf.Name, counts[wf.Name]))
			}
			// A colliding file is never usable even if its own doc was valid.
			wf.Doc = nil
			kept = append(kept, wf)
			continue
		}
		kept = append(kept, wf)
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
	return kept
}

// MergeWorkflows merges two discovered rosters by name (local shadows global)
// and returns them in first-seen order. Diagnostics carry each file's problems.
func MergeWorkflows(global, local []*DiscoveredWorkflow) []*DiscoveredWorkflow {
	byName := map[string]*DiscoveredWorkflow{}
	var order []string
	for _, list := range [][]*DiscoveredWorkflow{global, local} {
		for _, wf := range list {
			if _, ok := byName[wf.Name]; !ok {
				order = append(order, wf.Name)
			}
			byName[wf.Name] = wf
		}
	}
	out := make([]*DiscoveredWorkflow, 0, len(order))
	for _, name := range order {
		if wf := byName[name]; wf != nil {
			out = append(out, wf)
		}
	}
	return out
}

// Usable reports whether this workflow is a runnable doc.
func (d *DiscoveredWorkflow) Usable() bool {
	return d != nil && d.Doc != nil
}

// FindWorkflow returns a usable workflow by name (case-insensitive), or nil.
func FindWorkflow(roster []*DiscoveredWorkflow, name string) *DiscoveredWorkflow {
	lower := strings.ToLower(name)
	for _, wf := range roster {
		if wf.Usable() && strings.ToLower(wf.Name) == lower {
			return wf
		}
	}
	return nil
}

