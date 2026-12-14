# Changelog

## 0.1.0 - 2026-12-16

- Reads `.github/workflows/*.yml` and `*.yaml` offline.
- Recognises publishing to npm, PyPI, crates.io and RubyGems: the usual actions
  (`pypa/gh-action-pypi-publish`, `rubygems/release-gem`, `katyo/publish-crates`,
  `changesets/action`, `JS-DevTools/npm-publish`, maturin) and commands
  (`npm publish`, `pnpm publish`, `yarn npm publish`, `twine upload`, `uv publish`,
  `poetry publish`, `cargo publish`, `gem push`, `rake release`, `semantic-release`).
- Eight rules, PG001 to PG008.
- Output as text, JSON or SARIF 2.1.0 with line and column. Exit 0 clean, 1
  findings, 2 tool error.
- `--strict` turns warnings into failures, `--disable` skips rules, and a
  `# pubgate:ignore PG002` comment silences one finding.
