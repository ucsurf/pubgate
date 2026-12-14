package rules

import (
	"regexp"
	"strings"

	"github.com/ucsurf/pubgate/internal/workflow"
)

// Ecosystems pubgate knows how to recognise.
const (
	NPM      = "npm"
	PyPI     = "pypi"
	Crates   = "crates"
	RubyGems = "rubygems"
)

// Publish is one step that uploads a package.
type Publish struct {
	Ecosystem string
	How       string // the action or command that publishes
	Line, Col int
	Action    bool // true when the step is a uses: action
	Test      bool // publishes to a test registry only
	Step      *workflow.Step
}

// publishActions maps lower-case action names to an ecosystem.
var publishActions = map[string]string{
	"pypa/gh-action-pypi-publish": PyPI,
	"rubygems/release-gem":        RubyGems,
	"katyo/publish-crates":        Crates,
	"js-devtools/npm-publish":     NPM,
	"changesets/action":           NPM,  // only when its publish input is set
	"pyo3/maturin-action":         PyPI, // only for the publish and upload commands
	// Credential steps that exist only to publish.
	"rust-lang/crates-io-auth-action":         Crates,
	"rubygems/configure-rubygems-credentials": RubyGems,
}

func actionName(uses string) (name, ref string) {
	uses = strings.TrimSpace(uses)
	name, ref, _ = strings.Cut(uses, "@")
	return strings.ToLower(name), ref
}

// Publishes returns every publish step in a job.
func Publishes(j workflow.Job) []Publish {
	var out []Publish
	for i := range j.Steps {
		s := &j.Steps[i]
		if s.Uses.Text != "" {
			name, _ := actionName(s.Uses.Text)
			eco, ok := publishActions[name]
			if !ok {
				continue
			}
			if name == "changesets/action" && strings.TrimSpace(s.With["publish"].Text) == "" && strings.TrimSpace(s.With["publish-script"].Text) == "" {
				continue
			}
			if name == "pyo3/maturin-action" {
				if c := strings.TrimSpace(s.With["command"].Text); c != "publish" && c != "upload" {
					continue
				}
			}
			p := Publish{Ecosystem: eco, How: s.Uses.Text, Line: s.Uses.Key.Line, Col: s.Uses.Key.Col, Action: true, Step: s}
			if name == "pypa/gh-action-pypi-publish" {
				for _, k := range []string{"repository-url", "repository_url"} {
					if strings.Contains(s.With[k].Text, "test.pypi.org") {
						p.Test = true
					}
				}
			}
			out = append(out, p)
			continue
		}
		found := false
		for _, rl := range s.RunLines() {
			if eco, how, ok := publishCommand(rl.Text); ok {
				p := Publish{Ecosystem: eco, How: how, Line: rl.Line, Col: 1, Step: s}
				if eco == PyPI && (strings.Contains(rl.Text, "test.pypi.org") || strings.Contains(rl.Text, "testpypi")) {
					p.Test = true
				}
				out = append(out, p)
				found = true
			}
		}
		if !found {
			if p, ok := credentialPublish(s); ok {
				out = append(out, p)
			}
		}
	}
	return out
}

var splitRe = regexp.MustCompile(`[;&|()]+`)

// publishCommand recognises a publish command on one line of a script.
func publishCommand(line string) (eco, how string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return
	}
	for _, seg := range splitRe.Split(line, -1) {
		toks := strings.Fields(seg)
		if hasDryRun(toks) {
			continue
		}
		// drop leading VAR=value assignments and sudo/exec style prefixes
		for len(toks) > 0 && (strings.Contains(toks[0], "=") && !strings.HasPrefix(toks[0], "-") || toks[0] == "sudo" || toks[0] == "exec" || toks[0] == "time") {
			toks = toks[1:]
		}
		if len(toks) == 0 {
			continue
		}
		switch toks[0] {
		case "echo", "printf", "#":
			continue
		}
		if hasDryRun(toks) {
			continue
		}
		if e, h, found := matchCommand(toks); found {
			return e, h, true
		}
	}
	return
}

func hasDryRun(toks []string) bool {
	for _, t := range toks {
		if t == "--dry-run" || t == "--dryrun" {
			return true
		}
		if strings.HasPrefix(t, "gem_push=no") || strings.HasPrefix(t, "GEM_PUSH=no") {
			return true
		}
	}
	return false
}

func isFlag(t string) bool { return strings.HasPrefix(t, "-") || strings.HasPrefix(t, "+") }

// matchCommand looks at one command (already split into words).
func matchCommand(toks []string) (eco, how string, ok bool) {
	// python -m twine upload
	if (toks[0] == "python" || toks[0] == "python3" || toks[0] == "py") && len(toks) >= 4 && toks[1] == "-m" && toks[2] == "twine" && toks[3] == "upload" {
		return PyPI, "twine upload", true
	}
	if toks[0] == "uv" || toks[0] == "poetry" || toks[0] == "hatch" || toks[0] == "pdm" || toks[0] == "flit" {
		for _, t := range toks[1:] {
			if t == "publish" {
				return PyPI, toks[0] + " publish", true
			}
			if !isFlag(t) {
				break
			}
		}
		return
	}
	if toks[0] == "twine" && len(toks) > 1 && toks[1] == "upload" {
		return PyPI, "twine upload", true
	}
	switch toks[0] {
	case "npm", "pnpm", "yarn", "lerna", "changeset", "npx", "bunx", "bun":
		i := 0
		if toks[0] == "npx" || toks[0] == "bunx" {
			for i+1 < len(toks) && isFlag(toks[i+1]) {
				i++
			}
			i++
			if i >= len(toks) {
				return
			}
			if toks[i] == "semantic-release" {
				return NPM, "semantic-release", true
			}
			if toks[i] != "lerna" && toks[i] != "changeset" && toks[i] != "changesets" {
				return
			}
		}
		name := toks[i]
		j := i + 1
		for j < len(toks) && isFlag(toks[j]) {
			j++
		}
		if name == "yarn" && j < len(toks) && toks[j] == "npm" {
			j++
			for j < len(toks) && isFlag(toks[j]) {
				j++
			}
		}
		if j < len(toks) && toks[j] == "stage" { // npm stage publish
			j++
		}
		if j < len(toks) && toks[j] == "publish" {
			return NPM, name + " publish", true
		}
		if j+1 < len(toks) && (toks[j] == "run" || toks[j] == "run-script") && isPublishScript(toks[j+1]) {
			return NPM, name + " run " + toks[j+1], true
		}
	case "semantic-release":
		return NPM, "semantic-release", true
	case "maturin":
		for _, t := range toks[1:] {
			if t == "publish" || t == "upload" {
				return PyPI, "maturin " + t, true
			}
		}
	case "cargo":
		j := 1
		for j < len(toks) && isFlag(toks[j]) {
			j++
		}
		if j < len(toks) && toks[j] == "workspaces" {
			j++
		}
		if j < len(toks) && toks[j] == "publish" {
			return Crates, "cargo publish", true
		}
	case "gem":
		if len(toks) > 1 && toks[1] == "push" {
			return RubyGems, "gem push", true
		}
	case "rake":
		for _, t := range toks[1:] {
			if isReleaseTask(t) {
				return RubyGems, "rake " + t, true
			}
		}
	case "bundle":
		if len(toks) > 2 && toks[1] == "exec" && toks[2] == "rake" {
			for _, t := range toks[3:] {
				if isReleaseTask(t) {
					return RubyGems, "rake " + t, true
				}
			}
		}
	}
	return
}

// credentialEnv maps environment variables that only publishing needs to
// the ecosystem they belong to.
var credentialEnv = map[string]string{
	"TWINE_PASSWORD": PyPI, "PYPI_TOKEN": PyPI, "PYPI_API_TOKEN": PyPI, "UV_PUBLISH_TOKEN": PyPI,
	"UV_PUBLISH_PASSWORD": PyPI, "POETRY_PYPI_TOKEN_PYPI": PyPI, "PDM_PUBLISH_PASSWORD": PyPI,
	"CARGO_REGISTRY_TOKEN": Crates, "GEM_HOST_API_KEY": RubyGems, "RUBYGEMS_API_KEY": RubyGems,
}

// ambiguousEnv are names that also appear on install steps for private
// registries, so they only count when the step looks like a release.
var ambiguousEnv = map[string]bool{"NODE_AUTH_TOKEN": true, "NPM_TOKEN": true}

var releaseWordRe = regexp.MustCompile(`(?i)publish|release`)

// credentialPublish recognises a step that is handed a registry secret but
// runs a wrapper script pubgate cannot read, such as run: scripts/publish.
func credentialPublish(s *workflow.Step) (Publish, bool) {
	for k, v := range s.Env {
		if !strings.Contains(v.Text, "secrets.") || strings.Contains(v.Text, "secrets.GITHUB_TOKEN") {
			continue
		}
		key := strings.ToUpper(k)
		if eco, ok := credentialEnv[key]; ok {
			return Publish{Ecosystem: eco, How: "step using " + k, Line: v.Key.Line, Col: v.Key.Col, Step: s}, true
		}
		if ambiguousEnv[key] && releaseWordRe.MatchString(s.Run.Text) {
			return Publish{Ecosystem: NPM, How: "step using " + k, Line: v.Key.Line, Col: v.Key.Col, Step: s}, true
		}
	}
	return Publish{}, false
}

// isReleaseTask matches rake release and namespaced variants such as
// release:mygem, but not the helper tasks bundler defines.
func isReleaseTask(t string) bool {
	if t == "release" {
		return true
	}
	if !strings.HasPrefix(t, "release:") {
		return false
	}
	switch t {
	case "release:guard_clean", "release:source_control_push":
		return false
	}
	return true
}

// isPublishScript matches package.json script names that publish, such as
// publish, ci-publish or publish:npm. It leaves out names like publish-docs.
func isPublishScript(s string) bool {
	switch s {
	case "publish", "ci-publish", "npm-publish", "release:publish", "publish:ci", "publish:npm":
		return true
	}
	return false
}
