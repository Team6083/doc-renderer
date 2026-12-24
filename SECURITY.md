# Security policy

## Reporting a vulnerability

Please do not open a public issue for security problems. Report them privately
through GitHub's "Report a vulnerability" feature on the repository's Security tab
(private vulnerability reporting). Include the affected version, steps to
reproduce, and the impact you observed.

We aim to acknowledge reports within a few working days and to publish a fix and a
release note once a fix is available.

## Supported versions

Only the latest release receives security fixes.

## Scope notes

* The service validates bearer JWTs from the configured OIDC issuer and keeps no
  sessions or secrets of its own.
* Templates are trusted code: only people who may change the service should be able
  to change `TEMPLATES_DIR`. Data sent by callers is untrusted; it reaches Typst only
  as a JSON file and is never evaluated.
* Each render runs Typst as a child process with an empty environment, in its own
  temporary directory that is deleted afterwards. Typst cannot read files outside it,
  and packages are never downloaded.
* Request data may be personal data. It is not stored, and must not appear in logs or
  metric labels; report it as a vulnerability if it does.
* Never include tokens or real request data in reports.
