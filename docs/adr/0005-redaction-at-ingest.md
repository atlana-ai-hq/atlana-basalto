# ADR 5: Redaction at ingest

- Status: accepted; extended by [ADR 19](0019-redact-on-output-too.md), which redacts on output too
- Date: 2026-12-04

## Context

Prompts and errors can contain tokens, keys and passwords.

## Decision

Secrets are redacted before anything touches disk: GitHub, AWS and JWT tokens, `Bearer` values, PEM blocks, values of `*KEY/TOKEN/SECRET/PASSWORD*` assignments, and URL credentials. File touches store only the path and operation, never file content, so `.env` files, SSH keys and the like never get in. `redactions` audits the rule and count, never the value. Text is capped at 8 KB (head and tail). `basalto doctor` rescans with the current rules.

## Alternatives

- Redacting at read time: the secret would already be on disk.

## Consequences

Redaction is best effort, and a secret in an unknown format gets through. The folder is 0700 and the file 0600, and `doctor` catches rules added later.
