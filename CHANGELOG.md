# Changelog

## 0.1.0 (unreleased)

- Scaffold of the `cfl` Confluence Cloud CLI: `cfl --help`, `cfl help`, `cfl -h` at every level, `cfl --version` and `cfl version`. The Confluence commands follow docs/plan.md.
- `cfl space list [--type global|personal] [--limit 25] [--json]`: lists spaces (key, id, name, type, homepage) from the Confluence Cloud v2 API, sorted by key. Credentials come from `CONFLUENCE_URL`, `CONFLUENCE_EMAIL` and `CONFLUENCE_TOKEN` (the keychain login arrives with `cfl login`). `--limit 0` lists everything, 250 per request, at most 200 requests.
- `cfl page view PAGE... [--format markdown|storage] [--max-bytes 32768] [--json]`: prints pages as `key: value` header lines (id, title, type page|live, space, version, updated, url), a blank line and the body, converted from storage format to markdown locally. PAGE is an id, a page URL on the configured site (parsed, never fetched) or `KEY:Title`. Several pages are separated by a `---` line; one failure does not stop the others (exit 1).
- Placeholder agent skill in `skill/cfl`.
