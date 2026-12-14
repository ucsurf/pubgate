package rules

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/ucsurf/pubgate/internal/workflow"
)

// PubJob describes a job that publishes a package.
type PubJob struct {
	File      string `json:"file"`
	Job       string `json:"job"`
	Line      int    `json:"line"`
	Ecosystem string `json:"ecosystem"`
	How       string `json:"how"`
	Test      bool   `json:"test_registry,omitempty"`
}

var (
	tagGateRe   = regexp.MustCompile(`refs/tags/|ref_type\s*==\s*['"]tag['"]|event_name\s*==\s*['"](release|workflow_dispatch)['"]|github\.event\.release\b|github\.event\.action\s*==\s*['"](published|released)['"]|(?i:releases?_?created)`)
	refNameRe   = regexp.MustCompile(`startsWith\(\s*github\.ref_name\s*,\s*['"]([^'"]+)['"]\s*\)|github\.ref_name\s*==\s*['"]([^'"]+)['"]`)
	negatedRe   = regexp.MustCompile(`!\s*startsWith\(|ref_type\s*!=\s*['"]tag['"]|event_name\s*!=\s*['"](release|workflow_dispatch)['"]`)
	runGateRe   = regexp.MustCompile(`head_branch|workflow_run\.event\s*==\s*['"](release|workflow_dispatch)['"]|refs/tags/`)
	secretRe    = regexp.MustCompile(`secrets\.([A-Za-z0-9_]+)|secrets\[\s*['"]([A-Za-z0-9_]+)['"]\s*\]`)
	registryRe  = regexp.MustCompile(`(?i)npm|pypi|twine|crates|cargo_registry|rubygems|gem_host|gem_api`)
	ignoreRe    = regexp.MustCompile(`pubgate:ignore\s+((?:PG\d{3}[\s,]*)+)`)
	shaRe       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	untrustedRe = regexp.MustCompile(`github\.event\.pull_request\.(head|merge_commit_sha)|github\.head_ref|refs/pull/`)
	runHeadRe   = regexp.MustCompile(`github\.event\.workflow_run\.head_`)
)

// tokenKeys are env or input names that carry a registry credential.
var tokenKeys = map[string]bool{
	"NODE_AUTH_TOKEN": true, "NPM_TOKEN": true, "NPM_CONFIG_TOKEN": true,
	"TWINE_PASSWORD": true, "PYPI_TOKEN": true, "PYPI_API_TOKEN": true, "UV_PUBLISH_TOKEN": true,
	"UV_PUBLISH_PASSWORD": true, "POETRY_PYPI_TOKEN_PYPI": true, "HATCH_INDEX_AUTH": true, "PDM_PUBLISH_PASSWORD": true,
	"CARGO_REGISTRY_TOKEN": true, "GEM_HOST_API_KEY": true, "RUBYGEMS_API_KEY": true,
}

var trustedHint = map[string]string{
	PyPI:     "Use PyPI trusted publishing (id-token: write, no password).",
	NPM:      "Use npm trusted publishing (id-token: write); token publishing is being phased out.",
	Crates:   "crates.io supports trusted publishing through rust-lang/crates-io-auth-action.",
	RubyGems: "RubyGems supports trusted publishing through rubygems/release-gem.",
}

func hasTagGate(expr string) bool {
	return expr != "" && tagGateRe.MatchString(expr) && !negatedRe.MatchString(expr)
}

// refNameGate reports whether expr compares github.ref_name with a name or
// prefix that none of the literal branch filters can match, so only a tag
// push can get through.
func refNameGate(expr string, push workflow.Trigger) bool {
	m := refNameRe.FindStringSubmatch(expr)
	if m == nil || negatedRe.MatchString(expr) || len(push.Branches) == 0 {
		return false
	}
	want, exact := m[1], false
	if want == "" {
		want, exact = m[2], true
	}
	for _, b := range push.Branches {
		if strings.ContainsAny(b, "*?[!") {
			return false
		}
		if (exact && b == want) || (!exact && strings.HasPrefix(b, want)) {
			return false
		}
	}
	return true
}

func gateExpr(expr string, push workflow.Trigger) bool {
	return hasTagGate(expr) || refNameGate(expr, push)
}

// branchPush reports whether the push trigger fires for branch pushes.
func branchPush(t workflow.Trigger) bool {
	if t.Keys["branches"] || t.Keys["branches-ignore"] {
		return true
	}
	return !(t.Keys["tags"] || t.Keys["tags-ignore"])
}

func jobByID(w *workflow.Workflow, id string) *workflow.Job {
	for i := range w.Jobs {
		if w.Jobs[i].ID == id {
			return &w.Jobs[i]
		}
	}
	return nil
}

// gated reports whether the job (or a job it needs) only runs for tags,
// releases or manual runs.
func gated(w *workflow.Workflow, j *workflow.Job, pubs []Publish, seen map[string]bool) bool {
	if seen[j.ID] {
		return false
	}
	seen[j.ID] = true
	push, _ := w.Trigger("push")
	if gateExpr(j.If.Text, push) {
		return true
	}
	for _, p := range pubs {
		if gateExpr(p.Step.If.Text, push) {
			return true
		}
	}
	for _, n := range j.Needs {
		if nj := jobByID(w, n); nj != nil && gated(w, nj, nil, seen) {
			return true
		}
	}
	return false
}

func effective(w *workflow.Workflow, j workflow.Job) workflow.Permissions {
	if j.Perms.Present {
		return j.Perms
	}
	return w.Perms
}

func realPubs(ps []Publish) []Publish {
	var out []Publish
	for _, p := range ps {
		if !p.Test {
			out = append(out, p)
		}
	}
	return out
}

func ecosystems(ps []Publish) string {
	seen := map[string]bool{}
	var out []string
	for _, p := range ps {
		if !seen[p.Ecosystem] {
			seen[p.Ecosystem] = true
			out = append(out, p.Ecosystem)
		}
	}
	return strings.Join(out, ", ")
}

// Analyze runs every rule over one workflow.
func Analyze(w *workflow.Workflow) ([]Finding, []PubJob) {
	var fs []Finding
	var jobs []PubJob
	add := func(f Finding) { fs = append(fs, f) }

	push, hasPush := w.Trigger("push")
	run, hasRun := w.Trigger("workflow_run")
	_, hasPRT := w.Trigger("pull_request_target")

	var publishJobIDs = map[string]bool{}
	type pj struct {
		job  *workflow.Job
		all  []Publish
		real []Publish
	}
	var pjs []pj
	for i := range w.Jobs {
		j := &w.Jobs[i]
		all := Publishes(*j)
		if len(all) == 0 {
			continue
		}
		publishJobIDs[j.ID] = true
		for _, p := range all {
			jobs = append(jobs, PubJob{File: w.File, Job: j.ID, Line: p.Line, Ecosystem: p.Ecosystem, How: p.How, Test: p.Test})
		}
		if r := realPubs(all); len(r) > 0 {
			pjs = append(pjs, pj{j, all, r})
		}
	}

	for _, x := range pjs {
		j, real := x.job, x.real
		first := real[0]
		eff := effective(w, *j)
		oidc := eff.Level("id-token") == "write"
		reported001 := false

		// PG001
		if hasPush && branchPush(push) && !gated(w, j, real, map[string]bool{}) {
			sev := Error
			extra := " Gate the job on a tag, a release or workflow_dispatch, or put it behind an environment that needs approval."
			if j.Environment {
				sev = Warning
				extra = " The job names an environment, but pubgate cannot see whether it requires reviewers; if it does not, treat this as an error."
			}
			f := NewFinding("PG001", fmt.Sprintf("Job %q publishes to %s (%s) on every push to a branch (trigger at line %d).%s",
				j.ID, ecosystems(real), first.How, push.Pos.Line, extra), w.File, j.ID, first.Line, first.Col)
			f.Severity = sev
			add(f)
			reported001 = sev == Error
		} else if hasRun && !hasTagGate(j.If.Text) && !runGateRe.MatchString(j.If.Text) && !gated(w, j, real, map[string]bool{}) {
			f := NewFinding("PG001", fmt.Sprintf("Job %q publishes to %s (%s) after another workflow finishes (workflow_run at line %d) with no check on the branch or tag that ran. Check github.event.workflow_run.head_branch or gate on a release.",
				j.ID, ecosystems(real), first.How, run.Pos.Line), w.File, j.ID, first.Line, first.Col)
			f.Severity = Warning
			add(f)
		}

		// PG002
		if !j.Environment && !reported001 {
			add(NewFinding("PG002", fmt.Sprintf("Job %q publishes to %s but names no environment. Add environment: and require a reviewer in the repository settings.",
				j.ID, ecosystems(real)), w.File, j.ID, j.Pos.Line, j.Pos.Col))
		}

		// PG003
		seenLine := map[int]bool{}
		check := func(key string, v workflow.Value, step *workflow.Step) {
			if !strings.Contains(v.Text, "secrets.") && !strings.Contains(v.Text, "secrets[") {
				return
			}
			for _, m := range secretRe.FindAllStringSubmatch(v.Text, -1) {
				name := m[1] + m[2]
				if name == "GITHUB_TOKEN" {
					continue
				}
				pypiPassword := step != nil && key == "password" && strings.HasPrefix(strings.ToLower(step.Uses.Text), "pypa/gh-action-pypi-publish")
				if tokenKeys[strings.ToUpper(key)] || registryRe.MatchString(name) || pypiPassword {
					if seenLine[v.Pos.Line] {
						continue
					}
					seenLine[v.Pos.Line] = true
					add(NewFinding("PG003", fmt.Sprintf("Job %q reads the long-lived secret %s for a %s publish. %s",
						j.ID, name, ecosystems(real), trustedHint[first.Ecosystem]), w.File, j.ID, v.Pos.Line, v.Pos.Col))
				}
			}
		}
		for k, v := range w.Env {
			check(k, v, nil)
		}
		for k, v := range j.Env {
			check(k, v, nil)
		}
		for i := range j.Steps {
			s := &j.Steps[i]
			for k, v := range s.Env {
				check(k, v, s)
			}
			for k, v := range s.With {
				check(k, v, s)
			}
		}

		// PG005
		switch {
		case !eff.Present:
			add(NewFinding("PG005", fmt.Sprintf("Job %q has no permissions block, so its token gets the repository default. Set permissions on the job.", j.ID),
				w.File, j.ID, j.Pos.Line, j.Pos.Col))
			fs[len(fs)-1].Severity = Info
		case eff.Scalar == "write-all":
			add(NewFinding("PG005", fmt.Sprintf("Job %q runs with permissions: write-all. Grant only what publishing needs.", j.ID),
				w.File, j.ID, eff.Pos.Line, eff.Pos.Col))
		default:
			var scopes []string
			releaseBot := false
			for _, p := range real {
				if strings.HasPrefix(strings.ToLower(p.Step.Uses.Text), "changesets/action") {
					releaseBot = true // it opens the release pull request
				}
			}
			for _, s := range j.Steps {
				if strings.HasPrefix(strings.ToLower(s.Uses.Text), "googleapis/release-please-action") {
					releaseBot = true
				}
			}
			for sc, v := range eff.Scopes {
				if v.Text == "write" && !okWrite[sc] && !(releaseBot && (sc == "pull-requests" || sc == "issues")) {
					scopes = append(scopes, sc)
				}
			}
			sort.Strings(scopes)
			for _, sc := range scopes {
				v := eff.Scopes[sc]
				add(NewFinding("PG005", fmt.Sprintf("Job %q has write access to %s, which publishing does not need.", j.ID, sc),
					w.File, j.ID, v.Key.Line, v.Key.Col))
			}
		}

		// PG006
		if oidc && first.Ecosystem == PyPI {
			for _, p := range real {
				if !p.Action || p.Ecosystem != PyPI {
					continue
				}
				if cmd, line := buildStep(*j); cmd != "" {
					add(NewFinding("PG006", fmt.Sprintf("Job %q uploads with trusted publishing and also runs %q (line %d). Build in one job, upload the artifact from another.",
						j.ID, cmd, line), w.File, j.ID, p.Line, p.Col))
				}
				break
			}
		}

		// PG007
		if hasPRT && !strings.Contains(j.If.Text, "merged") {
			t, _ := w.Trigger("pull_request_target")
			add(NewFinding("PG007", fmt.Sprintf("Job %q publishes and the workflow runs on pull_request_target (line %d), so code from a pull request can reach the release credentials.",
				j.ID, t.Pos.Line), w.File, j.ID, first.Line, first.Col))
		}
		for i := range j.Steps {
			s := &j.Steps[i]
			if !strings.HasPrefix(strings.ToLower(s.Uses.Text), "actions/checkout") {
				continue
			}
			for _, k := range []string{"ref", "repository"} {
				v := s.With[k]
				switch {
				case untrustedRe.MatchString(v.Text):
					add(NewFinding("PG007", fmt.Sprintf("Job %q checks out a pull request ref (%s) and also publishes.", j.ID, strings.TrimSpace(v.Text)),
						w.File, j.ID, v.Pos.Line, v.Pos.Col))
				case runHeadRe.MatchString(v.Text) && !strings.Contains(j.If.Text, "workflow_run.event"):
					f := NewFinding("PG007", fmt.Sprintf("Job %q checks out the head of the workflow that triggered it (%s) and also publishes. If that workflow runs on pull requests, this publishes unreviewed code; check workflow_run.event.", j.ID, strings.TrimSpace(v.Text)),
						w.File, j.ID, v.Pos.Line, v.Pos.Col)
					f.Severity = Warning
					add(f)
				}
			}
		}

		// PG008
		for _, p := range real {
			if !p.Action {
				continue
			}
			_, ref := actionName(p.Step.Uses.Text)
			if strings.HasPrefix(p.Step.Uses.Text, "./") || strings.HasPrefix(p.Step.Uses.Text, "docker://") || shaRe.MatchString(ref) {
				continue
			}
			add(NewFinding("PG008", fmt.Sprintf("%s is pinned to %q, not a full commit SHA. Pin the action that uploads your package.", p.Step.Uses.Text, ref),
				w.File, j.ID, p.Line, p.Col))
		}
	}

	// PG004
	if v, ok := w.Perms.Scopes["id-token"]; ok && v.Text == "write" && len(pjs) > 0 {
		var others []string
		for _, j := range w.Jobs {
			if !publishJobIDs[j.ID] && !j.Perms.Present {
				others = append(others, j.ID)
			}
		}
		if len(others) > 0 {
			add(NewFinding("PG004", fmt.Sprintf("id-token: write is set for the whole workflow, so %s can request an OIDC token too. Move it to the publish job.",
				quoteList(others)), w.File, "", v.Key.Line, v.Key.Col))
		}
	}

	fs = suppress(w, fs)
	sort.SliceStable(fs, func(i, k int) bool {
		if fs[i].File != fs[k].File {
			return fs[i].File < fs[k].File
		}
		if fs[i].Line != fs[k].Line {
			return fs[i].Line < fs[k].Line
		}
		return fs[i].ID < fs[k].ID
	})
	return fs, jobs
}

var okWrite = map[string]bool{"id-token": true, "contents": true, "packages": true, "attestations": true, "deployments": true}

func quoteList(ids []string) string {
	q := make([]string, len(ids))
	for i, id := range ids {
		q[i] = fmt.Sprintf("%q", id)
	}
	return strings.Join(q, ", ")
}

var (
	buildRes = []*regexp.Regexp{
		regexp.MustCompile(`\b(pip3?|python3?\s+-m\s+pip)\s+install\b(.*)`),
		regexp.MustCompile(`\b(uv\s+(sync|build|run|pip\s+install)|poetry\s+(install|build)|hatch\s+(build|run)|pdm\s+(install|build)|tox|nox|pytest|python3?\s+-m\s+(build|pytest)|python3?\s+setup\.py|make|npm\s+(ci|install|run|test)|cargo\s+(build|test)|bundle\s+install)\b`),
	}
	benign = map[string]bool{"pip": true, "setuptools": true, "wheel": true, "build": true, "twine": true, "install": true, "pypi-attestations": true}
)

// buildStep returns the first run line in the job that installs dependencies
// or builds or tests project code.
func buildStep(j workflow.Job) (string, int) {
	for _, s := range j.Steps {
		for _, rl := range s.RunLines() {
			t := strings.TrimSpace(rl.Text)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if m := buildRes[0].FindStringSubmatch(t); m != nil {
				onlyBenign := true
				for _, f := range strings.Fields(m[2]) {
					if strings.HasPrefix(f, "-") || benign[strings.ToLower(strings.TrimSuffix(f, ","))] {
						continue
					}
					onlyBenign = false
				}
				if onlyBenign {
					continue
				}
				return t, rl.Line
			}
			if buildRes[1].MatchString(t) {
				return t, rl.Line
			}
		}
	}
	return "", 0
}

// suppress drops findings that have a pubgate:ignore comment on their line or
// the line above.
func suppress(w *workflow.Workflow, fs []Finding) []Finding {
	var out []Finding
	for _, f := range fs {
		skip := false
		for _, ln := range []int{f.Line, f.Line - 1} {
			if ln < 1 || ln > len(w.Lines) {
				continue
			}
			if m := ignoreRe.FindStringSubmatch(w.Lines[ln-1]); m != nil && strings.Contains(m[1], f.ID) {
				skip = true
			}
		}
		if !skip {
			out = append(out, f)
		}
	}
	return out
}
