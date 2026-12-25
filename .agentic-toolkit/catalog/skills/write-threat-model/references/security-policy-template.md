# Security policy template

The root `SECURITY.md`. Fill `<owner>/<repo>`, replace the supported versions with what the project
supports, and drop the last section when the repository has no `docs/THREAT_MODEL.md`.

````markdown
# Security policy

## Supported versions

Only the latest release gets security fixes.

## Reporting a vulnerability

Please do not open a public issue, discussion or pull request for a vulnerability.

Report it privately through GitHub: open the
[Security tab](https://github.com/<owner>/<repo>/security/advisories/new) and choose
**Report a vulnerability**. Include:

- the version or commit you tested
- the steps to reproduce it, or a proof of concept
- what an attacker gains, and what access they need to begin with

## What counts

The [threat model](docs/THREAT_MODEL.md) says who and what this project trusts, and which risks it
accepts. Please check a report against it first.
````
