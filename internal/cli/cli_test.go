package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func td(parts ...string) string {
	return filepath.Join(append([]string{"..", "..", "testdata", "repos"}, parts...)...)
}

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestExitCodes(t *testing.T) {
	cases := []struct {
		args []string
		want int
	}{
		{[]string{td("hardened")}, 0},
		{[]string{"--strict", td("hardened")}, 0},
		{[]string{td("push-publish")}, 1},
		{[]string{td("warnings-only")}, 0},
		{[]string{"--strict", td("warnings-only")}, 1},
		{[]string{td("warnings-only"), "--strict"}, 1}, // flag after the path
		{[]string{"--strict", "--disable", "PG002,PG003", td("warnings-only")}, 0},
		{[]string{"--disable", "PG001,PG006,PG002", td("push-publish")}, 0},
		{[]string{td("no-workflows")}, 0},
		{[]string{td("broken")}, 2},
		{[]string{"/definitely/not/here"}, 2},
		{[]string{"--format", "yaml", td("hardened")}, 2},
		{[]string{"--disable", "PG999", td("hardened")}, 2},
		{[]string{td("hardened"), td("push-publish")}, 2},
		{[]string{"--nope"}, 2},
		{[]string{"--version"}, 0},
		{[]string{"--list-rules"}, 0},
		{[]string{filepath.Join(td("push-publish"), ".github", "workflows")}, 1},
		{[]string{filepath.Join(td("push-publish"), ".github", "workflows", "publish.yml")}, 1},
	}
	for _, c := range cases {
		if got, _, _ := run(c.args...); got != c.want {
			t.Errorf("pubgate %v: exit %d, want %d", c.args, got, c.want)
		}
	}
}

func TestTextOutput(t *testing.T) {
	_, out, _ := run(td("push-publish"))
	for _, want := range []string{
		"workflows: 1",
		"publishing: pypi (.github/workflows/publish.yml, job build)",
		"FAIL  PG001 push-branch-publish (.github/workflows/publish.yml:18)",
		"result: FAIL (1 error, 1 warning, 0 info)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q:\n%s", want, out)
		}
	}
	_, out, _ = run("--strict", td("warnings-only"))
	if !strings.Contains(out, "FAIL  PG003") || !strings.Contains(out, "strict") {
		t.Errorf("strict output wrong:\n%s", out)
	}
	_, out, _ = run(td("hardened"))
	if !strings.Contains(out, "result: PASS (0 error, 0 warning, 0 info)") {
		t.Errorf("hardened should be clean:\n%s", out)
	}
	_, out, _ = run(td("no-workflows"))
	if !strings.Contains(out, "workflows: 0") || !strings.Contains(out, "publishing: none found") {
		t.Errorf("no-workflows output wrong:\n%s", out)
	}
}

func TestJSONOutput(t *testing.T) {
	_, out, _ := run("--json", td("push-publish"))
	var res struct {
		Tool     string `json:"tool"`
		Pass     bool   `json:"pass"`
		Findings []struct {
			ID       string `json:"id"`
			Severity string `json:"severity"`
			File     string `json:"file"`
			Line     int    `json:"line"`
			Column   int    `json:"column"`
		} `json:"findings"`
		PublishJobs []struct {
			Ecosystem string `json:"ecosystem"`
		} `json:"publish_jobs"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("bad JSON: %v\n%s", err, out)
	}
	if res.Tool != "pubgate" || res.Pass || len(res.Findings) != 2 || len(res.PublishJobs) != 1 {
		t.Errorf("unexpected result: %+v", res)
	}
	f := res.Findings[0]
	if f.ID != "PG001" || f.Severity != "error" || f.File != ".github/workflows/publish.yml" || f.Line != 18 || f.Column < 1 {
		t.Errorf("unexpected first finding: %+v", f)
	}
	// An empty run still prints arrays, not null.
	_, out, _ = run("--json", td("no-workflows"))
	if !strings.Contains(out, `"findings": []`) || !strings.Contains(out, `"workflows": []`) {
		t.Errorf("empty arrays expected:\n%s", out)
	}
}

func TestSARIFOutput(t *testing.T) {
	_, out, _ := run("--format", "sarif", td("push-publish"))
	var doc struct {
		Version string `json:"version"`
		Schema  string `json:"$schema"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name  string `json:"name"`
					Rules []struct {
						ID string `json:"id"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID    string `json:"ruleId"`
				RuleIndex int    `json:"ruleIndex"`
				Level     string `json:"level"`
				Locations []struct {
					Physical struct {
						Artifact struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
						Region struct {
							StartLine   int `json:"startLine"`
							StartColumn int `json:"startColumn"`
						} `json:"region"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("bad SARIF: %v\n%s", err, out)
	}
	if doc.Version != "2.1.0" || !strings.Contains(doc.Schema, "sarif-2.1.0") || len(doc.Runs) != 1 {
		t.Fatalf("not SARIF 2.1.0: %s", out)
	}
	run0 := doc.Runs[0]
	if run0.Tool.Driver.Name != "pubgate" || len(run0.Tool.Driver.Rules) != 8 || len(run0.Results) != 2 {
		t.Fatalf("unexpected run: %+v", run0)
	}
	r := run0.Results[0]
	loc := r.Locations[0].Physical
	if r.RuleID != "PG001" || r.Level != "error" || run0.Tool.Driver.Rules[r.RuleIndex].ID != "PG001" ||
		loc.Artifact.URI != ".github/workflows/publish.yml" || loc.Region.StartLine != 18 || loc.Region.StartColumn < 1 {
		t.Errorf("unexpected result: %+v", r)
	}
}

func TestWorkflowDirSymlinkOutsideIsIgnored(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "x.yml"), []byte("on: push\njobs: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wd := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "x.yml"), filepath.Join(wd, "x.yml")); err != nil {
		t.Skip("symlinks not available")
	}
	_, out, _ := run(dir)
	if !strings.Contains(out, "workflows: 0") {
		t.Errorf("symlink out of the tree should be skipped:\n%s", out)
	}
}

func TestListRules(t *testing.T) {
	_, out, _ := run("--list-rules")
	for _, id := range []string{"PG001", "PG002", "PG003", "PG004", "PG005", "PG006", "PG007", "PG008"} {
		if !strings.Contains(out, id) {
			t.Errorf("--list-rules missing %s", id)
		}
	}
}
