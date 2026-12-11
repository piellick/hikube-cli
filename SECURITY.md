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
`--debug` output masks the API key but prints responses in full.

## Scope

This project covers the `hikube` command line tool. Problems in the Hikube
platform or in its API should be reported to Hikube.
