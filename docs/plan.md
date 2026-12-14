# Plan: `cfl`, a Confluence Cloud CLI

Approved 2026-12-14. Go, stdlib `flag`, agents first. Shape copied from the cli-contract-tests example; patterns (config, client, keychain, check/login, apispec, writes) follow the sibling `jira` tool.

## Commands

```
cfl page find (WORDS... | --cql Q | [--space KEY] [--title T] [--label L]) [--limit 25] [--json]
cfl page recent [--space KEY] [--mine] [--limit 25] [--json]
cfl page view PAGE... [--format markdown|stripped|raw] [--max-bytes N] [--body-only] [--json]
cfl page children PAGE [--depth 1] [--limit 25] [--json]
cfl page ancestors PAGE [--json]
cfl page create --title T (--space KEY | --parent PAGE) (--file F|-) [--format markdown|stripped|raw] [--live] [--apply] [--json]
cfl page update PAGE [--file F|-] [--format raw|stripped|markdown] [--title T] [--message M] [--expected-version N] [--apply] [--json]
cfl page move PAGE (--parent|--before|--after PAGE) [--apply] [--json]
cfl page delete PAGE... [--apply] [--json]
cfl comment list PAGE [--inline] [--limit 25] [--json]
cfl comment add PAGE (--body TEXT | --file F|-) [--format markdown|stripped|raw] [--apply] [--json]
cfl attachment list PAGE [--limit 50] [--json]
cfl attachment download (ID... | --page PAGE [--name GLOB]) [--dir DIR] [--dry-run] [--force] [--json]
cfl attachment upload PAGE FILE [--replace] [--message M] [--minor] [--apply] [--json]
cfl label list PAGE [--limit 25] [--json]
cfl label add|remove PAGE LABEL... [--apply] [--json]
cfl api search WORDS... [--method M] [--limit 20] [--json]
cfl api describe METHOD PATH [--json]
cfl api get PATH [--max-bytes N]
cfl api post|put|delete PATH [--body JSON|@file|-] [--dry-run] [--json]
cfl space list [--type global|personal] [--limit 25] [--json]
cfl check [--json] [--url U] [--email E] [--token-stdin]
cfl login --url U --email E --token-stdin
cfl version
```

Common: `--json` (one compact line), `--limit N` (0 = all, cap 200 requests), `--version`, `-h` at every level, `--insecure` and `--ca-file FILE` on every command that connects (ADR 9). Writes: dry run until `--apply`; `-n/--dry-run` accepted unlisted; `-n --apply` is a usage error. Dry run prints `would <one-line result>` on stdout and `dry run: add --apply to write` on stderr (same as jira).

## Key decisions

- PAGE: all digits = id; https URL on the configured host is parsed, never fetched (`/wiki/spaces/KEY/pages/ID[/T]`, `viewpage.action?pageId=`, `/wiki/display/KEY/Title` -> KEY:Title); foreign host = usage error, zero requests; tiny links = error "pass the id"; `KEY:Title` resolved via `/spaces?keys=` + `/pages?space-id&title&status=current`, 0 or >1 matches refuse and list; bare title = usage error. `page delete` accepts id or URL only.
- Batch commands (view, delete, download, label add/remove): one failure doesn't stop the rest; exit 1 if any failed.
- Lists: default limit = API default page size (25; attachments 50). `more: --limit 0` on stderr iff `_links.next`. `no results` on stderr. TSV fields escape tab/newline. Dates YYYY-MM-DD (full instant in --json).
- v1 search (commit 3): `_links.next` is `/rest/api/search?next=true&cursor=...` with no `/wiki` prefix and without the CQL, so rebuild the request on `/wiki/rest/api/search` with the original CQL plus the cursor (probe 2026-12-14).
- Paging safety: from `_links.next` take only the `cursor` value; rebuild the request on the configured origin and our own path. Redirects never followed (error names target without query). Exception, recorded in ADR: `attachment download` follows one https GET redirect to the media host and sends no Authorization header there.
- Bodies: read `body-format=storage`; local converter `internal/convert` storage -> markdown (headings, inline marks, links, lists, task lists, GFM tables, blockquote, hr as `***`, pre, code macro -> fenced, info/note/warning/tip/panel -> blockquote with prefix, expand, images/attachments, page links, mentions `@user:<accountId>`, time, layouts flattened). Unknown macros -> `[macro: name]` plus one `warning: N macros not rendered: ...`. Markdown -> storage small strict subset (headings, paragraphs, breaks, bold/em/code, links, nested lists, fenced code as code macro with CDATA, blockquote, `---`, GFM tables, `![alt](file)` as ac:image); unsupported markdown refused with line number and `use --format raw`. `--format raw` is passthrough, checked well-formed only. Formats: markdown (lossy read, view default), stripped (storage minus editor ids the server does not need, exact, for edits; a markdown+islands hybrid was tried and dropped, ADR 7), raw (storage unchanged, `page update` default); `update drops N items` warns for all formats. Edit workflow: `page view PAGE --format stripped --body-only > f.xml`, edit, `page update PAGE --format stripped --file f.xml --expected-version N --apply`; `--body-only` takes one PAGE, never cuts, is refused with `--json`/`--max-bytes`. Write defaults: `page update` defaults to `--format raw`, `page create` to markdown, since a new page has nothing to lose. The REST API has no markdown representation (v1/v2 accept storage, atlas_doc_format, wiki); we convert locally.
- `page view` multi-page: each record starts with header `key: value` lines (`id, title, type, space, version, updated, url`), blank line, body; records separated by a line `---` (hr renders as `***` so it can't collide). url = configured origin + /wiki + `_links.webui`. Over `--max-bytes` cut at a line, `warning: body cut at N bytes` + `more: --max-bytes 0`.
- Updates: GET `/pages/{id}?body-format=storage`, version N -> PUT with N+1, status=current, title kept unless `--title`; title-only via `PUT /pages/{id}/title`. `--expected-version N` refuses stale updates. `nothing to do:` for an identical body only after normalising (strip `ac:local-id`, `ac:macro-id`, whitespace); also for move to current parent, delete of an already-trashed page, label already present/absent. Dry run warns `update drops N macros (names)`. Create with an existing title in the space = error naming the id.
- Live docs vs pages: v2 has `subtype: live` on create and a `subtype` filter/field on `GET /pages`. Commands detect subtype; `page create --live`; `page view` shows `type: page|live`, lists get a `type` column. `page update` on a live doc: dry run warns that a full-body replace can overwrite concurrent real-time edits, `--expected-version` required; capabilities a live doc lacks are refused with a clear message. Differences (versions, status, body, search) are recorded in the probe doc.
- Move and delete (probe 7b): move = v1 `PUT .../content/{id}/move/{append|before|after}/{target}`, 200 `{"pageId"}`, no new version; `append` takes a folder; before/after re-parent to the target's parent; `append` to the current parent reorders (cfl says nothing to do instead); a trashed or missing source/target is 404, a loop or self move 400 (v1 error shape); cross-space and folder as before/after target are refused by cfl (not probed). Delete trashes only; children are not trashed, they move up to the grandparent, so the dry run names them.
- Comment add and labels (probe 7c): comment add = v2 `POST /footer-comments` (201), takes the `page create` formats (markdown default), no version change, trashed pages refused. Labels: v1 `POST .../label` (200, answer lists all labels; atomic batch) and `DELETE ...?name=` (204; absent 404); the server lowercases and splits a space into several labels, so cfl lowercases, de-duplicates and refuses empty names and names with a space or any of `! # & ( ) * , . : ; < > ? @ [ ] ^` (usage error, no request); only global labels are handled. cfl reads all labels first: present adds and absent removes are `nothing to do`, one POST for the missing adds, one DELETE per present remove.
- Attachment upload (probe 7d): v1 `PUT .../child/attachment` is create-or-update by name (case-insensitive, id kept, new version each time, even for identical bytes; POST refuses an existing name). cfl lists the page's attachments first: a new name uploads; an existing name is refused unless `--replace`; with `--replace`, equal size then equal bytes (downloaded through the existing download path) is `nothing to do`, else a new version. The server stores the part's Content-Type as sent (no sniffing), so cfl sends the type of the extension (octet-stream fallback) and only the base name. `--message` is the `comment` field, `--minor` is `minorEdit=true`. A trashed page is refused before any write.
- Comments: bodies to markdown, flattened to one line; authors resolved by `POST /wiki/api/v2/users-bulk` (read-only POST), accountId fallback.
- `page find`/`recent`: CQL built with quoted/escaped values; `--cql` exclusive with words/filters; `type = page` added only if absent. `--mine` = `contributor = currentUser()`.

## Credentials (user decision)

- Main route is always the keychain: `cfl login --url U --email E --token-stdin` stores URL + email in `~/.config/cfl/config.json` (0600, no secrets, override `CFL_CONFIG`) and the token in the macOS keychain (`/usr/bin/security`, service `cfl`, account = site origin, token via stdin). The token is never written to a file.
- Fallback only when there is no keychain login: `CONFLUENCE_URL`, `CONFLUENCE_EMAIL`, `CONFLUENCE_TOKEN`. Env never overrides a saved login. No fallback to `JIRA_*`.
- Errors name the route (`token from keychain (cfl login)` / `token from CONFLUENCE_TOKEN (no keychain login)`), never the value.
- `login` verifies with one read (v1 `user/current`) before saving, like jira, and fails without a keychain (the token never goes to a file; jira falls back to its 0600 file). `check --json` fields: `site,route,apiUrl,user,accountId,email,emailSource,tokenSource`.
- Scoped tokens supported like jira: gateway `https://api.atlassian.com/ex/confluence/<cloudId>`, found automatically; `check` shows `route: site|gateway`.
- 401/403/404/409/3xx/429 errors as in jira; reads retry once on 429/503 (Retry-After <= 10 s), writes never retried.

## Endpoints

v2 `/wiki/api/v2`: spaces, pages (+ `body-format=storage`, title, direct-children, descendants, ancestors, footer-comments, inline-comments, attachments, labels), attachments/{id}, users-bulk, POST/PUT/DELETE pages, POST footer-comments.
v1 `/wiki/rest/api`: search (CQL), content/{id}/label (POST, DELETE ?name=), content/{id}/child/attachment (PUT multipart, `X-Atlassian-Token: no-check`), content/{pageId}/child/attachment/{id}/download, content/{id}/move/{before|after|append}/{target}, user/current.
`api` PATH is the full site-relative path starting `/wiki/` (no absolute URL, no `..`). Embedded gz index from both specs (`internal/apispec/gen`, `scripts/update-apispec.sh`). Stays in `api`: versions, restrictions, properties, folders, whiteboards, tasks, space admin, comment edit/delete, attachment delete, inline comment create.

## Tests

In-process CLI against a counting httptest fake (Work = requests, Writes = non-GET; users-bulk counted as read) serving sanitised fixtures from `testdata/confluence/`. Goldens per list (plain + json) and page view. Converter unit tables and markdown round-trip stability. Failure paths: 401 per credential route, 403, 404, 409, 5xx, non-JSON 2xx, redirect not followed, foreign `next` sends nothing to the other host, foreign page URL zero requests, page-ref ambiguity, cursor paging and `more:`, body cut. Download: media host gets no Authorization, atomic temp+rename, no partial files. Writes: dry run sends zero writes; `--apply` sends exactly one with the exact body; `nothing to do` sends none. api: get = one GET; post/put/delete --dry-run send nothing; search/describe offline.

## Commit order (ask before every commit; ⚑ = user-approved read-only live probe first)

0. (done) Scaffold from cli-contract-tests example.
1. (done) Config + client core (keychain-first creds, gateway route, no-redirect, cursor pager, retry, fake server) ⚑ envelope, paging, error bodies
2. (done) `space list` + `page view` + page-ref resolver + storage->markdown ⚑ rich page, live doc vs page
3. (done) `page find` + `page recent` (CQL) ⚑
4. (done) `page children`, `page ancestors`, `comment list`, `attachment list`, `label list` ⚑
5. (done) `attachment download` ⚑ redirect host
6. (done) `api` layer (index, get/post/put/delete, search, describe)
7. (done) Writes: 7a create/update (markdown->storage, versions, live docs), 7b move/delete, 7c comment add + labels, 7d attachment upload. No live write until the user names a scratch page.
8. (done) `check`, `login --token-stdin`, keychain, `check --json` contract
9. (done) Skill via cli-agent-skill-authoring; cli-help-audit + cli-skill-drift first
10. (pending) macOS setup app + installer (setup-app.md)

## Defaults chosen

Module `github.com/paulochang/confluence-cli`; `--mine` = contributor; users-bulk on; page view cap 32 KB; no extras (excerpt column, comment replies).
