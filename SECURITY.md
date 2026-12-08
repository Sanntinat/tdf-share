# Security policy

tdf-share handles sensitive files, so security reports get priority over everything else.

## Reporting a vulnerability

Please don't open a public issue. Use GitHub's private vulnerability reporting instead: go to the **Security** tab of this repository and click **Report a vulnerability**.

Include what you found, how to reproduce it, and what an attacker could do with it. You'll get an answer within a week. Once a fix is out, you'll be credited in the release notes unless you prefer otherwise.

## Supported versions

Until 1.0, only the latest release and `main` get security fixes.

## Scope

In scope: the code in this repository, including the backend, the web app, the Dockerfiles, the compose file and the configuration in `deploy/`.

Out of scope:

- The development defaults documented as such (sample users, `changeme` passwords, `secret` client secrets). [docs/self-hosting.md](docs/self-hosting.md) explains how to change them.
- Vulnerabilities in OpenTDF, Keycloak or other upstream projects. Report those to their maintainers; if tdf-share's configuration makes one worse, that part is in scope.
