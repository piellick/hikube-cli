# hikube-cli

[![CI](https://github.com/piellick/hikube-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/piellick/hikube-cli/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

`hikube` is a command line interface for the [Hikube](https://hikube.cloud)
cloud platform. It follows the conventions of the AWS CLI, so that anyone who
knows `aws` already knows how to use it:

```console
$ hikube instance list-instance-types --output table --query 'instanceTypes[?vcpu <= `4`]'
$ hikube instance create-instance --name web-1 --instance-type u1.medium \
    --image ubuntu-24.04 --disks name=web-1-system,size=20 --network publicIpv4=true
$ hikube instance wait instance-ready --name web-1
$ hikube kubernetes update-kubeconfig --name prod
```

> **Unofficial project.** This CLI is a community project. It is not
> published, endorsed or supported by Hikube. The Hikube API is in preview
> (`v1alpha1`) and may change.

> **Status: early version.** The test suite runs against a simulated API. The
> commands have not all been exercised against a live Hikube project yet:
> please report anything that does not behave as documented.

## Contents

- [Features](#features)
- [Installation](#installation)
- [Getting started](#getting-started)
- [Command structure](#command-structure)
- [Parameters](#parameters)
- [Output](#output)
- [Pagination](#pagination)
- [Configuration](#configuration)
- [Waiters](#waiters)
- [Kubernetes clusters](#kubernetes-clusters)
- [Object storage and the AWS CLI](#object-storage-and-the-aws-cli)
- [Automating with just](#automating-with-just)
- [Why the CLI, just and Devbox together](#why-the-cli-just-and-devbox-together)
- [Compatibility with the AWS CLI](#compatibility-with-the-aws-cli)
- [Exit codes](#exit-codes)
- [Troubleshooting](#troubleshooting)
- [How it works](#how-it-works)
- [Development](#development)
- [Security](#security)

## Features

- **Every operation of the Hikube public API**: 13 services (instances,
  disks, networks, GPUs, Kubernetes, object storage, PostgreSQL, MariaDB,
  MongoDB, Redis, RabbitMQ, backups, billing) and 151 operations.
- **The AWS CLI grammar**: `hikube <service> <operation> [parameters]`, with
  the same shorthand and JSON syntax for parameters, `file://` values,
  `--cli-input-json`, `--cli-input-yaml` and `--generate-cli-skeleton`.
- **The AWS CLI output options**: `--output json|yaml|text|table`, `--query`
  with [JMESPath](https://jmespath.org), and a pager.
- **Profiles** in `~/.hikube/config` and `~/.hikube/credentials`, with the
  INI layout of `~/.aws`, plus `HIKUBE_*` environment variables.
- **Waiters** to block until a resource is ready, stopped or deleted.
- **`kubernetes update-kubeconfig`**, the equivalent of
  `aws eks update-kubeconfig`.
- **A bridge to the real AWS CLI** for S3: `--aws-profile` saves the S3
  credentials of a bucket user as an AWS profile.
- **Built-in documentation**: `hikube help`, `hikube <service> help` and
  `hikube <service> <operation> help` describe every parameter.
- A single static binary for Linux, macOS and Windows. No runtime, no
  dependency.
- **A ready-made kit for teams** in [`examples/`](examples): a justfile of
  day-to-day recipes and the Devbox environment that provides its tools.

## Installation

With Go 1.22 or later:

```sh
go install github.com/piellick/hikube-cli/cmd/hikube@latest
```

From the sources:

```sh
git clone https://github.com/piellick/hikube-cli.git
cd hikube-cli
make build            # creates bin/hikube
```

Release archives for Linux, macOS and Windows (amd64 and arm64) are attached
to the [GitHub releases](https://github.com/piellick/hikube-cli/releases)
when a version is tagged.

Shell completion is available for bash, zsh, fish and PowerShell:

```sh
source <(hikube completion bash)      # see: hikube completion --help
```

## Getting started

1. In the Hikube console, open the settings of your project and create an
   **API key**. A key belongs to one project and carries a scope (`read`,
   `write` or `admin`). The console shows the key once, with a sample call:
   the project ID is the UUID that follows `/projects/` in that call.

2. Save the key and the project in the default profile:

   ```console
   $ hikube configure
   Hikube API Key [None]: sk_hk_…
   Default project ID [None]: 11111111-2222-3333-4444-555555555555
   Default output format [None]: json
   ```

3. Run a first command:

   ```console
   $ hikube instance list-instance-types
   $ hikube instance list-instances --output table
   ```

## Command structure

```
hikube [global options] <service> <operation> [parameters]
```

```console
$ hikube help                              # services and global options
$ hikube instance help                     # operations of a service
$ hikube instance create-instance help     # parameters of an operation
```

Operation names are the names of the Hikube API in lower case with dashes:
`CreateInstance` is `create-instance`, `ListVPCs` is `list-vpcs`. The
parameters of the request body become options: `instanceType` is
`--instance-type`. A boolean parameter has a positive and a negative form:
`--automatic-restart` and `--no-automatic-restart`.

### Global options

| Option | Description |
| --- | --- |
| `--profile` | Use a specific profile of the configuration files. |
| `--project-id` | The project to operate on. Overrides the profile. |
| `--output` | `json` (default), `yaml`, `text` or `table`. |
| `--query` | A JMESPath query to filter the response. |
| `--endpoint-url` | Override the API endpoint. Must be an `https` URL, unless it points to localhost. |
| `--allow-http` | Accept a plain HTTP endpoint on another machine. The API key is then sent unencrypted. |
| `--debug` | Log the configuration sources, requests and responses to stderr, with secrets masked. |
| `--no-verify-ssl` | Do not verify the TLS certificate of the endpoint. |
| `--ca-bundle` | A PEM file of additional certificate authorities. |
| `--cli-read-timeout` | Seconds to wait for a response (60, `0` for no limit). |
| `--cli-connect-timeout` | Seconds to wait for a connection (60, `0` for no limit). |
| `--no-cli-pager` | Do not send the output through a pager. |
| `--version` | Print the version of the CLI and of the embedded API document. |

## Parameters

Simple values are passed as they are. Structures and lists accept the
**shorthand syntax** of the AWS CLI or **JSON**:

```sh
# Shorthand: key=value pairs, lists separated by spaces
hikube instance create-instance --name web-1 \
  --instance-type u1.medium --image ubuntu-24.04 \
  --disks name=web-1-system,size=20 name=web-1-data,size=100,encrypted=true \
  --network 'publicIpv4=true,firewall={enabled=true,allowedInboundPorts=[22,443]}' \
  --ssh-keys "ssh-ed25519 AAAA… me@laptop"

# JSON
hikube instance create-instance --name web-1 \
  --instance-type u1.medium --image ubuntu-24.04 \
  --disks '[{"name":"web-1-system","size":20}]' \
  --network '{"publicIpv4":true}'
```

A value can be read from a file with `file://`:

```sh
hikube instance create-instance --name web-1 --user-data file://cloud-init.yaml …
```

The whole request can also come from a document. `--generate-cli-skeleton`
prints one to fill in, without calling the API:

```sh
hikube instance create-instance --generate-cli-skeleton > instance.json
$EDITOR instance.json
hikube instance create-instance --cli-input-json file://instance.json

# The same in YAML
hikube instance create-instance --generate-cli-skeleton yaml-input > instance.yaml
hikube instance create-instance --cli-input-yaml file://instance.yaml
```

Options given on the command line replace the values of the document, which
are then not even checked: a skeleton that still says `name: ""` works with
`--name web-1`.
`--generate-cli-skeleton output` prints a sample of the response instead.

Parameters are checked against the API document before anything is sent
(types, lengths, ranges, patterns, allowed values). Set
`parameter_validation = false` in a profile to let the API do all the
checking, for example when the platform is ahead of the embedded document.

## Output

```sh
hikube instance list-instances                      # JSON
hikube instance list-instances --output yaml
hikube instance list-instances --output table
hikube instance list-instances --output text        # tab-separated, for scripts
```

`--query` filters the response with JMESPath, as in the AWS CLI:

```sh
# A table of selected columns
hikube instance list-instances --output table \
  --query 'instances[].{Name:name,Type:instanceType,Status:status}'

# One value for a script
status=$(hikube instance get-instance --name web-1 --query status --output text)
```

When the output goes to a terminal it is sent through a pager (`less` by
default, which stays out of the way when the output fits on the screen). Use
`--no-cli-pager`, or set `HIKUBE_PAGER` or the `cli_pager` setting to an
empty value, to disable it.

## Pagination

The list operations accept the pagination options of the AWS CLI. By default
a list is complete: without options the API returns every item, and when it
answers in pages the CLI reads them all and prints one list.

```sh
# Read the list 50 items per request: the output is still the whole list
hikube instance list-instances --page-size 50

# At most 20 items; the output then carries a NextToken to continue from
hikube instance list-instances --max-items 20
hikube instance list-instances --max-items 20 --starting-token <NextToken>

# One request, the page as the API returns it, nextPageToken included
hikube instance list-instances --page-size 50 --no-paginate
hikube instance list-instances --page-size 50 --page-token <nextPageToken>
```

`--query` applies to the complete list. Paginated operations show these
options in `hikube <service> <operation> help`.

## Configuration

Settings are looked up in this order: command line options, environment
variables, then the profile in the configuration files.

| Setting | Option | Environment variable | Configuration file |
| --- | --- | --- | --- |
| API key | | `HIKUBE_API_KEY` | `api_key` in `~/.hikube/credentials` |
| Project | `--project-id` | `HIKUBE_PROJECT_ID` | `project_id` |
| Profile | `--profile` | `HIKUBE_PROFILE` | |
| Output format | `--output` | `HIKUBE_DEFAULT_OUTPUT` | `output` |
| Endpoint | `--endpoint-url` | `HIKUBE_ENDPOINT_URL` | `endpoint_url` |
| Pager | `--no-cli-pager` | `HIKUBE_PAGER` | `cli_pager` |
| Attempts per request | | `HIKUBE_MAX_ATTEMPTS` | `max_attempts` (3) |
| CA bundle | `--ca-bundle` | `HIKUBE_CA_BUNDLE` | `ca_bundle` |
| Parameter validation | | | `parameter_validation` (true) |
| File locations | | `HIKUBE_CONFIG_FILE`, `HIKUBE_SHARED_CREDENTIALS_FILE` | |

When `--profile` is given explicitly, the API key and the project of that
profile win over `HIKUBE_API_KEY` and `HIKUBE_PROJECT_ID`: asking for a
profile never silently uses the credentials of another one.

The files use the layout of the AWS CLI:

```ini
# ~/.hikube/credentials
[default]
api_key = sk_hk_…

[staging]
api_key = sk_hk_…
```

```ini
# ~/.hikube/config
[default]
project_id = 11111111-2222-3333-4444-555555555555
output = json

[profile staging]
project_id = 66666666-7777-8888-9999-000000000000
output = table
```

```console
$ hikube configure --profile staging       # interactive
$ hikube configure set output table        # one setting
$ hikube configure get project_id
$ hikube configure list                    # what is in use, and where it comes from
$ hikube configure list-profiles
```

An API key is bound to one project: a profile is the natural unit for a
project.

## Waiters

The Hikube API is asynchronous: creating, updating or deleting a resource
returns at once and the change is applied in the background. A waiter blocks
until it is done, which makes scripts straightforward:

```sh
hikube instance create-instance --cli-input-json file://instance.json
hikube instance wait instance-ready --name web-1

hikube instance stop-instance --name web-1
hikube instance wait instance-stopped --name web-1

hikube kubernetes delete-cluster --name old
hikube kubernetes wait cluster-deleted --name old
```

`hikube <service> wait help` lists the waiters of a service. A waiter prints
nothing, polls every 5 seconds up to 120 times (`--delay`, `--max-attempts`),
and exits with status 255 if the resource fails or the time runs out.

## Kubernetes clusters

```sh
hikube kubernetes update-kubeconfig --name prod
kubectl get nodes
```

The command downloads the kubeconfig of a managed cluster and merges it into
your kubeconfig file (`--kubeconfig`, else the first file of `KUBECONFIG`,
else `~/.kube/config`), leaving every other cluster, user and context
untouched. The context is named `hikube-<cluster>` (`--alias` to choose
another name) and becomes the current one unless `--keep-current-context` is
given. `--dry-run` prints the kubeconfig instead of writing it.

The kubeconfig of a cluster grants full administrator access: it requires an
API key with the `admin` scope.

A kubeconfig can do more than hold credentials: it can tell `kubectl` to run
a command or to read files on your machine. From the kubeconfig returned by
the API, the user entry is therefore only accepted with credentials carried by
the file itself (`client-certificate-data`, `client-key-data`, `token`).
Anything else, such as `exec`, `auth-provider` or `tokenFile`, is refused and
nothing is written. `hikube kubernetes get-cluster-kubeconfig` prints what the
API returns, untouched, if you need to look at it.

## Object storage and the AWS CLI

Hikube object storage speaks the S3 protocol. `hikube bucket` manages the
buckets and their users; objects are handled with any S3 tool, starting with
the AWS CLI itself.

`--aws-profile` saves the S3 credentials returned when a user is created (they
are shown only once) as a profile of the AWS CLI, together with the S3
endpoint of the bucket:

```sh
hikube bucket create-bucket --name assets
hikube bucket wait bucket-ready --name assets
hikube bucket list-buckets --query 'buckets[].[name,bucketName,endpoint]' --output table

# <bucket> is the bucketName value listed above
hikube bucket create-user --bucket-name <bucket> --username app --aws-profile hikube-app

aws s3 ls s3://<bucket> --profile hikube-app
aws s3 cp ./logo.png s3://<bucket>/ --profile hikube-app
```

The same option exists on `hikube bucket rotate-user-credentials`. An AWS
profile that already exists is only updated if it points to the same
endpoint, so that a typo cannot overwrite your AWS credentials. The
`endpoint_url` setting of a profile requires AWS CLI 2.13 or later.

## Automating with just

[`examples/justfile`](examples/justfile) is a ready-made
[just](https://just.systems) file for day-to-day operations: copy it into your
own repository and adapt it. It remembers an active profile, so that the same
short commands work on whichever project you selected:

```sh
just                                   # list the recipes, grouped by product
just profile-switch                    # choose the active profile in a menu (fzf)
just instance-types                    # catalogue; `just prices gpu` for a price list
just instance-create web-1             # create, then wait until it is ready
just template kubernetes create-cluster > cluster.yaml
just cluster-create prod cluster.yaml  # create from the document, then wait
just cluster-kubeconfig prod           # merge the kubeconfig, then kubectl get nodes
just inventory                         # everything the project holds
```

Recipes that delete something ask for confirmation first. The file needs just
1.27 or later and bash. The tests of the CLI run every one of its recipes
against a simulated API, so the example cannot drift from the commands,
options and response members it relies on.

### The tools, with Devbox

[`examples/devbox.json`](examples/devbox.json) goes with the justfile. With
[Devbox](https://www.jetify.com/devbox) installed, `devbox shell` opens a
shell that has everything the recipes use, at pinned versions and apart from
what is installed on your system: `hikube`, `just`, `fzf`, `kubectl` and the
AWS CLI.

```sh
cd examples                        # or your copy of justfile, devbox.json and devbox.lock
devbox shell                       # the first run downloads the tools and builds hikube
hikube configure --profile demo    # once per Hikube project
just profile-set demo
just inventory
```

`hikube` is not packaged for Nix: the environment builds the version named by
`HIKUBE_CLI_VERSION` in `devbox.json` (a release tag or a commit) with
`go install`, into `.local/bin` of the project, once per version;
`devbox run hikube-install` builds it again. The shell also exports
`HIKUBE_PROFILE` from `.hikube_profile`, the file the justfile writes, so that
a `hikube` command typed by hand uses the active profile too.

Credentials stay where they are without Devbox: `~/.hikube`, `~/.aws` and
your kubeconfig. In your own repository, add `.devbox/`, `.local/` and
`.hikube_profile` to `.gitignore`.

## Why the CLI, just and Devbox together

Each of the three is useful alone. Together they turn the Hikube API into
something a whole team runs the same way.

| Layer | The question it answers | What it brings |
| --- | --- | --- |
| `hikube` | What can I do? | Every operation of the API behind one grammar, checked before it is sent, with structured output, waiters and exit codes: the building block of any script. |
| `justfile` | How do we do it here? | The procedures of the team as short, named commands: create, wait, then show; a confirmation before deleting; one active profile for every command. The file is versioned and reviewed like code. |
| `devbox.json` | With which tools? | The same versions of `hikube`, `just`, `kubectl`, `fzf` and the AWS CLI for everyone, apart from what each machine has installed. |

What the combination changes in practice:

- **Getting started takes three commands**: `devbox shell`,
  `hikube configure`, `just`. There is no installation guide to follow and no
  "which version do you have?".
- **Nothing is hidden.** A recipe is a few `hikube` command lines:
  `just --show <recipe>` prints them, and anyone can copy one and adapt it.
  The justfile documents the CLI by example.
- **A procedure is written once.** "Create the cluster, wait until it is
  ready, fetch its kubeconfig" stops being a page of a wiki that each person
  retypes: it is one recipe, and fixing it fixes it for everyone.
- **The same command runs on a laptop and in a pipeline**:
  `devbox run -- just inventory` gives a CI job the tools and the recipe a
  person uses, with `HIKUBE_API_KEY` and `HIKUBE_PROJECT_ID` in the
  environment instead of a profile.
- **Upgrades are one reviewed change.** The version of the CLI is pinned in
  `devbox.json`, next to the recipes that depend on its options: moving to a
  new version and adapting a recipe go in the same commit, and everyone gets
  both at the next `devbox shell`.
- **Every layer stays optional.** The recipes only need `hikube` and `just`
  on the `PATH`, however they got there, and the CLI needs neither of the
  other two.

## Compatibility with the AWS CLI

The goal is that habits, script patterns and tooling built around `aws`
carry over. What is the same:

| | AWS CLI | hikube |
| --- | --- | --- |
| Grammar | `aws <service> <operation>` | `hikube <service> <operation>` |
| Help | `aws ec2 help` | `hikube instance help` |
| Parameters | shorthand, JSON, `file://` | same syntax |
| Input documents | `--cli-input-json`, `--cli-input-yaml`, `--generate-cli-skeleton` | same |
| Output | `--output json\|yaml\|text\|table`, `--query` | same |
| Global options | `--profile`, `--endpoint-url`, `--debug`, `--no-verify-ssl`, `--ca-bundle`, `--cli-read-timeout`, `--cli-connect-timeout`, `--no-cli-pager` | same |
| Configuration | `~/.aws/config`, `~/.aws/credentials`, `aws configure` | `~/.hikube/config`, `~/.hikube/credentials`, `hikube configure` |
| Environment | `AWS_PROFILE`, `AWS_DEFAULT_OUTPUT`, `AWS_PAGER`, … | `HIKUBE_PROFILE`, `HIKUBE_DEFAULT_OUTPUT`, `HIKUBE_PAGER`, … |
| Waiters | `aws ec2 wait instance-running` | `hikube instance wait instance-running` |
| Pagination | `--max-items`, `--starting-token`, `--page-size`, `--no-paginate` | same, on the list operations |
| Kubernetes | `aws eks update-kubeconfig` | `hikube kubernetes update-kubeconfig` |
| Error messages | `An error occurred (Code) when calling the X operation: …` | same format |
| Exit codes | 0, 130, 252, 253, 254, 255 | same |

What differs, because the platforms differ:

- **The operations are those of Hikube**, not of AWS: `hikube instance
  create-instance`, not `aws ec2 run-instances`. This CLI is not a drop-in
  replacement for `aws`; for S3, use the AWS CLI itself (see above).
- **A project instead of a region.** There is no `--region`; an API key is
  bound to a project, selected with `project_id` or `--project-id`.
- **One API key** instead of an access key and a secret key. There is no
  request signing, SSO, role or `credential_process`.
- **Stricter transport rules.** AWS requests are signed and the secret key
  never leaves your machine; a Hikube request carries the API key itself. So
  the endpoint must use HTTPS (plain HTTP is accepted for localhost, or with
  `--allow-http`), redirects are never followed, and `--debug` masks secrets.
- Not implemented: `--color`, `--cli-auto-prompt`, `--cli-binary-format`,
  the `yaml-stream` output and `aws configure` subcommands other than `get`,
  `set`, `list` and `list-profiles`.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success. |
| 1 | `hikube configure get` on a setting that is not set. |
| 130 | Interrupted (Ctrl-C). |
| 252 | Invalid command line: unknown command or option, invalid parameter value. |
| 253 | Invalid or missing configuration: no credentials, no project, unknown profile, endpoint that is not HTTPS. |
| 254 | The API answered with an error. |
| 255 | Anything else: network failure, redirect, refused kubeconfig, waiter failure or timeout. |

## Troubleshooting

- `--debug` shows where each setting comes from, and every request and
  response. The API key is masked, and so are the values of the fields whose
  name says they are secret (passwords, tokens, keys, credentials,
  kubeconfigs, user data). Masking goes by field name: read a log before
  sharing it all the same.
- **"answered … with a redirect"** — redirects are never followed, so that
  the API key cannot be sent to another server. Check the endpoint URL
  (`hikube configure list` shows where it comes from).
- **"does not use HTTPS"** — the endpoint is a plain `http://` URL on another
  machine. Use `https://`, or add `--allow-http` if you accept that the key
  travels unencrypted.
- **HTTP 403, code 10002** — the key is missing, invalid, expired, or belongs
  to another project than the one requested, or its scope does not allow the
  operation (`read` for lists, `write` to change resources, `admin` for
  kubeconfigs).
- **HTTP 429, code 10008** — rate limit. The CLI retries on its own, waiting
  as long as the API asks; raise `max_attempts` for long scripts.
- `hikube configure list` shows which key, project and endpoint are in use.
- Requests that are safe to repeat are retried on network errors and on
  HTTP 502, 503 and 504, with exponential backoff.

## How it works

No command is written by hand. Like the AWS CLI with its service models, the
commands, options, help texts, validation rules and output shapes are built at
startup from the API document published by Hikube
([`api/hikube-public.swagger.json`](api/hikube-public.swagger.json)), a
trimmed copy of which is embedded in the binary.

Following a new version of the API is therefore one command:

```sh
make update-spec      # download the document, rebuild the model, run the tests
```

New services, operations and parameters appear in the CLI without any code
change. `hikube --version` prints the version of the embedded document.

Only the commands that have no equivalent in the API are written by hand:
`configure`, `wait`, `kubernetes update-kubeconfig` and `--aws-profile`.

## Development

```sh
make build        # bin/hikube
make test         # tests with the race detector
make check        # what the CI checks
make lint         # golangci-lint
make help         # every target
```

The tests need no account: they run the CLI against a simulated API. The one
that runs the recipes of `examples/justfile` is skipped when `just` is not
installed. See [CONTRIBUTING.md](CONTRIBUTING.md) for the layout of the code.

## Security

- The API key is stored in `~/.hikube/credentials`, created readable by its
  owner only. It is masked by `hikube configure list` and in `--debug` logs.
- There is deliberately no option to pass the key on the command line, where
  it would end up in the shell history and in the process list. Use
  `hikube configure` or `HIKUBE_API_KEY`.
- The key is only ever sent to the configured endpoint: over HTTPS (plain
  HTTP is refused for anything but localhost unless `--allow-http` is given),
  with certificates verified unless `--no-verify-ssl` is given, and never to
  the target of a redirect.
- The endpoint decides where the key goes: treat `endpoint_url`,
  `--endpoint-url` and `HIKUBE_ENDPOINT_URL` with the same care as the key.
  `hikube configure list` shows the endpoint in use and where it comes from.
- `update-kubeconfig` refuses a kubeconfig that would make `kubectl` run a
  command or read local files (see [Kubernetes clusters](#kubernetes-clusters)).
- Secrets returned by the API (S3 credentials, database passwords,
  kubeconfigs) are printed once on standard output: redirect them with care.
  They are masked in `--debug` logs.

To report a vulnerability, see [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE).

Hikube is a trademark of its owner. The API document in `api/` is published
by Hikube at <https://docs.hikube.cloud> and is reproduced here unmodified so
that builds are reproducible.
