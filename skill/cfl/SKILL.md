---
name: cfl
description: "This skill should be used when the user asks about the `cfl` Confluence Cloud CLI. Placeholder: reading, attachment download and the raw api passthrough only."
metadata:
  version: "0.1.0"
---

# cfl

`cfl` is a Confluence Cloud command-line client for agents.

## Commands

- `cfl space list` lists spaces sorted by key: columns `key id name type homepage`. `--type` filters, `--limit N` caps (default 25, 0 for all),
- `cfl page find [WORDS...] [--cql Q] [--space KEY] [--title T] [--label L]` searches pages (CQL): columns `id space title updated`, `--json` fields `id,title,space,updated,type,url`. WORDS are one text match, best match first. `--title` is a contains match. With only filters the newest come first. `--cql Q` replaces words and filters (combining is a usage error); `type = page AND` is added unless Q has a type clause. Values are quoted for you. Nothing to search for is a usage error. `--limit N` (default 25, 0 for all); a capped list says `more: N total; --limit 0`.
- `cfl page recent [--space KEY] [--mine]` lists pages by last change, newest first, same columns and `--limit`. `--mine` means pages you contributed to.
- `cfl page view PAGE...` prints each page as header lines (`id title type space version updated url`), a blank line and the body as markdown (`--format raw`: storage XML). PAGE is an id, a page URL on the configured site, or `KEY:Title`; a bare title is refused. `type` is `page` or `live`. Pages are separated by a line `---`. A body is cut at `--max-bytes` (default 32768, 0 for all): the cut says `more: --max-bytes 0`. One failed page does not stop the others, and the exit code is 1.
- `cfl page children PAGE [--depth 1] [--limit 25]` lists child pages: columns `id type title depth parent`, `--json` fields `id,title,type,status,depth,parentId,position`. Direct children come in page-tree order. `--depth 2..10` also lists deeper levels. `type` is not always `page` (folder, whiteboard, database).
- `cfl page ancestors PAGE` lists the pages above PAGE, root first, parent last: columns `id type title`. No `--limit`. Titles take one extra request; on failure they are empty with a `warning:`.
- `cfl comment list PAGE [--inline] [--limit 25]` lists footer comments, or inline ones: columns `id author created parent body` (`--inline`: `id author created resolved body`). Bodies are markdown on one line (`\n` for a break); `--json` keeps real newlines, fields `id,author,authorId,created,parentId,resolved,body`. Authors are names from one lookup; an id it does not know (or a failed lookup, with a `warning:`) stays the account id.
- `cfl attachment list PAGE [--limit 50]` lists files: columns `id title size mediaType updated` (size in bytes), `--json` fields `id,title,size,mediaType,pageId,version,created`.
- `cfl attachment download (ID... | --page PAGE [--name GLOB]) [--dir DIR] [--dry-run] [--force]` saves files (the only command that writes local files; it changes nothing in Confluence). ID is `att123` or `123`; `--name` is a case-insensitive glob on the title. Everything is planned first; a problem (missing `--dir`, existing file without `--force`, unsafe name, unknown id) is one `error:` line, nothing written, exit 1. `--dry-run` prints `would save ID NAME (N bytes) to PATH` per file and downloads nothing. Output `saved ID NAME (N bytes) to PATH`. One failed file does not stop the others (exit 1). `--json` fields `id,title,size,pageId,path,dryRun,overwrite`.
- `cfl label list PAGE [--limit 25]` lists labels: columns `name prefix id`, `--json` fields `id,name,prefix`.
- Every PAGE above is an id, a page URL on the configured site, or `KEY:Title`; one PAGE per call. A page that does not exist or is not visible exits 1 with `page ID not found or not visible to this account`.
- `cfl api get PATH [--max-bytes 65536]` prints the response body of a GET as received. PATH is site-relative and starts `/wiki/` (a query string is allowed; a URL, `..`, `%2e`, `%2f` or a backslash is a usage error, nothing sent). A body over `--max-bytes` (0 for all) is cut at a line boundary: `warning: body cut at N bytes` and `more: --max-bytes 0`. A 2xx answer that is not JSON is an error.
- `cfl api post|put|delete PATH [--body JSON|@file|-] [--dry-run] [--json]` is SENT right away: `--dry-run` prints `would POST PATH (N bytes)` plus the compact body and sends nothing (`dry run: drop --dry-run to send` on stderr; with `--json` one line `dryRun,method,path,body`). `--body` is JSON text, `@FILE` or `-` for stdin and is checked as JSON first (usage error otherwise).
- `cfl api search WORDS... [--method M] [--limit 20]` finds endpoints offline (`METHOD PATH summary`; no match exits 1); `cfl api describe METHOD PATH` shows parameters, body and any `cfl` command that wraps it. No credentials needed.
- `cfl page create` and `cfl page update` write pages (dry run unless `--apply`); details in [references/writes.md](references/writes.md). To only READ, use the default `--format markdown`. To EDIT a page: `cfl page view PAGE --format hybrid --body-only > f.md`, change only the markdown parts and keep every ```storage island as is, then `cfl page update PAGE --format hybrid --file f.md --expected-version N` (dry run), then add `--apply`. Never delete an island holding `ac:inline-comment-marker` unless you mean to delete that text. `--format raw` is for handling storage XML yourself.
- Read details: [references/reads.md](references/reads.md).
- `cfl version` prints the version, the same as `cfl --version`.

Output is TSV with one header row. Status goes to stderr: `more: --limit 0` when the list was capped, `no results` when empty. Do not add `2>&1` or `2>/dev/null`.

Credentials: `CONFLUENCE_URL`, `CONFLUENCE_EMAIL`, `CONFLUENCE_TOKEN` (an Atlassian API token). Never put the token on a command line. An auth error names where the credential came from, never its value.

Every command takes `-h`. A mistyped command exits 2 with one `error:` line naming the right `-h`.
