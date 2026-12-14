// Package cli wires flags, scanning and output together.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/ucsurf/pubgate/internal/report"
	"github.com/ucsurf/pubgate/internal/rules"
	"github.com/ucsurf/pubgate/internal/workflow"
)

// Version is set at build time with -ldflags. When it is left at its
// default (ending in -dev), the version recorded by the Go toolchain is
// used instead, so `go install ...@vX.Y.Z` reports X.Y.Z.
var Version = "0.1.0-dev"

func resolveVersion(injected, module string) string {
	if injected != "" && !strings.HasSuffix(injected, "-dev") {
		return injected
	}
	if module != "" && module != "(devel)" {
		return strings.TrimPrefix(module, "v")
	}
	if injected != "" {
		return injected
	}
	return "dev"
}

func currentVersion() string {
	module := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		module = info.Main.Version
	}
	return resolveVersion(Version, module)
}

const usage = `pubgate checks GitHub Actions workflows that publish packages.

Usage:
  pubgate [flags] [path]

path is the repository root and defaults to the current directory. It reads
.github/workflows/*.yml and *.yaml. A path that is a workflows directory or a
single workflow file also works.

Flags:
`

// maxFile is the largest workflow file pubgate reads.
const maxFile = 1 << 20

// Run executes pubgate and returns the process exit code:
// 0 clean, 1 findings that fail, 2 tool error.
func Run(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("pubgate", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() {
		fmt.Fprint(stderr, usage)
		fl.PrintDefaults()
	}
	format := fl.String("format", "text", "output format: text, json or sarif")
	asJSON := fl.Bool("json", false, "shorthand for --format json")
	strict := fl.Bool("strict", false, "treat warnings as failures")
	disable := fl.String("disable", "", "comma separated rule ids to skip, for example PG002,PG005")
	list := fl.Bool("list-rules", false, "print the rules and exit")
	showVersion := fl.Bool("version", false, "print the version and exit")

	var pos []string
	rest := args
	for {
		if err := fl.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if fl.NArg() == 0 {
			break
		}
		pos = append(pos, fl.Arg(0))
		rest = fl.Args()[1:]
	}
	if *showVersion {
		fmt.Fprintf(stdout, "pubgate %s\n", currentVersion())
		return 0
	}
	if *list {
		for _, r := range rules.Rules {
			fmt.Fprintf(stdout, "%s  %-7s %-28s %s\n", r.ID, r.Severity, r.Name, r.Short)
		}
		return 0
	}
	if *asJSON {
		*format = "json"
	}
	switch *format {
	case "text", "json", "sarif":
	default:
		fmt.Fprintf(stderr, "pubgate: unknown format %q (use text, json or sarif)\n", *format)
		return 2
	}
	off := map[string]bool{}
	for _, id := range strings.Split(*disable, ",") {
		id = strings.ToUpper(strings.TrimSpace(id))
		if id == "" {
			continue
		}
		if _, ok := rules.ByID(id); !ok {
			fmt.Fprintf(stderr, "pubgate: unknown rule %q\n", id)
			return 2
		}
		off[id] = true
	}
	if len(pos) > 1 {
		fmt.Fprintln(stderr, "pubgate: only one path is accepted")
		return 2
	}
	root := "."
	if len(pos) == 1 {
		root = pos[0]
	}
	files, base, err := findWorkflows(root)
	if err != nil {
		fmt.Fprintf(stderr, "pubgate: %v\n", err)
		return 2
	}

	res := report.Result{Version: currentVersion(), Path: root, Strict: *strict}
	failed := false
	for _, f := range files {
		data, err := readLimited(f)
		if err != nil {
			fmt.Fprintf(stderr, "pubgate: %v\n", err)
			failed = true
			continue
		}
		rel, rerr := filepath.Rel(base, f)
		if rerr != nil {
			rel = f
		}
		rel = filepath.ToSlash(rel)
		w, err := workflow.Parse(rel, data)
		if err != nil {
			fmt.Fprintf(stderr, "pubgate: %v\n", err)
			failed = true
			continue
		}
		res.Workflows = append(res.Workflows, rel)
		fs, jobs := rules.Analyze(w)
		for _, x := range fs {
			if !off[x.ID] {
				res.Findings = append(res.Findings, x)
			}
		}
		res.PublishJobs = append(res.PublishJobs, jobs...)
	}
	if failed {
		return 2
	}

	res.Finish()
	var werr error
	switch *format {
	case "json":
		werr = report.JSON(stdout, res)
	case "sarif":
		werr = report.SARIF(stdout, res)
	default:
		report.Text(stdout, res)
	}
	if werr != nil {
		fmt.Fprintf(stderr, "pubgate: writing output: %v\n", werr)
		return 2
	}
	if !res.Pass {
		return 1
	}
	return 0
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFile {
		return nil, fmt.Errorf("%s is larger than 1 MiB", path)
	}
	return data, nil
}

// findWorkflows returns the workflow files to read and the directory their
// reported names are relative to.
func findWorkflows(root string) ([]string, string, error) {
	fi, err := os.Stat(root)
	if err != nil {
		return nil, "", fmt.Errorf("%s is not readable", root)
	}
	if !fi.IsDir() {
		return []string{root}, filepath.Dir(root), nil
	}
	dir := filepath.Join(root, ".github", "workflows")
	base := root
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		// maybe the path is the workflows directory itself
		if !hasWorkflows(root) {
			return nil, root, nil
		}
		dir = root
		if filepath.Base(filepath.Dir(root)) == ".github" {
			base = filepath.Dir(filepath.Dir(root))
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", fmt.Errorf("cannot read %s: %v", dir, err)
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !(strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")) {
			continue
		}
		p := filepath.Join(dir, name)
		// refuse a symlink that leaves the directory we were pointed at
		if real, err := filepath.EvalSymlinks(p); err != nil || !within(real, dir) {
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, "", err
			}
			continue
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out, base, nil
}

func hasWorkflows(dir string) bool {
	if filepath.Base(dir) != "workflows" {
		return false
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".yml") || strings.HasSuffix(e.Name(), ".yaml") {
			return true
		}
	}
	return false
}

func within(path, dir string) bool {
	d, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(d, path)
	return err == nil && !strings.HasPrefix(rel, "..")
}
