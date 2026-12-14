# Contributing

Issues and pull requests are welcome.

## Building and testing

You need Go 1.22 or later.

```sh
make build        # bin/hikube
make test         # tests with the race detector
make check        # formatting, vet, tests, generated files
make lint         # golangci-lint, if installed
```

The tests need no Hikube account: they run the whole CLI against a simulated
API (`internal/cli/cli_test.go`). Please add a test with every change of
behaviour.

`examples/justfile` is tested too: `internal/cli/examples_test.go` runs each
of its recipes with the real `just` and the built binary, against a fake API
that answers from the API document. That test is skipped when
[just](https://just.systems) 1.27 or later is not installed; the CI always
runs it. A recipe added to the example needs a line in that test.

`examples/devbox.json` is checked twice: the same test file runs its shell
hook with a fake `go` command, and the Devbox workflow builds the environment
with the real Devbox when something under `examples/` changes. After changing
its packages, refresh `examples/devbox.lock` with `devbox update` in that
directory and commit both files.

## Pull requests

The `main` branch is protected: nothing is pushed to it directly, every change
goes through a pull request, and the `CI passed` check must be green before
merging. That check sums up every job of the CI workflow (tests on Linux,
macOS and Windows, formatting, generated files, lint, release dry run). A job
added to the workflow must be added to the `needs` list of the `passed` job,
or it will not count.

## Layout

| Path | Role |
| --- | --- |
| `api/hikube-public.swagger.json` | The API document published by Hikube, unmodified. |
| `internal/apimodel` | Loads the document into services, operations and parameters; `specgen` builds the trimmed copy that is embedded. |
| `internal/cli` | The commands: generated operations, help, `configure`, `wait`, `update-kubeconfig`, `--aws-profile`. |
| `internal/params` | Parameter values: shorthand and JSON parsing, `file://`, validation, skeletons. |
| `internal/output` | The `json`, `yaml`, `text` and `table` formats, `--query`, the pager. |
| `internal/config` | Profiles, configuration files and environment variables. |
| `internal/client` | HTTP client: authentication, retries, errors, debug log. |
| `internal/ojson` | JSON that keeps the order of object keys. |
| `cmd/hikube` | The entry point. |

## The API document

Commands are not written by hand: they come from the API document. To follow
a new version of the Hikube API:

```sh
make update-spec
```

This downloads the document into `api/`, rebuilds
`internal/apimodel/spec/hikube.min.json` and runs the tests. Commit both
files. The CI fails when the embedded copy does not match the document.

A behaviour that the document cannot express (a waiter, a helper command)
goes into `internal/cli`, next to `wait.go` and `kubeconfig.go`.

## Conventions

- Follow the AWS CLI wherever a behaviour has an equivalent there: option
  names, wording of messages, exit codes.
- `gofmt`, `go vet` and the tests must pass.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org)
  (`feat:`, `fix:`, `docs:`, …).
- Never commit an API key, a kubeconfig or any other credential, including in
  tests and examples: use obviously fake values.
