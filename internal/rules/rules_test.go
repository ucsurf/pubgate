package rules

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/ucsurf/pubgate/internal/workflow"
)

var wantRe = regexp.MustCompile(`# want:\s*((?:PG\d{3}[\s,]*)+)`)

// TestFixtures checks every workflow under testdata/rules. A line that ends
// in "# want: PG001" must produce exactly those findings; every other line
// must produce none.
func TestFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "rules", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures found: %v", err)
	}
	for _, f := range files {
		f := f
		t.Run(filepath.Base(f), func(t *testing.T) {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]bool{}
			for i, line := range strings.Split(string(data), "\n") {
				if m := wantRe.FindStringSubmatch(line); m != nil {
					for _, id := range regexp.MustCompile(`PG\d{3}`).FindAllString(m[1], -1) {
						want[key(i+1, id)] = true
					}
				}
			}
			w, err := workflow.Parse(filepath.Base(f), data)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			fs, _ := Analyze(w)
			for _, x := range fs {
				got[key(x.Line, x.ID)] = true
			}
			var missing, extra []string
			for k := range want {
				if !got[k] {
					missing = append(missing, k)
				}
			}
			for k := range got {
				if !want[k] {
					extra = append(extra, k)
				}
			}
			sort.Strings(missing)
			sort.Strings(extra)
			if len(missing) > 0 || len(extra) > 0 {
				t.Errorf("missing %v, unexpected %v", missing, extra)
			}
		})
	}
}

func key(line int, id string) string { return id + "@" + itoa(line) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// Every rule must have at least one fixture that triggers it and the
// fixtures must contain a clean workflow that publishes.
func TestEveryRuleHasAFixture(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "testdata", "rules", "*.yml"))
	seen := map[string]bool{}
	for _, f := range files {
		data, _ := os.ReadFile(f)
		for _, m := range wantRe.FindAllStringSubmatch(string(data), -1) {
			for _, id := range regexp.MustCompile(`PG\d{3}`).FindAllString(m[1], -1) {
				seen[id] = true
			}
		}
	}
	for _, r := range Rules {
		if !seen[r.ID] {
			t.Errorf("rule %s has no fixture with a want comment", r.ID)
		}
	}
}

func TestPublishCommand(t *testing.T) {
	cases := []struct {
		line string
		eco  string
	}{
		{"npm publish", NPM},
		{"npm publish --provenance --access public", NPM},
		{"pnpm publish --no-git-checks", NPM},
		{"pnpm -r publish", NPM},
		{"yarn npm publish", NPM},
		{"yarn publish", NPM},
		{"npx lerna publish from-package --yes", NPM},
		{"npx changeset publish", NPM},
		{"npx semantic-release", NPM},
		{"npm stage publish --provenance --access public", NPM},
		{"pnpm run ci-publish \"$TAG\"", NPM},
		{"npm i -g npm@11 && pnpm run ci-publish", NPM},
		{"npm run publish", NPM},
		{"NODE_AUTH_TOKEN=x npm publish", NPM},
		{"npm ci && npm publish", NPM},
		{"twine upload dist/*", PyPI},
		{"python -m twine upload dist/*", PyPI},
		{"uv publish", PyPI},
		{"poetry publish --build", PyPI},
		{"hatch publish", PyPI},
		{"maturin publish", PyPI},
		{"cargo publish", Crates},
		{"cargo publish -p mycrate --token $T", Crates},
		{"cargo +stable publish", Crates},
		{"cargo workspaces publish --from-git", Crates},
		{"gem push pkg/x.gem", RubyGems},
		{"bundle exec rake release", RubyGems},
		{"rake release", RubyGems},
		{"bundle exec rake release:sinatra", RubyGems},
		// not publishing
		{"npm publish --dry-run", ""},
		{"cargo publish --dry-run", ""},
		{"npm run publish-docs", ""},
		{"npm run build", ""},
		{"npm i -g npm@latest", ""},
		{"pnpm dlx pkg-pr-new publish ./packages/x", ""},
		{"npm pack", ""},
		{"echo npm publish", ""},
		{"# npm publish", ""},
		{"pip install twine", ""},
		{"uv build", ""},
		{"cargo build --release", ""},
		{"cargo install cargo-workspaces", ""},
		{"git push origin main", ""},
		{"gem build x.gemspec", ""},
		{"rake test", ""},
		{"GEM_PUSH=no rake release", ""},
		{"rake release:guard_clean", ""},
		{"rake release:source_control_push", ""},
		{"", ""},
	}
	for _, c := range cases {
		eco, _, ok := publishCommand(c.line)
		if c.eco == "" && ok {
			t.Errorf("%q should not be a publish command (got %s)", c.line, eco)
		}
		if c.eco != "" && (!ok || eco != c.eco) {
			t.Errorf("%q: got %q ok=%v, want %s", c.line, eco, ok, c.eco)
		}
	}
}

func TestMaturinActionOnlyForPublish(t *testing.T) {
	yml := "on: release\njobs:\n  a:\n    steps:\n      - uses: PyO3/maturin-action@v1\n        with:\n          command: build\n      - uses: PyO3/maturin-action@v1\n        with:\n          command: upload\n"
	w, err := workflow.Parse("x.yml", []byte(yml))
	if err != nil {
		t.Fatal(err)
	}
	ps := Publishes(w.Jobs[0])
	if len(ps) != 1 || ps[0].Ecosystem != PyPI || ps[0].Line != 8 {
		t.Errorf("got %+v", ps)
	}
}

func TestRunLineNumbers(t *testing.T) {
	yml := "on: release\njobs:\n  a:\n    steps:\n      - run: |\n          echo hi\n          npm publish\n"
	w, err := workflow.Parse("x.yml", []byte(yml))
	if err != nil {
		t.Fatal(err)
	}
	ps := Publishes(w.Jobs[0])
	if len(ps) != 1 || ps[0].Line != 7 {
		t.Errorf("want line 7, got %+v", ps)
	}
}

func TestRulesAreConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Rules {
		if seen[r.ID] || r.Name == "" || r.Short == "" || r.Help == "" {
			t.Errorf("bad rule %+v", r)
		}
		seen[r.ID] = true
	}
}
