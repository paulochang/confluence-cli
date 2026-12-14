# Confluence Cloud probe, 2026-12-14

Read-only probe run before building commit 1 (config and client core): the envelope, paging, error bodies and the auth route.

- Base URL: the Atlassian Cloud site of the team's Jira (`https://<site>.atlassian.net`), Confluence under `/wiki`.
- Auth used: Basic email + API token via a 1Password Environment (`op run`), never on the command line or in a file. Two tokens: the scoped Jira token, then an unscoped ("classic") token.
- Requests sent: 12, all GET.
  - Scoped Jira token: `/wiki/rest/api/user/current`, `/wiki/api/v2/spaces?limit=2`, `/wiki/api/v2/pages?limit=2`, `/wiki/api/v2/pages/0`, `user/current` with a deliberately wrong token; `/_edge/tenant_info` (no auth); `user/current` and `spaces?limit=2` through `https://api.atlassian.com/ex/confluence/<cloudId>`.
  - Classic token: `user/current`, `spaces?limit=2`, `pages?limit=2`, `pages/0`.

## Questions and answers

| Question | Request (method, path) | Answer |
|---|---|---|
| Does a scoped Jira-only token read Confluence? | GET /wiki/rest/api/user/current, GET /wiki/api/v2/spaces (site and gateway) | No. 403 `{"statusCode":403,"message":"... \"Request rejected because caller cannot access Confluence\""}` on v1, 404 v2 error body on `/spaces`, on both the site and the gateway. |
| What does a wrong token return? | GET /wiki/rest/api/user/current | The same 403 "caller cannot access Confluence", not 401. A bad login and a token without Confluence access look identical. |
| Does a classic token work on the site URL? | GET /wiki/rest/api/user/current | Yes, 200, `type: known`. |
| What is the v2 list envelope? | GET /wiki/api/v2/spaces?limit=2, /pages?limit=2 | `{"results":[...],"_links":{"next":"/wiki/api/v2/<path>?limit=2&cursor=<opaque base64>","base":"https://<site>/wiki"}}`. |
| Is `next` relative? Does it repeat in a header? | same | Relative, starts with `/wiki/api/v2/`, keeps the original query plus `cursor`. The `Link` header repeats it as `<...>; rel="next", <https://<site>/wiki>; rel="base"`. |
| What does `_links.webui` look like? | same | Relative to `base` (`https://<site>/wiki`), e.g. `/spaces/KEY/pages/ID/Title+Slug`. Page links also carry `tinyui` (`/x/...`), `editui`, `edituiv2`. |
| Id types? | same | All ids are strings (`id`, `spaceId`, `homepageId`, `parentId`). `version.number` is an int; `position` is an int. |
| Does a page list carry `subtype`? | GET /wiki/api/v2/pages?limit=2 | Not on these two (normal) pages: the key is absent, not null. Live-doc behaviour still to probe. |
| v2 error body for a missing page? | GET /wiki/api/v2/pages/0 | 404 `{"errors":[{"status":404,"code":"NOT_FOUND","title":"Not Found","detail":null}]}`. |
| Rate-limit headers? | all | None on these responses. |

## Facts that differ from the documentation

- An invalid or wrong-product credential gets 403 "caller cannot access Confluence", not 401. The client treats that body as an auth answer (with the gateway fallback) and names the credential source.
- `_links.webui` is relative to `<site>/wiki`, not the site root: the page URL is origin + `/wiki` + `webui`.
- The pages list returns an empty `body: {}` unless `body-format` is asked for.

## Fixtures saved

| File | From | Sanitised how |
|---|---|---|
| testdata/confluence/error-403-cannot-access.json | GET /wiki/rest/api/user/current (scoped token) | no personal data in it |
| testdata/confluence/error-404-v2.json | GET /wiki/api/v2/pages/0 | no personal data in it |
| testdata/confluence/spaces-list.json | GET /wiki/api/v2/spaces?limit=2 | ids renumbered, account ids zeroed, names, keys, host and cursor replaced |
| testdata/confluence/pages-list.json | GET /wiki/api/v2/pages?limit=2 | same; titles replaced (one webui keeps Confluence's default "Getting started" slug) |
| testdata/confluence/user-current.json | GET /wiki/rest/api/user/current | email, names, account id, avatar path, host replaced |

## Open items

- Live docs: `subtype` on single-page reads, versions, status and body of a live doc (commit 2 probe).
- A real 401 body (not seen: every bad credential returned 403).
- Whether the gateway route works for a scoped token that has Confluence scopes (only a Jira-scoped token was tried).
- Rate-limit headers under load (`Retry-After`, `X-RateLimit-*`): none seen.

## Commit 2 probe (page bodies, live docs, lookup)

Read-only, classic token via the 1Password Environment, all GET, 12 requests, all 200. No retries of a request; one `op run` call failed on the 1Password session (rc 9, nothing sent) and was run again.

Requests sent (paths under `/wiki`):

1. `GET /rest/api/search?cql=type=page AND macro in (code,info,expand)&limit=3` (200; the `macro` CQL field is accepted, 3 results of 7000+, so no fallback query was needed)
2. `GET /api/v2/pages/{id}?body-format=storage` on 3 of those pages (200 x3)
3. `GET /api/v2/pages?subtype=live&limit=2` (200, 2 live docs)
4. `GET /api/v2/pages/{liveId}?body-format=storage`, `GET /api/v2/pages/{liveId}/versions?limit=2`, `GET /api/v2/pages/{pageId}/versions?limit=2` (200 x3)
5. `GET /api/v2/spaces?keys={KEY}`, `GET /api/v2/spaces/{spaceId}` (200 x2)
6. `GET /api/v2/pages?space-id={id}&title={exact}&status=current`, then the same with the title's case swapped (200 x2)

### Questions and answers

| Question | Answer |
|---|---|
| Where is the body on a single page read? | `body.storage.value` (string) with sibling `representation: "storage"`. Only the asked-for format key is present. |
| Fields of a single page | `id, status, title, spaceId, parentId, parentType, authorId, ownerId, lastOwnerId (null), createdAt, position, version{number,message,minorEdit,authorId,createdAt,ncsStepVersion}, body, _links{webui,editui,edituiv2,tinyui,base}`. `_links.base` is present on single reads (the list items lack it). `webui` is relative to `base` (`/spaces/KEY/pages/ID/Slug`). |
| `parentId`/`parentType` | Both present on every page read here (`parentType: "page"`). Not probed for a root page, so absence for homepages is untested. |
| `subtype` on single reads | Normal page: key absent. Live doc: `"subtype": "live"`. Same in the `subtype=live` list. |
| Live doc vs page | Same field set; only `subtype` differs. `status: current`, `version.number` starts at 1 and counts edits (this one: 2), `body.storage.representation: storage`. Its title and slug come from a placeholder name ("Untitled live doc ..."). The sample was nearly empty (`<p local-id="..." />`), so rich live content was not seen. |
| `versions` for a live doc | Lists history like a page: 2 entries, numbers 2 and 1, newest first. |
| `versions` shape | `results[]` of `{number, message, minorEdit, createdAt, authorId, page{id,title,body:{}}}`, `_links.next` (`/wiki/api/v2/pages/ID/versions?limit=2&cursor=...`, `/wiki` prefix kept) plus `base`. A page with more history has `next`; the live doc with 2 versions had none. |
| Space by key | `GET /spaces?keys=K` returns the usual list envelope `{results:[...],_links:{base}}`; the result has `id, key, name, type, status, authorId, spaceOwnerId, homepageId, createdAt, icon, description (null), currentActiveAlias, _links.webui`. A personal `~` key was not at hand, so `keys=~...` is untested. |
| Space by id | `GET /spaces/{id}`: same fields as the list item, `description` is an object (`{}`), no envelope. |
| Title lookup, exact | `GET /pages?space-id&title&status=current` returns the page (1 result), envelope `{results,_links{base}}`, no `next`. `body` is `{}` without `body-format`. |
| Title lookup, case changed | Also returns the same single page: the title match is case-insensitive. So `KEY:Title` can return a page whose title differs in case, and two titles that differ only in case cannot coexist in a space (not tested). |
| CQL search shape | v1 envelope `{results[],start,limit,size,totalSize,cqlQuery,searchDuration,archivedResultCount,_links}`. Result: `content{id,type,status,title,childTypes,macroRenderedOutput,restrictions,_expandable,_links}`, `title, excerpt, url, resultGlobalContainer{title,displayUrl}, breadcrumbs, entityType, iconCssClass, lastModified, friendlyLastModified, score`. `excerpt` has HTML entities and newlines. `url` and `content._links.webui` are relative to `base` without `/wiki`; `content._links.self` is absolute. |
| Search paging | `_links.next` is `/rest/api/search?next=true&cursor=...` WITHOUT the `/wiki` prefix and without the original query (unlike v2, which has `/wiki/api/v2/...` and keeps the query). `_links.context` is `/wiki`. |

### Storage inventory (3 pages, 57 KB)

Macros (`ac:structured-macro`): status 59, expand 9, info 4, view-file 3, toc 2, multimedia 2, viewpdf 1, note 1, warning 1. No `code` macro, so CDATA, `ac:plain-text-body` and the code `language` parameter were not seen. Macro parameters seen: title, colour, name, containerLevel, maxLevel.

Other elements: `ac:parameter` 195, `ac:rich-text-body` 15, `ri:attachment` 17, `ac:image` 11, `ac:layout` 1 / `ac:layout-section` 8 / `ac:layout-cell` 9, `ac:emoticon` 7, `ac:link` 6 with `ri:page` 6, `ac:adf-mark` 4, `ac:inline-comment-marker` 1. Plain HTML: p, br, strong, span (with `style`), h3/h4, ul/ol/li (`start` attribute), table with colgroup/th/td (`rowspan`, `colspan`, `data-highlight-colour`, `data-table-width`), a href, div. Not seen: `ri:user` mentions, `ac:task-list`, `time`, `ac:plain-text-body`, CDATA.

Surprises for the converter:
- `ac:macro-id` and `ac:schema-version` on every macro; `ac:local-id` on layout sections/cells and macros, and a bare `local-id` attribute on `p` and other block elements (126 in one page, none in the two older pages). Normalising must strip `local-id` as well as `ac:local-id`.
- Empty block elements come as self-closing `<p local-id="..." />`.
- Entities: `&nbsp; &quot; &amp; &ldquo; &rdquo; &rsquo;` (named, no numeric). Text can contain `&nbsp;` only paragraphs.
- Status lozenges are macros with `title`, `colour` parameters and no body (59 on one page).
- `ac:emoticon` carries `ac:name`, `ac:emoji-shortname`, `ac:emoji-id`, `ac:emoji-fallback`.
- `ac:image` has `ac:width/height/align/layout/alt/original-width/...` and a nested `ri:attachment ri:filename` (also `ri:version-at-save`).
- `ac:adf-mark`, `ac:inline-comment-marker ac:ref` wrap text; info/note/warning/expand/view-file use `ac:rich-text-body`; layouts use `ac:type`, `ac:breakout-mode`.
- `ac:link` here is `<ac:link><ri:page ri:space-key=".." ri:content-title=".." /></ac:link>` with no link body: the text must come from the page title, and the `ri:space-key` can point to another space.

### Facts that differ from docs/plan.md

- `GET /search` `next` has no `/wiki` prefix and drops the query: the "take only the cursor value" rule fits, but the rebuild must use `/wiki/rest/api/search` plus the original CQL (the v2 `/wiki` prefix assumption does not hold for v1).
- Title lookup is case-insensitive; the plan's "0 or >1 matches refuse" still holds, but the single match may differ in case from the user's input.
- Single-page reads give `subtype` only for live docs (absent, not `page`, for normal pages): `type: page|live` must default to `page` when the key is missing.
- Live doc `versions` do list history, so the plan's "capabilities a live doc lacks" cannot assume versions are missing.
- Storage has bare `local-id` attributes besides `ac:local-id`/`ac:macro-id`; the "nothing to do" normalisation in the plan names only the latter two.
- A scoped Jira token was not needed here; classic token only.

### Fixtures saved

All under testdata/confluence/. Hosts, space keys, titles, names and ids replaced; ids renumbered consistently across files (`100001+`); account ids zeroed; cursors and `tinyui` replaced; dates kept as read.

| File | From | Sanitised how |
|---|---|---|
| page-storage-1.json | `/pages/{id}?body-format=storage` (tables, status macros, page links, emoticons) | envelope sanitised; body keeps every element, attribute name and macro, all text replaced by same-length filler, hrefs `https://example.com/`, `ri:*` values `Example Page`/`EX`/`example.png`, ids dummy UUIDs |
| page-storage-2.json | same (expand, info, toc, images) | same |
| page-storage-3.json | same (layouts, `local-id`, view-file, warning, note, lists) | same |
| page-live.json | `/pages/{liveId}?body-format=storage` | envelope; body is one empty paragraph with a dummy `local-id` |
| page-versions.json | `/pages/{id}/versions?limit=2` | ids, titles, accounts, cursor replaced; `next` kept |
| page-live-versions.json | `/pages/{liveId}/versions?limit=2` | same |
| space-by-key.json | `/spaces?keys=K` | key, name, ids, owner replaced |
| space-single.json | `/spaces/{id}` | same |
| pages-by-title.json | `/pages?space-id&title&status=current` | envelope sanitised, `body: {}` |
| pages-by-title-case.json | same, case-swapped title | same (identical result to the exact match) |
| search-macros.json | `/rest/api/search?cql=...&limit=3` | titles, excerpts (same-length filler), urls, container title, ids, cursor replaced |

Note: macro parameter values (including status `colour`) are filler, so converter tests see the structure but not real parameter values. The tooling used to sanitise is outside the repo.

### Open items

- No `code` macro, `ac:plain-text-body`/CDATA, mentions (`ri:user`), task lists, `time`, or `ri:url` were in the sample; the converter tests need hand-written storage for these.
- The live doc sampled was empty; a live doc with real content, headings or a table is untested.
- Personal space `~` key through `spaces?keys=` untested.
- Whether titles differing only in case can coexist in one space.
- Page without a parent (space homepage): `parentId`/`parentType` shape untested.
- Search `next` for a second page was not followed.

## Commit 3 probe (CQL search)

Read-only, classic token via the 1Password Environment, 6 GET requests to `/wiki/rest/api/search`, all 200, one `op run`, no retries, no extra variant needed. Every request used `limit=2` and the CQL was URL-encoded by curl (`-G --data-urlencode`).

Requests sent:

1. `GET /wiki/rest/api/search?cql=type = page AND contributor = currentUser() ORDER BY lastmodified DESC&limit=2` (200)
2. `GET /wiki/rest/api/search?cql=type = page AND text ~ "a \"quoted\" word"&limit=2` (200)
3. `GET /wiki/rest/api/search?cql=type = page AND text ~ "foo-bar*"&limit=2` (200)
4. `GET /wiki` + the `_links.next` of request 1, exactly as given (200)
5. `GET /wiki/rest/api/search?cql=<same CQL>&limit=2&cursor=<cursor from next>` only (200)

### Questions and answers

| Question | Answer |
|---|---|
| Does `contributor = currentUser()` work? | Yes, 200. 2 results, `size` 2, `totalSize` 354. Same envelope as the macro search. |
| Is `lastModified` a full ISO instant? | Yes: `2026-12-14T10:14:04.000Z` (UTC, millisecond, `Z`). `friendlyLastModified` is the display form. Results are newest first with `ORDER BY lastmodified DESC`. |
| Does the server echo the query? | `cqlQuery` is a normalised echo: `currentUser()` comes back as `currentUser ( )`. Do not compare it with the input string. |
| Escaped double quotes inside a quoted value (`"a \"quoted\" word"`)? | Accepted, 200, `totalSize` 87, 2 results. No 400 seen, so no error fixture. `cqlQuery` echoes the backslashes. `\"` is a valid escape. |
| `text ~ "foo-bar*"`? | Accepted, 200, `totalSize` 0, `results: []`, `size` 0. Not a 400. With no results there is no `next` in `_links`. Whether the hyphen or the wildcard is special was not probed (zero hits cannot tell). |
| Does `next` contain `cql`? `start`? `limit`? `cursor`? | All four, plus `next=true`. Query keys: `next, cursor, limit, start, cql`. |
| Does a request with only `cql` + `limit` + `cursor` return page 2? | Yes. The first result id and the second one match the as-given request. |
| Anything off with the rebuilt request? | The response `start` is 0 instead of 2, and the `next` it returns has `start=2` instead of 4: `start` is only a count echoed from the URL, the cursor decides the position. Paging by `next` of the rebuilt request would still continue correctly (its `cursor` is the one that moves), but `start` in the envelope is wrong. Do not use the response `start` to count results when rebuilding. |

### Shape of `_links` on search

First page (`next` with the cursor value replaced):

```
/rest/api/search?next=true&cursor=<cursor>&limit=2&start=2&cql=type+%3d+page+AND+contributor+%3d+currentUser%28%29+ORDER+BY+lastmodified+DESC
```

- No `/wiki` prefix (confirmed: the caller adds `/wiki`; `_links.context` is `/wiki`).
- Page 2 adds `_links.prev`: `/rest/api/search?cursor=<cursor>&prev=true&limit=2&start=0&cql=...`. Page 2 `next` has `start=4`.
- `_links.self` is absolute and carries only `cql` (no limit, no cursor).
- The cursor is not the short `Y3Vyc29yLTE=` of the fixtures. The real one is a longer opaque token of the form `_t_<base64>_h_<base64>`, URL-encoded (`=` as `%3D`); its decoded part carries a sort value and an internal id, so it is not safe to store. The CQL in `next` is encoded with `+` for spaces and lower-case `%3d` for `=`, but `(` and `)` as `%28`/`%29`.
- Result fields are the same as in the macro search (`content, title, excerpt, url, resultGlobalContainer, breadcrumbs, entityType, iconCssClass, lastModified, friendlyLastModified, score`).

### Facts that differ from earlier sections

- Correction to the commit 2 section: "`next` ... WITHOUT the original query" is wrong. `next` does repeat the original CQL (and `limit`, `start`, `cursor`, `next=true`), as the sanitised `search-macros.json` already showed. What it lacks is the `/wiki` prefix. The probe had not followed it then. A client can follow `next` as given (prefix `/wiki`), or rebuild from `cql` + `limit` + `cursor`; both returned the same page here.
- `prev` link exists on page 2 (not seen in commit 2).
- Request `start` in the response is unreliable when the cursor is used without `start`.

### Fixtures saved

All under testdata/confluence/; ids continue the numbering of earlier fixtures (100012+), titles `Example Page N` (5, 6, ...), excerpts same-length filler, space `EX`, host `example.atlassian.net`, cursor replaced with `Y3Vyc29yLTI%3D`, dates kept as read.

| File | From | Sanitised how |
|---|---|---|
| search-mine.json | request 1 | titles, excerpts, urls, container title, ids, cursor, host replaced; `next` kept |
| search-page2.json | request 4 (as given) | same; `next` and `prev` kept |

No `search-error-400.json`: no request returned 400. Requests 2 and 3 were not saved (2: same shape; 3: empty result).

### Open items

- A 400 body for a malformed CQL (for example an unknown field or an unclosed quote) was not provoked: the approved requests all returned 200. The v1 error shape is still unseen.
- Whether `-` or `*` inside a quoted `text ~` value is special is not known: the probe site returned zero hits.
- Whether `start` has to be omitted or may be passed alongside `cursor` for a correct echo was not tested.
- `contributor = currentUser()` totals depend on the site's index and may lag recent edits.

### Search page size and error body

Two read-only `GET /wiki/rest/api/search` probes, 2026-12-14.

1. `cql=type = page ORDER BY lastmodified DESC&limit=250`: status 200. The response carries `limit` 250 and `size` 250, `len(results)` is 250 and `totalSize` is above 137000 (so the site holds far more pages than one request returns). `_links.next` exists and carries `limit=250`, so v1 search honours at least 250 per page; no cap below 250 was observed. Larger values were not tried. Top-level keys: `results`, `start`, `limit`, `size`, `totalSize`, `cqlQuery`, `searchDuration`, `archivedResultCount`, `_links` (`base`, `context`, `next`, `self`).
2. `cql=type = page AND (` (malformed): status 400, `content-type: application/json`. Body shape: `statusCode` (number, 400), `data` (object with `authorized` bool, `valid` bool, `errors` empty array, `successful` bool), `message` (string, a Java exception class name followed by a reason, here "Missing closing parenthesis near field"). It is not the v2 `errors[]` shape, so the client must read `message` and `statusCode`.

Fixture: `testdata/confluence/search-error-400.json`. The body carried no host, id, name or title, so it is stored as returned. Leak check for the real host, the company and user names, and any email address: no matches.
