---
name: cfl
description: "This skill should be used when the user asks about the `cfl` Confluence Cloud CLI: finding, reading, creating or editing Confluence pages, comments, labels, attachments, moving or trashing pages, or a raw REST call through the api passthrough."
metadata:
  version: "0.1.0"
---

# cfl

`cfl` is a Confluence Cloud command-line client for agents. Run it directly. Credentials: a saved `cfl login` first, else `CONFLUENCE_URL`, `CONFLUENCE_EMAIL`, `CONFLUENCE_TOKEN` (an Atlassian API token). `cfl check` verifies them. Never put the token on a command line. Every command takes `-h`.

## Naming a page

PAGE is an id, a page URL on the configured site, or `KEY:Title` (a bare title is refused). One PAGE per call unless the command shows `PAGE...`. A page that does not exist or is not visible exits 1. Exit codes: 0 ok, 1 failure, 2 usage error (nothing sent).

## Common reads

- `cfl page find WORDS... [--space KEY] [--title T] [--label L]` searches pages; `cfl page recent [--space KEY] [--mine]` lists by last change.
- `cfl page view PAGE...` prints header lines and the body as markdown (lossy: for reading only).
- `cfl page children PAGE` lists child pages; `cfl comment list PAGE`, `cfl attachment list PAGE` and `cfl label list PAGE` list those.

List commands print TSV with one header row (`page view` prints header lines and a body). Status goes to stderr: a `more: ...` line means output was capped and names the flag for the rest (`stopped after N requests`: narrow the query), `no results` when empty. Do not add `2>&1` or `2>/dev/null`.

## Common writes

- Edit a page: `cfl page view PAGE --format stripped --body-only > f.xml`, edit, then `cfl page update PAGE --format stripped --file f.xml --expected-version N` (dry run), and again with `--apply`. This keeps macros, comments and formatting. Never feed `page view` markdown back to `page update`.
- Create: `cfl page create --title T (--space KEY | --parent PAGE) --file F` (markdown; `--format raw` for macros, layouts, mentions, page links).
- `cfl comment add PAGE --body TEXT` and `cfl label add PAGE LABEL...` add a footer comment or labels.

## Write safety

- Every write is a dry run until `--apply`: `cfl page create|update|move|delete`, `cfl comment add`, `cfl attachment upload`, `cfl label add|remove`. Show the dry run, then apply. Exception: `cfl api post|put|delete` is SENT right away unless `--dry-run`.
- Ask the user before any `--apply`, before `cfl api post|put|delete` without `--dry-run`, and before `cfl login` (it writes the keychain and config).
- `cfl attachment download` writes local files right away: run it with `--dry-run` first.
- `nothing to do` means no change is needed; nothing was sent.
- Never delete an `ac:inline-comment-marker` unless deleting that text on purpose.
- `cfl page delete` only trashes; it never purges.
- Never write back a body that `page view` cut at `--max-bytes`.

## Deep dive

- [references/setup.md](references/setup.md): `cfl login --token-stdin`, `cfl check` and its `--json` fields, credential order and errors. Read it when a command fails with 401/403 or a TLS error, or before logging in.
- [references/reads.md](references/reads.md): all read commands, flags, columns, JSON fields, warnings. Read it to search, list or view precisely.
- [references/pages-edit.md](references/pages-edit.md): formats, `page create` and `page update` in full. Read it before creating or editing a page body.
- [references/writes.md](references/writes.md): `page move`, `page delete`, `comment add`, `label add|remove`. Read it before any of these.
- [references/attachments.md](references/attachments.md): `attachment list`, `download`, `upload`. Read it for files.
- [references/api.md](references/api.md): `cfl api get|post|put|delete|search|describe`. Read it for anything the commands do not cover.

`cfl version` prints the version, the same as `cfl --version`. A mistyped command exits 2 with one `error:` line naming the right `-h`.
