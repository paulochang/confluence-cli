# Changelog

## 0.1.0 (unreleased)

- Scaffold of the `cfl` Confluence Cloud CLI: `cfl --help`, `cfl help`, `cfl -h` at every level, `cfl --version` and `cfl version`. The Confluence commands follow docs/plan.md.
- `cfl space list [--type global|personal] [--limit 25] [--json]`: lists spaces (key, id, name, type, homepage) from the Confluence Cloud v2 API, sorted by key. Credentials come from `CONFLUENCE_URL`, `CONFLUENCE_EMAIL` and `CONFLUENCE_TOKEN` (the keychain login arrives with `cfl login`). `--limit 0` lists everything, 250 per request, at most 200 requests.
- `cfl page view PAGE... [--format markdown|storage] [--max-bytes 32768] [--json]`: prints pages as `key: value` header lines (id, title, type page|live, space, version, updated, url), a blank line and the body, converted from storage format to markdown locally. PAGE is an id, a page URL on the configured site (parsed, never fetched) or `KEY:Title`. Several pages are separated by a `---` line; one failure does not stop the others (exit 1).
- `cfl page find [WORDS...] [--cql Q] [--space KEY] [--title T] [--label L] [--limit 25] [--json]` and `cfl page recent [--space KEY] [--mine] [--limit 25] [--json]`: list pages through the v1 CQL search (columns id, space, title, updated). Values are quoted and escaped in the CQL; `--cql` replaces words and filters and gets `type = page AND` unless it has a type clause. A capped list says `more: N total; --limit 0`. Paging uses only the cursor of the server's next link, on our own path.
- `cfl page children PAGE [--depth 1] [--limit 25] [--json]`: lists child pages (id, type, title, depth, parent). `--depth 1` uses `direct-children` (page-tree order; depth and parent filled in), `--depth 2..10` uses `descendants`. Other child kinds (folder, whiteboard, database) show in `type`.
- `cfl page ancestors PAGE [--json]`: lists the ancestors, root first (id, type, title). Titles come from one extra `GET /pages?id=...` request; if it fails the titles are empty and one `warning:` is printed.
- `cfl comment list PAGE [--inline] [--limit 25] [--json]`: lists footer or inline comments (id, author, created, parent or resolved, body). Author names come from one deduplicated `users-bulk` read; an id the server drops, or a failed lookup (with a `warning:`), shows the account id. Bodies are converted to markdown and shown on one line.
- `cfl attachment list PAGE [--limit 50] [--json]` (id, title, size, mediaType, updated) and `cfl label list PAGE [--limit 25] [--json]` (name, prefix, id).
- Converter: a mention that has `ri:userkey` and no `ri:account-id` renders as `@user:<userkey>` (the case the probe saw in real comments; covered by a test).
- Placeholder agent skill in `skill/cfl`.
