# Contributing

Small, focused changes are easiest to review.

```sh
make test
make vet
make fmt
```

Every rule needs fixtures under `testdata/rules/`. A line that should produce a
finding ends with a comment such as `# want: PG001`; every other line must
produce none. Add a workflow that must stay quiet next to each one that must
not. Fixtures must contain made-up values only: no real project names, no real
tokens, and the placeholder 40 character commit ids already used there. Run
`make secrets` (needs gitleaks) before you send a change.

Scope for 0.1.x is the rules listed in the README. Please open an issue before
starting anything bigger.

Report vulnerabilities privately, see [SECURITY.md](SECURITY.md).
