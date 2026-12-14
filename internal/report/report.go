// Package report renders a pubgate result as text, JSON or SARIF.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/ucsurf/pubgate/internal/rules"
)

// Summary counts findings by severity.
type Summary struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Info     int `json:"info"`
}

// Result is everything one run produces.
type Result struct {
	Tool        string          `json:"tool"`
	Version     string          `json:"version"`
	Path        string          `json:"path"`
	Workflows   []string        `json:"workflows"`
	PublishJobs []rules.PubJob  `json:"publish_jobs"`
	Findings    []rules.Finding `json:"findings"`
	Summary     Summary         `json:"summary"`
	Strict      bool            `json:"strict"`
	Pass        bool            `json:"pass"`
}

// Finish fills Summary and Pass from the findings.
func (r *Result) Finish() {
	r.Tool = "pubgate"
	if r.Workflows == nil {
		r.Workflows = []string{}
	}
	if r.PublishJobs == nil {
		r.PublishJobs = []rules.PubJob{}
	}
	if r.Findings == nil {
		r.Findings = []rules.Finding{}
	}
	r.Summary = Summary{}
	for _, f := range r.Findings {
		switch f.Severity {
		case rules.Error:
			r.Summary.Errors++
		case rules.Warning:
			r.Summary.Warnings++
		default:
			r.Summary.Info++
		}
	}
	r.Pass = r.Summary.Errors == 0 && !(r.Strict && r.Summary.Warnings > 0)
}

// Text writes the human readable report.
func Text(w io.Writer, r Result) {
	fmt.Fprintf(w, "pubgate %s\n", r.Version)
	fmt.Fprintf(w, "repo:      %s\n", r.Path)
	fmt.Fprintf(w, "workflows: %d\n", len(r.Workflows))
	if len(r.PublishJobs) == 0 {
		fmt.Fprintln(w, "publishing: none found")
	} else {
		seen := map[string]bool{}
		var parts []string
		for _, p := range r.PublishJobs {
			label := fmt.Sprintf("%s (%s, job %s)", p.Ecosystem, p.File, p.Job)
			if p.Test {
				label += " [test registry]"
			}
			if !seen[label] {
				seen[label] = true
				parts = append(parts, label)
			}
		}
		fmt.Fprintf(w, "publishing: %s\n", strings.Join(parts, "; "))
	}
	fmt.Fprintln(w)
	for _, f := range r.Findings {
		label := map[rules.Severity]string{rules.Error: "FAIL", rules.Warning: "WARN", rules.Info: "INFO"}[f.Severity]
		if r.Strict && f.Severity == rules.Warning {
			label = "FAIL"
		}
		fmt.Fprintf(w, "%s  %s %s (%s:%d)\n      %s\n", label, f.ID, f.Name, f.File, f.Line, f.Message)
	}
	if len(r.Findings) > 0 {
		fmt.Fprintln(w)
	}
	verdict := "PASS"
	if !r.Pass {
		verdict = "FAIL"
	}
	extra := ""
	if r.Strict {
		extra = ", strict"
	}
	fmt.Fprintf(w, "result: %s (%d error, %d warning, %d info%s)\n",
		verdict, r.Summary.Errors, r.Summary.Warnings, r.Summary.Info, extra)
}

// JSON writes the machine readable report.
func JSON(w io.Writer, r Result) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

type sarifMsg struct {
	Text string `json:"text"`
}
type sarifRule struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	ShortDescription sarifMsg `json:"shortDescription"`
	Help             sarifMsg `json:"help"`
	DefaultConfig    struct {
		Level string `json:"level"`
	} `json:"defaultConfiguration"`
}
type sarifResult struct {
	RuleID    string     `json:"ruleId"`
	RuleIndex int        `json:"ruleIndex"`
	Level     string     `json:"level"`
	Message   sarifMsg   `json:"message"`
	Locations []sarifLoc `json:"locations"`
}
type sarifLoc struct {
	Physical struct {
		Artifact struct {
			URI string `json:"uri"`
		} `json:"artifactLocation"`
		Region struct {
			StartLine   int `json:"startLine"`
			StartColumn int `json:"startColumn"`
		} `json:"region"`
	} `json:"physicalLocation"`
}

func level(s rules.Severity) string {
	switch s {
	case rules.Error:
		return "error"
	case rules.Warning:
		return "warning"
	}
	return "note"
}

// SARIF writes a SARIF 2.1.0 log.
func SARIF(w io.Writer, r Result) error {
	rs := make([]sarifRule, 0, len(rules.Rules))
	index := map[string]int{}
	for i, pr := range rules.Rules {
		sr := sarifRule{ID: pr.ID, Name: pr.Name, ShortDescription: sarifMsg{pr.Short}, Help: sarifMsg{pr.Help}}
		sr.DefaultConfig.Level = level(pr.Severity)
		rs = append(rs, sr)
		index[pr.ID] = i
	}
	results := make([]sarifResult, 0, len(r.Findings))
	for _, f := range r.Findings {
		line, col := f.Line, f.Column
		if line < 1 {
			line = 1
		}
		if col < 1 {
			col = 1
		}
		var loc sarifLoc
		loc.Physical.Artifact.URI = f.File
		loc.Physical.Region.StartLine = line
		loc.Physical.Region.StartColumn = col
		results = append(results, sarifResult{
			RuleID: f.ID, RuleIndex: index[f.ID], Level: level(f.Severity),
			Message: sarifMsg{f.Message}, Locations: []sarifLoc{loc},
		})
	}
	doc := map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []any{map[string]any{
			"tool": map[string]any{"driver": map[string]any{
				"name":           "pubgate",
				"version":        r.Version,
				"informationUri": "https://github.com/ucsurf/pubgate",
				"rules":          rs,
			}},
			"results": results,
		}},
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}
