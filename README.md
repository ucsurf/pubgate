# pubgate

pubgate reads the GitHub Actions workflows in a repository and tells you whether
one stolen push could publish a package. It looks at the jobs that upload to npm,
PyPI, crates.io or RubyGems and asks who or what can start them: a push to a
branch, a release, a manual run, a pull request. It runs offline, prints a short
report, and exits non-zero when a publish job can be started by an ordinary
commit, so you can put it in CI.

Registry tokens are no longer the main way in. When a maintainer account or a
push token is taken over, the attacker pushes a commit and the project's own
workflow does the rest, with a valid trusted-publishing identity. Whether that
works depends on a few lines of workflow: the trigger, the environment, the
permissions, which action does the upload. That is what pubgate checks.

It checks workflow files, not your repository settings. It does not look for
script injection or unpinned actions in general; use a general linter such as
zizmor for that. pubgate only has opinions about the job that publishes.

## Install

```sh
go install github.com/ucsurf/pubgate/cmd/pubgate@latest
```

Or from a checkout:

```sh
make build   # writes bin/pubgate
```

## Usage

```text
pubgate [flags] [path]
```

`path` is the repository root and defaults to the current directory. pubgate
reads `.github/workflows/*.yml` and `*.yaml`. A path that is a workflows
directory, or one workflow file, also works.

| Flag | Meaning |
| --- | --- |
| `--format text\|json\|sarif` | Output format. Default is text. |
| `--json` | Same as `--format json`. |
| `--strict` | Warnings count as failures. |
| `--disable PG002,PG005` | Skip these rules. |
| `--list-rules` | Print the rules and exit. |
| `--version` | Print the version. |

Exit codes: `0` nothing that fails, `1` at least one failing finding, `2` the
tool could not run (bad path, unreadable or invalid workflow file, bad flag).
A repository with no workflows, or none that publish, passes.

## What it checks

| Id | Level | Finding |
| --- | --- | --- |
| PG001 | error | A publish job runs on pushes to a branch: a `push` trigger with no tag-only filter, and no `if:` that limits the job to tags, releases or manual runs. It is a warning when the job names an environment, because pubgate cannot see whether the environment asks for approval. It is also a warning when the job runs after `workflow_run` without looking at the branch or tag. |
| PG002 | warning | The publish job names no environment. |
| PG003 | warning | The publish job reads a long-lived registry token from `secrets`, for example `NODE_AUTH_TOKEN`, `TWINE_PASSWORD`, `CARGO_REGISTRY_TOKEN` or the `password` input of the PyPI action. |
| PG004 | warning | `id-token: write` is set for the whole workflow while other jobs, which have no permissions of their own, would inherit it. |
| PG005 | warning | The publish job has `write-all`, or write access to scopes such as issues, pull requests or actions. Info: no `permissions` block at all. |
| PG006 | warning | One job installs dependencies, builds or tests and also uploads to PyPI with trusted publishing. Build in one job and upload from another. |
| PG007 | error | The publish job runs on `pull_request_target`, or checks out a pull request head. A checkout of the head of a `workflow_run` is a warning. |
| PG008 | warning | The action that uploads or authenticates the publish is not pinned to a full commit SHA. |

A job counts as a publish job when it contains one of these:

- npm: `npm publish`, `npm stage publish`, `pnpm publish`, `yarn npm publish`,
  `lerna publish`, `changeset publish`, `semantic-release`, a script run named
  `publish` or `ci-publish`, `changesets/action` with a publish script,
  `JS-DevTools/npm-publish`
- PyPI: `pypa/gh-action-pypi-publish`, `twine upload`, `uv publish`,
  `poetry publish`, `hatch publish`, `maturin publish`
- crates.io: `cargo publish`, `cargo workspaces publish`, `katyo/publish-crates`,
  `rust-lang/crates-io-auth-action`
- RubyGems: `gem push`, `rake release` and `rake release:name`,
  `rubygems/release-gem`, `rubygems/configure-rubygems-credentials`
- any step that is handed a publish-only secret, such as `TWINE_PASSWORD`, even
  when the command is a script pubgate cannot read

Dry runs, `echo` lines, and publishes to TestPyPI only are ignored.

What counts as a gate for PG001: a `push` trigger that lists only tags, an
`if:` on the job, a step or a job it needs that mentions `refs/tags/`,
`github.ref_type == 'tag'`, a release or `workflow_dispatch` event, a
`github.ref_name` test that no listed branch can satisfy, or the
`release_created` output of release-please.

## Suppressing a finding

Put a comment on the line of the finding, or the line above it, and say why:

```yaml
  # pubgate:ignore PG002 reviewers are enforced by a repository ruleset
  publish:
```

A comment names the rules it silences. There is no blanket ignore.

## Demo

A workflow that publishes to PyPI on every push to master, and builds in the same
job:

```text
$ pubgate testdata/repos/push-publish
pubgate 0.1.0
repo:      testdata/repos/push-publish
workflows: 1
publishing: pypi (.github/workflows/publish.yml, job build)

FAIL  PG001 push-branch-publish (.github/workflows/publish.yml:18)
      Job "build" publishes to pypi (pypa/gh-action-pypi-publish@89abcdef0123456789abcdef0123456789abcdef) on every push to a branch (trigger at line 4). Gate the job on a tag, a release or workflow_dispatch, or put it behind an environment that needs approval.
WARN  PG006 build-and-publish-same-job (.github/workflows/publish.yml:18)
      Job "build" uploads with trusted publishing and also runs "python -m pip install -r requirements.txt" (line 15). Build in one job, upload the artifact from another.

result: FAIL (1 error, 1 warning, 0 info)
$ echo $?
1
```

The same project after the fix: build and upload are separate jobs, the release
runs on a tag, and the upload job has an environment and only the permissions it
needs:

```text
$ pubgate testdata/repos/hardened
pubgate 0.1.0
repo:      testdata/repos/hardened
workflows: 2
publishing: pypi (.github/workflows/release.yml, job publish)

result: PASS (0 error, 0 warning, 0 info)
$ echo $?
0
```

A release on a published GitHub release that still uses a stored token and no
environment. Warnings pass by default and fail with `--strict`:

```text
$ pubgate --strict testdata/repos/warnings-only
pubgate 0.1.0
repo:      testdata/repos/warnings-only
workflows: 1
publishing: npm (.github/workflows/release.yml, job publish)

FAIL  PG002 publish-without-environment (.github/workflows/release.yml:8)
      Job "publish" publishes to npm but names no environment. Add environment: and require a reviewer in the repository settings.
FAIL  PG003 long-lived-registry-token (.github/workflows/release.yml:14)
      Job "publish" reads the long-lived secret NPM_TOKEN for a npm publish. Use npm trusted publishing (id-token: write); token publishing is being phased out.

result: FAIL (0 error, 2 warning, 0 info, strict)
$ echo $?
1
```

The fixtures under `testdata/` are made up.

The output above comes from a v0.1.0 build. A build made from a git checkout
without ldflags prints a Go pseudo-version instead, such as
`0.1.0-0.<date>-<commit>`.

## JSON and SARIF

`--format json` prints one object with the workflows read, the publish jobs found,
the findings and a summary. `--format sarif` prints a SARIF 2.1.0 log with the
file, line and column of every finding, ready for GitHub code scanning.

## In CI

```yaml
- uses: actions/setup-go@<full commit sha> # pin this
  with:
    go-version: stable
- run: go install github.com/ucsurf/pubgate/cmd/pubgate@v0.1.0
- run: pubgate --strict .
```

Pin the actions you use to a commit SHA, including these.

## Limits

- pubgate reads workflow files only. It cannot see environment protection rules
  or required reviewers, branch protection, tag rulesets, or the trusted
  publisher settings on npm, PyPI, crates.io or RubyGems. A job that names an
  environment passes PG002 whether or not anyone has to approve it.
- A tag trigger is not a hard gate. Someone who can push to the repository can
  usually push a tag too. The controls that hold are an environment with
  required reviewers and tag protection. pubgate treats a tag-only trigger as
  the normal, visible way to release, not as protection.
- Gates are recognised by text matching on `if:` expressions. An unusual
  expression can be missed, or one that looks like a gate can be too weak.
- Reusable workflows (`uses: ./.github/workflows/x.yml` or another repository)
  and composite actions are not followed. A publish inside one is not seen from
  the caller. A workflow with only `workflow_call` is judged on its other
  rules, not on its trigger.
- Publishing through a script, `make` target or release tool that pubgate does
  not know is only found when the step is given a registry secret.
- Preview publishers such as pkg-pr-new, Docker image pushes and GitHub releases
  are not covered.
- A push-to-main release flow that is gated by a release bot (changesets,
  semantic-release) is reported, because the push is what triggers the
  publish. If you accept that, name the reason in a `pubgate:ignore` comment.
- English workflow names and expressions only; it reads YAML, not the expanded
  workflow GitHub runs.
- It reads each file up to 1 MiB and ignores a symlink that leaves the
  workflows directory.

## Development

```sh
make test
make race
make vet
make demo
make secrets   # gitleaks, if installed
```

The only dependency outside the Go standard library is `gopkg.in/yaml.v3`. A
test checks that the program does not link a network package.

## License

MIT. See [LICENSE](LICENSE).

If this tool saved you time, you can support it at [Buy Me a Coffee](https://buymeacoffee.com/ucsurf).
