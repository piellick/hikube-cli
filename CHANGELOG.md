# Changelog

All notable changes to this project are documented in this file. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the
project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- The API document is updated to the latest published version: four
  operations (`billing get-project-usage`,
  `kubernetes get-cluster-control-plane-status`,
  `network list-project-subnets`, `network list-subnet-members`), new
  response fields (load balancers and status details of Kubernetes clusters,
  disk sources, …) and the error codes added since, such as 10009 (invalid
  page request) and 10010 (resource being deleted).
- Pagination on the 22 list operations, as in the AWS CLI: the new
  `--page-size` and `--page-token` parameters of the API, plus `--max-items`,
  `--starting-token` and `--no-paginate`. A list is still complete by
  default: when the API answers in pages, every page is read.

## [1.0.1] - 2026-12-14

### Security

- The API key could be sent to another server: it travels in a header of its
  own, which was forwarded when the endpoint answered with a redirect, even to
  another host or to plain HTTP. Redirects are no longer followed; a redirect
  is reported as an error.
- A plain `http://` endpoint was accepted silently, sending the API key
  unencrypted. The endpoint must now use HTTPS, unless it points to localhost
  or the new `--allow-http` option is given.
- `kubernetes update-kubeconfig` merged the user entry returned by the API as
  it was, including `exec` or `auth-provider` settings that make `kubectl` run
  a command, or settings that make it read local files. Only credentials
  carried by the kubeconfig itself are accepted now (`client-certificate-data`,
  `client-key-data`, `token`); YAML anchors and aliases are refused.
- `--debug` printed requests and responses in full, including kubeconfigs, S3
  credentials and passwords. The values of fields that look like secrets are
  now masked, as well as cookie headers.

### Added

- `--allow-http`, to accept a plain HTTP endpoint on another machine.
- `examples/justfile`, a [just](https://just.systems) file for day-to-day
  operations: active profile, catalogue and prices, instances, Kubernetes
  clusters, buckets, PostgreSQL, and any operation from a YAML document. The
  tests run each of its recipes against a simulated API.
- `examples/devbox.json`, a [Devbox](https://www.jetify.com/devbox)
  environment for that justfile: `devbox shell` provides `just`, `fzf`,
  `kubectl` and the AWS CLI at pinned versions, builds the pinned `hikube`
  into the project, and exports the active profile.
- README: why the CLI, a justfile and Devbox work well together.

### Fixed

- An option given together with `--cli-input-json` or `--cli-input-yaml`
  replaces the value of the document, but that value was still checked: a
  skeleton holding `name: ""` was refused even with `--name`. The replaced
  value is no longer read.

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

[Unreleased]: https://github.com/piellick/hikube-cli/compare/v1.0.1...HEAD
[1.0.1]: https://github.com/piellick/hikube-cli/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/piellick/hikube-cli/releases/tag/v1.0.0
