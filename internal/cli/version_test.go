package cli

import "testing"

func TestResolveVersion(t *testing.T) {
	cases := []struct{ injected, module, want string }{
		{"0.1.0", "", "0.1.0"},
		{"0.1.0", "v0.2.0", "0.1.0"},
		{"0.1.0-dev", "v0.1.0", "0.1.0"},
		{"0.1.0-dev", "(devel)", "0.1.0-dev"},
		{"0.1.0-dev", "", "0.1.0-dev"},
		{"", "", "dev"},
	}
	for _, c := range cases {
		if got := resolveVersion(c.injected, c.module); got != c.want {
			t.Errorf("resolveVersion(%q, %q) = %q, want %q", c.injected, c.module, got, c.want)
		}
	}
}
