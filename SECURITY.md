# Security policy

`hikube` handles cloud credentials: reports of security problems are taken
seriously.

## Reporting a vulnerability

Please do not open a public issue for a security problem.

Use GitHub's private reporting instead: on the repository page, open the
**Security** tab and choose **Report a vulnerability**. If that button is not
available, open an issue that only asks for a private contact, without any
detail of the problem.

Please include the version (`hikube --version`), what you observed and how to
reproduce it. Remove API keys and other secrets from anything you send:
`--debug` output masks the API key and the fields whose name says they are
secret, but it goes by field name and cannot know everything.

## What the tool guarantees

- The API key is stored in a file readable by its owner only, is never
  accepted on the command line, and is masked wherever the tool prints it.
- The key is sent to the configured endpoint and nowhere else: redirects are
  never followed, an endpoint must use HTTPS unless it is on the local machine
  or `--allow-http` is given, and TLS certificates are verified unless
  `--no-verify-ssl` is given.
- `--debug` logs mask the values of fields that look like secrets (passwords,
  tokens, keys, credentials, kubeconfigs, user data).
- `kubernetes update-kubeconfig` only merges credentials carried by the
  kubeconfig itself. A kubeconfig that would make `kubectl` run a command
  (`exec`, `auth-provider`) or read local files is refused.

## What it relies on

- **The endpoint is trusted with the key.** Whoever can change `endpoint_url`,
  `--endpoint-url` or `HIKUBE_ENDPOINT_URL` (a shell profile, a `.envrc`, a CI
  variable) decides where the key is sent. `hikube configure list` shows the
  endpoint in use and where it comes from.
- **The environment is trusted.** Proxy and certificate variables
  (`HTTPS_PROXY`, `SSL_CERT_FILE`, `HIKUBE_CA_BUNDLE`) are honoured.
- **Output is not filtered.** A command prints what the API returns,
  including secrets that are shown only once.

## Scope

This project covers the `hikube` command line tool. Problems in the Hikube
platform or in its API should be reported to Hikube.
