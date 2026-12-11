# Changelog

All notable changes to this project are documented in this file. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the
project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.0.0] - 2026-12-11

### Added

- Commands for every operation of the Hikube public API (`v1alpha1`,
  document version 0.1.0): 13 services, 151 operations, generated at startup
  from the embedded API document.
- AWS CLI conventions: `hikube <service> <operation> [parameters]`, shorthand
  and JSON parameter values, `file://`, `--cli-input-json`,
  `--cli-input-yaml`, `--generate-cli-skeleton`.
- Output formats `json`, `yaml`, `text` and `table`, `--query` (JMESPath) and
  a pager.
- Profiles in `~/.hikube/config` and `~/.hikube/credentials`, `HIKUBE_*`
  environment variables, `hikube configure` with `get`, `set`, `list` and
  `list-profiles`.
- Retries with exponential backoff, honouring `Retry-After`.
- Waiters: `hikube <service> wait <resource>-ready|-deleted|…`.
- `hikube kubernetes update-kubeconfig`.
- `--aws-profile` on `bucket create-user` and
  `bucket rotate-user-credentials`, to use buckets with the AWS CLI.
- Shell completion for bash, zsh, fish and PowerShell.

[Unreleased]: https://github.com/piellick/hikube-cli/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/piellick/hikube-cli/releases/tag/v1.0.0
