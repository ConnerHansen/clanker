package workflow

import (
	"os"
	"path/filepath"
	"testing"
)

const validDocJSON = `{
  "id": "smoke",
  "name": "Smoke",
  "auto_approve": true,
  "executor": {"language": "bash"},
  "root": {
    "type": "sequence",
    "children": [
      {"type": "state", "id": "a", "kind": "argv", "command": ["bash", "-c", "echo a"], "env": ["PATH=/usr/bin:/bin"]}
    ]
  }
}`

const invalidDocJSON = `{
  "id": "bad",
  "auto_approve": true,
  "executor": {"language": "bash"},
  "root": {
    "type": "sequence",
    "children": [
      {"type": "state", "id": "a", "kind": "argv", "command": ["bash"]}
    ]
  }
}`

func TestLoadWorkflowFileValid(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "smoke.json")
	if err := os.WriteFile(p, []byte(validDocJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	d := LoadWorkflowFile(p)
	if d.Doc == nil {
		t.Fatalf("expected a valid doc, got diagnostics: %v", d.Diagnostics)
	}
	if d.Name != "smoke" {
		t.Errorf("Name = %q, want smoke", d.Name)
	}
	if d.Title != "Smoke" {
		t.Errorf("Title = %q, want Smoke", d.Title)
	}
	if d.Doc.ID != "smoke" {
		t.Errorf("Doc.ID = %q, want smoke", d.Doc.ID)
	}
}

func TestLoadWorkflowFileValidationError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bad.json")
	// Missing env: argv states require at least a PATH-ish passthrough? No —
	// validation only warns. Instead, make a structurally invalid document:
	// an argv state with no command.
	if err := os.WriteFile(p, []byte(`{"id":"bad","auto_approve":true,"root":{"type":"sequence","children":[{"type":"state","id":"a","kind":"argv","command":[]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	d := LoadWorkflowFile(p)
	if d.Doc != nil {
		t.Fatalf("expected invalid doc, got a valid one: %+v", d.Doc)
	}
	if len(d.Diagnostics) == 0 {
		t.Errorf("expected diagnostics, got none")
	}
}

func TestLoadWorkflowFileMalformedJSON(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := LoadWorkflowFile(p)
	if d.Doc != nil {
		t.Fatalf("expected invalid doc")
	}
	if len(d.Diagnostics) == 0 {
		t.Errorf("expected parse error diagnostic")
	}
}

func TestScanWorkflowsLayer(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "alpha.json"), []byte(validDocJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "beta.json"), []byte(validDocJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	// A malformed file: reported but never usable.
	if err := os.WriteFile(filepath.Join(wfDir, "broken.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := ScanWorkflows(wfDir)
	byName := map[string]*DiscoveredWorkflow{}
	for _, wf := range got {
		byName[wf.Name] = wf
	}
	// Alpha and beta both claim the "smoke" ID/stem collision? Stems differ
	// (alpha/beta) so they both survive; the broken file carries diagnostics.
	if len(got) < 2 {
		t.Fatalf("expected >= 2 workflows, got %d: %v", len(got), got)
	}
	if wf, ok := byName["broken"]; !ok || wf.Doc != nil {
		t.Errorf("broken: expected diagnostics and no doc, got %+v", wf)
	}
}

func TestFindWorkflowCaseInsensitive(t *testing.T) {
	roster := []*DiscoveredWorkflow{
		{Name: "Alpha", Doc: &Workflow{ID: "a"}},
	}
	if got := FindWorkflow(roster, "alpha"); got == nil {
		t.Errorf("expected to find alpha (case-insensitive)")
	}
	if got := FindWorkflow(roster, "BETA"); got != nil {
		t.Errorf("expected nil for missing BETA, got %+v", got)
	}
}

func TestMergeWorkflowsLocalShadowsGlobal(t *testing.T) {
	g := []*DiscoveredWorkflow{
		{Name: "a", Doc: &Workflow{ID: "a-global"}},
		{Name: "c", Doc: &Workflow{ID: "c-global"}},
	}
	l := []*DiscoveredWorkflow{
		{Name: "a", Doc: &Workflow{ID: "a-local"}},
		{Name: "b", Doc: &Workflow{ID: "b-local"}},
	}
	merged := MergeWorkflows(g, l)
	byName := map[string]string{}
	for _, wf := range merged {
		byName[wf.Name] = wf.Doc.ID
	}
	if byName["a"] != "a-local" {
		t.Errorf("local should shadow global for a, got %q", byName["a"])
	}
	if byName["b"] != "b-local" {
		t.Errorf("expected new local b, got %q", byName["b"])
	}
	if byName["c"] != "c-global" {
		t.Errorf("expected global c, got %q", byName["c"])
	}
}
