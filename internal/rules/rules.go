// Package rules holds the pubgate checks.
package rules

// Severity is how serious a finding is.
type Severity int

// Severity levels. Info never fails a run, warnings fail only with --strict.
const (
	Info Severity = iota
	Warning
	Error
)

func (s Severity) String() string {
	switch s {
	case Error:
		return "error"
	case Warning:
		return "warning"
	}
	return "info"
}

// MarshalText makes severities print as words in JSON.
func (s Severity) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Rule describes one check.
type Rule struct {
	ID       string
	Name     string
	Severity Severity
	Short    string
	Help     string
}

// Rules lists every check, in id order.
var Rules = []Rule{
	{"PG001", "push-branch-publish", Error,
		"A job that publishes a package runs on pushes to a branch.",
		"Anyone who can push to the branch, including a stolen token or a hijacked account, can release a package without a tag, a release or a manual run. Trigger publishing from a tag, a published release or workflow_dispatch, and put the job behind an environment with required reviewers."},
	{"PG002", "publish-without-environment", Warning,
		"The publish job does not use an environment.",
		"An environment lets you require a reviewer and limit which branches and tags may deploy, and a trusted publisher can be tied to it. pubgate cannot see the reviewer settings from the workflow file alone, so it only checks that an environment is named."},
	{"PG003", "long-lived-registry-token", Warning,
		"The publish job reads a long-lived registry token from secrets.",
		"A stored API token keeps working after the run and can be copied by any step. Use trusted publishing (OIDC) where the registry supports it: PyPI, npm, crates.io and RubyGems all do."},
	{"PG004", "workflow-wide-oidc", Warning,
		"id-token: write is granted to the whole workflow.",
		"Every job without its own permissions block can then mint an OIDC token. Grant id-token: write only on the publish job."},
	{"PG005", "broad-permissions", Warning,
		"The publish job has more token permissions than publishing needs.",
		"Set permissions on the publish job: id-token: write and, if needed, contents: read. write-all or write access to issues, pull requests or actions gives a compromised step more reach. A missing permissions block (reported as info) falls back to the repository default."},
	{"PG006", "build-and-publish-same-job", Warning,
		"The job that uploads to PyPI also installs dependencies, builds or tests.",
		"With trusted publishing the upload job holds a token any step can request. Build and test in one job, pass the distributions as an artifact, and upload from a job that only downloads the artifact and runs the publish action."},
	{"PG007", "untrusted-ref-publish", Error,
		"A publish job can run code from a pull request or another untrusted ref.",
		"Publishing from pull_request_target, or after checking out the pull request head, hands release credentials to code the maintainers have not reviewed."},
	{"PG008", "unpinned-publish-action", Warning,
		"A publish action is not pinned to a full commit SHA.",
		"A tag or branch can be moved. The action that uploads your package should be pinned to a 40 character commit SHA, with the version in a comment."},
}

// ByID returns the rule with the given id.
func ByID(id string) (Rule, bool) {
	for _, r := range Rules {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

// Finding is one problem in one workflow file.
type Finding struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Column   int      `json:"column"`
	Job      string   `json:"job,omitempty"`
}

// NewFinding builds a finding for a rule.
func NewFinding(id, msg, file, job string, line, col int) Finding {
	r, _ := ByID(id)
	return Finding{ID: id, Name: r.Name, Severity: r.Severity, Message: msg, File: file, Line: line, Column: col, Job: job}
}
