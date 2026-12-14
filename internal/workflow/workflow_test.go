package workflow

import "testing"

func TestTriggerForms(t *testing.T) {
	cases := []struct {
		name, yml string
		events    []string
	}{
		{"scalar", "on: push\njobs: {}\n", []string{"push"}},
		{"list", "on: [push, workflow_dispatch]\njobs: {}\n", []string{"push", "workflow_dispatch"}},
		{"map", "on:\n  push:\n    tags: ['v*']\n  release:\n    types: [published]\njobs: {}\n", []string{"push", "release"}},
		{"quoted on", "\"on\":\n  push:\njobs: {}\n", []string{"push"}},
	}
	for _, c := range cases {
		w, err := Parse("x.yml", []byte(c.yml))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(w.Triggers) != len(c.events) {
			t.Fatalf("%s: got %d triggers", c.name, len(w.Triggers))
		}
		for i, e := range c.events {
			if w.Triggers[i].Event != e {
				t.Errorf("%s: trigger %d = %q, want %q", c.name, i, w.Triggers[i].Event, e)
			}
		}
	}
	w, _ := Parse("x.yml", []byte("on:\n  push:\n    tags: ['v*']\njobs: {}\n"))
	if tr, ok := w.Trigger("push"); !ok || !tr.Keys["tags"] || tr.Keys["branches"] || tr.Pos.Line != 2 {
		t.Errorf("push trigger parsed wrong: %+v", tr)
	}
}

func TestPositions(t *testing.T) {
	yml := "name: x\non: push\njobs:\n  a:\n    environment:\n      name: pypi\n    permissions:\n      id-token: write\n    steps:\n      - uses: foo/bar@v1\n        with:\n          k: v\n      - run: |\n          one\n          two\n"
	w, err := Parse("x.yml", []byte(yml))
	if err != nil {
		t.Fatal(err)
	}
	j := w.Jobs[0]
	if j.ID != "a" || j.Pos.Line != 4 || !j.Environment || j.Perms.Scopes["id-token"].Key.Line != 8 {
		t.Errorf("job parsed wrong: %+v", j)
	}
	if j.Steps[0].Uses.Key.Line != 10 || j.Steps[0].Uses.Key.Col != 9 || j.Steps[0].With["k"].Pos.Line != 12 {
		t.Errorf("step 0 parsed wrong: %+v", j.Steps[0])
	}
	rl := j.Steps[1].RunLines()
	if len(rl) < 2 || rl[0].Line != 14 || rl[1].Line != 15 || rl[0].Text != "one" {
		t.Errorf("run lines wrong: %+v", rl)
	}
}

func TestPermissionsScalar(t *testing.T) {
	w, err := Parse("x.yml", []byte("on: push\npermissions: write-all\njobs: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !w.Perms.Present || w.Perms.Level("id-token") != "write" {
		t.Errorf("write-all not understood: %+v", w.Perms)
	}
}

func TestAliasesAndErrors(t *testing.T) {
	yml := "on: push\njobs:\n  a:\n    steps: &s\n      - run: npm publish\n  b:\n    steps: *s\n"
	w, err := Parse("x.yml", []byte(yml))
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Jobs) != 2 || len(w.Jobs[1].Steps) != 1 || w.Jobs[1].Steps[0].Run.Text != "npm publish" {
		t.Errorf("alias not resolved: %+v", w.Jobs)
	}
	if w, err := Parse("x.yml", []byte("# nothing here\n")); err != nil || len(w.Jobs) != 0 {
		t.Errorf("a comment-only file should parse as empty: %v", err)
	}
	if _, err := Parse("x.yml", []byte("on: [push\n")); err == nil {
		t.Error("broken YAML should fail")
	}
	if _, err := Parse("x.yml", []byte("- a\n- b\n")); err == nil {
		t.Error("a list at the top level is not a workflow")
	}
}
