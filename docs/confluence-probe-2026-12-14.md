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

## Commit 4–5 probe (tree, comments, attachments, labels, download)

Read-only, classic token via the 1Password Environment, 16 requests: 15 GET and one `POST /wiki/api/v2/users-bulk` (a read-only name lookup). All answered as expected (200; the attachment `/download` answered 302 by design). No retries, no redirect followed except the one approved media GET, and that one carried no Authorization header.

Requests sent (v2 under `/wiki/api/v2`; the page named "tree page" has a parent and children, "page A" has a parent and one footer comment, "page B" has attachments):

1. `GET /pages/{treePage}/direct-children?limit=2` (200), `GET /pages/{treePage}/descendants?depth=2&limit=2` (200)
2. `GET /pages/{pageA}/ancestors` (200)
3. `GET /pages/{pageA}/footer-comments?body-format=storage&limit=2` (200), `GET /pages/{pageA}/inline-comments?body-format=storage&limit=2` (200, empty)
4. `POST /users-bulk` body `{"accountIds":[<comment author>,<made-up id>]}`, `Content-Type: application/json` (200)
5. `GET /pages/{pageA}/attachments?limit=2` (200, empty), `GET /pages/{pageA}/labels` (200, empty)
6. Download: `GET /attachments/{attId}` (200); v1 `GET /wiki/rest/api/content/{pageId}/child/attachment/{attId}/download` with Basic auth (302); one `GET` of its `Location`, no `-u`, no `-L` (200)

Extra GETs, one per question that a listed request could not answer (page A has no attachments, labels or inline comments):

- `GET /pages/{spaceHomepage}/direct-children?limit=2` (200): `next` link and mixed childPosition (tree page had only one child).
- `GET /pages/{pageB}/attachments?limit=2` (200), `GET /pages/{pageB}/labels` (200, empty), `GET /pages/{pageB}/inline-comments?body-format=storage&limit=2` (200, empty), `GET /pages/{pageB}/footer-comments?body-format=storage&limit=2` (200, empty).

### Questions and answers

| Question | Answer |
|---|---|
| `direct-children` fields and envelope | `{results:[{id, status, title, childPosition (int), type}], _links:{base[, next]}}`. No `parentId`, no `depth`, no `spaceId`. `next` is `/wiki/api/v2/pages/{id}/direct-children?limit=2&cursor=...`, same style as the other v2 lists. |
| `descendants` fields | Same plus `parentId` (string), `depth` (int, 1-based from the asked page) and `lastModified` (ISO instant, `Z`, no millis). Same envelope, flat list (no nesting), depth 1 entry first then its child. |
| Types seen in children and descendants | Only `"page"` (5 entries). The `type` key is present on every entry. Folders, whiteboards and databases were not present on this site sample, so their `type` values are untested. `status` was `current` throughout. |
| `childPosition` | Integer, position among siblings of the same parent (0-based; values 0, 2, 3 seen, so there are gaps: it is a sort key, not a dense index). |
| `ancestors` | `{results:[{id, type}], _links:{base}}`. Only `id` and `type` (no title, status, spaceId). Order is root first: space homepage, then down to the direct parent, which comes last. No `next` for a 3-deep chain (no `limit` was sent); whether a `limit` or `next` exists for very deep trees is untested. So titles need a `pages` lookup or `body-format`-free `GET /pages/{id}` per ancestor. |
| Footer comment fields | `id, status, title, pageId, version{number, message, minorEdit, authorId, createdAt, contributorIds[]}, resolutionStatus, body{storage{representation,value}}, _links{webui}`. The author is `version.authorId` (no top-level author field). There is no top-level `createdAt`: the creation instant is `version.createdAt` (millisecond ISO). `title` is `Re: <page title>`. `resolutionStatus` is present on a footer comment (`"open"`). `parentCommentId` was absent on this top-level comment (replies not seen). No `properties` key. |
| Comment body shape | `body.storage.value` is storage XHTML: here `<p><ac:link><ri:user ri:userkey="..."/></ac:link> - text</p>`, a mention with `ri:userkey` (not `ri:account-id`) plus a no-break space. `_links.webui` is `/spaces/KEY/pages/ID/Slug?focusedCommentId=ID`, relative to `base` (`/wiki`). No `next` for one result. |
| Inline comments | Both probed pages returned `results: []`: the fields `resolutionStatus`, `properties.inline-marker-ref`, `properties.inline-original-selection` are not confirmed. Page A's storage does contain an `ac:inline-comment-marker`, but its comment is resolved or deleted and is not listed by default. |
| `users-bulk` | `POST` with `{"accountIds":[...]}` returned 200 and `{results:[...], _links:{base}}`. Result fields: `accountId, accountType ("atlassian"), accountStatus ("closed" here), displayName, publicName, email, profilePicture{path,isDefault}, personalSpaceId, isExternalCollaborator, timeZone (null)`. `email` is present but the empty string "" (the account is closed; for an active account it may be filled, unconfirmed). An unknown id (a well-formed made-up one) is silently omitted: 2 ids in, 1 result, no error and no `unknown` list, so the client must fall back to the account id for any id missing from `results`. |
| Attachment list fields | `id` (`att` + digits, string), `status, title, fileSize (int), mediaType, mediaTypeDescription, pageId, fileId (UUID), comment (""), createdAt (no millis, `Z`), version{number,message,minorEdit,authorId,createdAt}, webuiLink, downloadLink, _links{download, webui}`. `webuiLink` equals `_links.webui` and `downloadLink` equals `_links.download`. Envelope `{results,_links{next,base}}`; `next` is `/wiki/api/v2/pages/{id}/attachments?limit=2&cursor=...`. |
| Download link shape | `/rest/api/content/{pageId}/child/attachment/{attId}/download`: relative, starts with `/rest/api/` and has NO `/wiki` prefix (like v1 search links). The caller must build `origin + /wiki + link`. It is the same string the plan lists for v1 download, so the v1 path can be taken from `downloadLink` or built from `pageId` and `id`. |
| `webuiLink` | `/pages/viewpageattachments.action?pageId=ID&preview=%2FID%2FATTNUM%2F<filename, + for spaces>`: relative to `base` (`/wiki`), the filename is in the query. |
| `GET /attachments/{id}` | `200`, no envelope. Same fields as a list item (`pageId`, `fileSize`, `downloadLink`, `webuiLink`, ...) and `_links` also has `base`. `fileSize` matches the list. `pageId` is a string. |
| `labels` | `{results:[], _links:{base}}` for both probed pages: none of the pages had labels, so `id, name, prefix` are not confirmed. |
| Download step 1 (v1 `/download`, Basic) | `302`, `content-length: 0`, `Location: https://media.example.com/file/<uuid>/binary?token=...&client=...&name=...`. The query carries the keys `token, client, name`: a signed URL, never log it. No `cache-control`, `expires` or `age` on the 302 (the token's own expiry was not decoded). Other headers: `x-cache: Miss from cloudfront`, `set-cookie` present. |
| Download step 2 (Location, no Authorization) | `200` on the media host with no auth header, `content-type: image/png`, `content-length: 57487`, body 57487 bytes, equal to `fileSize` from `GET /attachments/{id}`. `cache-control: private`, `content-disposition: attachment; filename="<original name>"`, `access-control-allow-origin: *`. No `Location` header: one redirect only. The file was PNG data. The temporary file was deleted. |
| Does the media host need Authorization? | No. The signed `token` in the query is enough; the ADR exception ("follow one https GET redirect to the media host, send no Authorization there") works as planned. |

### Facts that differ from docs/plan.md

- `direct-children` has no `parentId` or `depth`; only `descendants` does. `ancestors` returns only `id` and `type`: titles need extra lookups.
- Comment author: `version.authorId`, not `authorId`/`createdBy`. No top-level `createdAt`: the date is `version.createdAt`. A mention in a body is `ri:user ri:userkey="..."`, not `ri:account-id`; the converter's `@user:<accountId>` mapping must treat `userkey` as an opaque key (it is not an account id here, so users-bulk cannot resolve it directly).
- `downloadLink` and `_links.download` have no `/wiki` prefix (`/rest/api/content/...`). The plan lists the v1 path with the `/wiki/rest/api` prefix: build `origin + /wiki + downloadLink`.
- The plan says `attachment download ID...` with an id only; the v1 URL needs the page id, which `GET /attachments/{id}` returns as `pageId`. One extra GET per id (6a) is therefore needed before the download.
- Attachment ids are `att`-prefixed strings (`att123`); the plan's "ID" must accept that form (digits alone would not).
- `users-bulk` does not report unknown ids; the plan's "accountId fallback" is required, not just for failures. Closed accounts are returned with an empty `email` and `accountStatus: "closed"` (display names may still be real).
- Default list limits: the attachments page size was not measured (plan says 50); `limit=2` was honoured.
- The media host (`media.example.com` in the fixtures) is Atlassian's separate media API host, not the site host; the redirect target is https.

### Fixtures saved

All under testdata/confluence/. Ids continue the map (`100016+`, attachments `att100019`, `att100020`), titles `Example Page 9` on, filenames `example-N.png`, account ids `...0001`, names `Example User 1`, host `example.atlassian.net`, space `EX`, comment text same-length filler, cursors `Y3Vyc29yLTI%3D`, dates kept as read.

| File | From | Sanitised how |
|---|---|---|
| children-direct.json | `/pages/{id}/direct-children?limit=2` (1 result, no next) | ids, titles, host |
| children-direct-next.json | same on the space homepage (2 results plus `next`) | same, cursor replaced |
| descendants.json | `/pages/{id}/descendants?depth=2&limit=2` | same |
| ancestors.json | `/pages/{id}/ancestors` | ids |
| comments-footer.json | `/pages/{id}/footer-comments?body-format=storage&limit=2` | body structure kept, text filler, `ri:userkey` zeroed, title `Re: Example Page N` |
| comments-inline.json | `/pages/{id}/inline-comments` | empty result |
| users-bulk.json | `POST /users-bulk` | names, account id, avatar path, personal space id; `email` kept as `""` |
| attachments-list.json | `/pages/{id}/attachments?limit=2` (2 results plus `next`) | titles `example-N.png`, `fileId` dummy UUIDs, links with renumbered ids |
| attachment-single.json | `GET /attachments/{id}` | same |
| labels-list.json | `/pages/{id}/labels` | empty result |
| attachment-download-redirect.txt | the 302 and the media 200 | status lines, Location as `https://media.example.com/file/{uuid}/binary` (no query), header names that matter |

Leak check (all new fixtures and this section): the real site host, the real media host, the company and user names, any email address other than user@example.com, the real space key, real page, comment and file titles, real label and person names, the real author id and user key: no matches.

### Open items

- Inline comments: no sample had any (`results: []` on both pages). Field set, `resolutionStatus`, `properties` and the marker ref remain unseen. Probing a page that has an unresolved inline comment needs a way to find one (a CQL with `comment` is not allowed here).
- Labels: both pages had none; `id, name, prefix` unconfirmed. `label list` fixtures need a hand-written example.
- Folders, whiteboards, databases as `type` in children/descendants not seen; `parentCommentId` and nested replies not seen; `descendants` `next` not seen.
- A deep ancestor chain (is it limited, does it have `next`) not probed.
- `users-bulk` email for an active account (probably empty unless the profile is public); only a closed account was looked up.
- Expiry of the media token and the behaviour of an expired link (status, body) untested.
- `content-disposition` filename encoding (non-ASCII, spaces, RFC 5987) not checked beyond one name with spaces.

## Commit 7a probe (page writes)

First live WRITE probe, limited to the personal space playground: new pages created under one folder, plus one existing empty page. Auth as before (classic token via `op run`, never printed). 20 requests: 8 GET, 3 POST, 6 PUT (2 of them title-only), 3 DELETE (2 trashes, 1 repeat); every write went to a page created in this probe, or to the one page the user named. Sanitised placeholders: folder `100030`, space `100010`, NewPage `100031`, created page `100032`, live doc `100033`.

Pages created and trashed: the plain page (`100032`, title `cfl probe 7a <timestamp>`) and the live doc (`100033`, same title + ` live`). Both trashed (not purged). The named page was updated and left with title `NewPage`, version 4 and a small body.

| Question | Request | Answer |
|---|---|---|
| spaceId of a personal space | GET /wiki/api/v2/spaces?keys=~<user> | 200, `type: personal`, `key: ~<user>` (the tilde is accepted unescaped), `homepageId`, `id`. Fixture space-personal.json. |
| What is a folder? | GET /wiki/api/v2/folders/{id} | 200, `type: "folder"`, `parentId` (the space homepage), `parentType: "page"`, `spaceId`, `version`, `createdAt` as epoch millis (number, unlike pages, which use an ISO string), `_links.webui /spaces/<key>/folder/<id>`. |
| Does a folder id 404 on the pages endpoint? | GET /wiki/api/v2/pages/{folderId} | 404 `{"errors":[{"status":404,"code":"NOT_FOUND","title":"Cannot find a page with id [<id>]","detail":null}]}`. So the PAGE resolver, given a folder URL, gets a 404 from `/pages` and must try `/folders` to say "this is a folder". |
| Does a folder work as parentId on create? | POST /wiki/api/v2/pages `{spaceId,status,title,parentId:<folder>,body}` | Yes, 200 (not 201). Response `parentType: "folder"`, `parentId` the folder, `version.number: 1`, `version.message: ""`, `status: current`, `body.storage` echoed, `position`, `_links` (webui, editui `/pages/edit-v2/<id>`, tinyui). The response carries NO `subtype` field for a plain page. |
| Same title again in the same space | POST the same body | 400 `{"errors":[{"status":400,"code":"BAD_REQUEST","title":"A page with this title already exists: A page already exists with the same TITLE in this space","detail":null}]}`. It does NOT name the existing id; cfl must look it up (`GET /pages?space-id&title`) to say "exists" with the id. Not 409. |
| Create a live doc under the folder | POST with `subtype: "live"` | Accepted, 200. Response has `subtype: "live"`, `parentType: folder`, `version.number: 1`. The `_links.webui` and `editui` both are the plain `/pages/<id>/<slug>` form (no `edit-v2`). |
| GET the live doc with body | GET /pages/{id}?body-format=storage | 200, `subtype: "live"`, `version.number: 1`, `body.storage.value` as sent (`<p>hello</p>`, no `local-id` added). |
| Version N of the named page | GET /pages/{id}?body-format=storage | 200, `version.number: 1`, `parentType: folder`, body `<p local-id="..." />` (a 12 hex char `local-id` on the empty paragraph). |
| Full-body PUT, N+1 | PUT /pages/{id} `{id,status:"current",title,version:{number:2,message:"cfl probe"},body:{representation:"storage",value}}` | 200. Response has the whole page with `body.storage` (no need for a second GET), `version.number: 2`, `version.message: "cfl probe"`. |
| What does the server rewrite in storage? | GET after the PUT, compared with what was sent | Sent: `<h1>..</h1>\n<p>.. &amp; .. &lt;tag&gt; .. <strong>bold</strong>  two  spaces.</p>\n<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body><![CDATA[...]]></ac:plain-text-body></ac:structured-macro>`. Returned, byte for byte equal except one change: the macro element gained ` ac:schema-version="1" ac:macro-id="<uuid>"` (after `ac:name`). Unchanged: newlines, runs of spaces, `&amp;`/`&lt;` entities, CDATA, attribute order of the existing attributes, the parameter. No `ac:local-id`/`local-id` was added to the h1, the p or the macro (the only `local-id` seen is the pre-existing one on the empty paragraph of the new page). The PUT response and the later GET are identical. |
| Stale or duplicate version | PUT the same body again with version 2 (already current) | 409 `{"errors":[{"status":409,"code":"CONFLICT","title":"Version must be incremented when updating a page. Current Version: [2]. Provided version: [2]","detail":null}]}`. The current version is in the message text only. |
| Identical body, version N+2 | PUT the server's own stored body with version 3 | 200, but a no-op: the response says `version.number: 2` (unchanged, same `createdAt`), so no new version. It was a body byte-identical to the stored one (including `macro-id`); a body without `macro-id` would differ. `ncsStepVersion` changed 2 to 6 only. |
| Title only | PUT /pages/{id}/title `{status:"current",title:"NewPage probe"}` | 200, version bumped (2 to 3) with `version.message: null`; response has `body: null` and `parentType/parentId/ownerId: null`. |
| Title back | PUT the same with `"NewPage"` | 200, version 4. Each title change is a version, even back to the old title. |
| Live doc, full-body PUT with N+1 | PUT /pages/{liveId} with `version:{number:2,...}` and a body | 200, accepted like a page. `subtype: "live"` kept, `version.number: 2`, message kept, `macro-id` added, body otherwise unchanged. No difference from a page in status or fields. The response `ncsStepVersion` is `"1"` (it was `"2"` for the page). |
| Trash a page | DELETE /pages/{id} (no purge) | 204, empty body. Same for the live doc: 204. |
| GET a trashed page | GET /pages/{id} | 200 (not 404), `status: "trashed"`, `body: {}`, `position: null`, `parentId/parentType: null`; title kept. So a plain GET finds it and `status` tells. |
| Delete an already-trashed page | DELETE /pages/{id} again | 404 `{"errors":[{"status":404,"code":"NOT_FOUND","title":"No content found with id : <id> and status [current, archived]","detail":null}]}`. cfl can treat this 404 plus a GET showing `status: trashed` as "nothing to do". |

### What this means for cfl

- Normalise for "nothing to do" by stripping `ac:macro-id`, `ac:schema-version` and `local-id`/`ac:local-id` attributes. Whitespace, entities and CDATA are preserved by the server, so a plain comparison after the strip is enough. The server also does its own no-op for an identical body, but only when it is byte-identical to the stored one.
- Expect the stored body to differ from what was sent (`ac:macro-id`, `ac:schema-version`), so a round-trip diff is not empty; compare normalised forms.
- A stale or duplicate version is `409 CONFLICT` with the current version in the title text. A duplicate title is `400 BAD_REQUEST`, without the existing id.
- A folder is a valid parent. A folder id must be resolved through `/folders`, since `/pages/{id}` is 404.
- A live doc takes a full-body PUT at N+1 without special handling in the API; the plan's refusal is a cfl choice (concurrent edit risk), not an API limit.

### Fixtures saved

All under testdata/confluence/. Ids `100030` (folder), `100031` (named page), `100032` (created page), `100033` (live doc), space `100010`/`EX`, homepage `100011`, account `557058:00000000-0000-0000-0000-000000000000`, host `example.atlassian.net`, titles `Example Page 20` (created), `21` (live), `22` (named page), `Example Folder`, macro id and tiny links dummies, dates kept as read.

| File | From | Sanitised how |
|---|---|---|
| space-personal.json | `/spaces?keys=<personal key>` | id, owner, key, name |
| folder.json | `GET /folders/{id}` | ids, title, host |
| error-404-folder-as-page.json | `GET /pages/{folderId}` | id in the title |
| page-create.json | POST /pages under a folder | ids, title, host, tiny link |
| page-create-duplicate-400.json | POST with an existing title | none needed (no id or name in body) |
| page-live-create.json | POST with `subtype: live` | same as page-create |
| page-live-get.json | GET live with `body-format=storage` | same |
| page-update.json | PUT full body, version 2 | same, `macro-id` a dummy UUID |
| page-update-stale-409.json | PUT with a stale version | none needed |
| page-title.json | PUT /pages/{id}/title | same as page-update |
| page-trashed.json | GET of a trashed page | same |
| page-delete-again-404.json | DELETE of a trashed page | id |

Leak check (new fixtures): the real site host, the real account id, the real page/folder/space ids, the real titles and the personal space key: no matches. The personal space name was replaced by a placeholder.

### Open items

- Create returns 200, not 201 (checked on both page and live doc).
- A live doc's rich real-time content, and a concurrent-edit conflict, were not tried.
- `status: draft`, a `minorEdit` flag and `version.message` length limits not probed.

## Hybrid format probe (which attributes can be stripped)

Live probe, 31 requests: 3 GET for the survey, 1 GET of the named page, 2 POST pages, 1 POST inline comment, 5 PUT (3 on page A, 1 on the live doc, 1 restore of NewPage), 2 DELETE (trash), and about 10 GET of the created pages and the comment. Sanitised placeholders: folder `100030`, space `100010`, NewPage `100031`, plain page `100032`, live doc `100033`, inline comment `100034`, marker ref `00000000-0000-4000-8000-0000000000aa`.

Pages created and trashed (not purged): `100032` (plain, title `cfl probe hybrid <timestamp>`) and `100033` (live, same title + ` live`). NewPage was updated once at the end: title `NewPage`, version 7, body `<p>NewPage</p>`. Nothing else was written. The inline comment stays on the trashed plain page.

### Q1. Attribute weight

Counted by regex over `name="value"` pairs. Bytes include the leading space. Two sources: the 3 fixtures `page-storage-1..3.json` (60378 body bytes) and the storage of 2 recently edited real pages (24575 body bytes; the search returned 3 but one was the 7a scratch page, so only 2 real ones were read). Real bodies were not saved.

| Attribute | Fixtures: count / bytes | Real pages: count / bytes | Both: bytes, share of 84953 body bytes |
|---|---|---|---|
| `local-id` (p, li, ul) | 126 / 6048 | 200 / 4800 | 10848, 12.8% |
| `ac:local-id` (tr, th, td, layout, macro) | 48 / 2448 | 42 / 1134 | 3582, 4.2% |
| `ac:macro-id` | 82 / 4182 | 11 / 561 | 4743, 5.6% |
| `ac:schema-version` | 82 / 1804 | 11 / 242 | 2046, 2.4% |
| `style` | 138 / 4078 | 68 / 2025 | 6103, 7.2% |
| `ac:name` | 284 / 4448 | 32 / 556 | 5004 (needed) |
| `class` | 97 / 2294 | 6 / 157 | 2451 |
| `data-highlight-colour` | 46 / 1376 | 0 | 1376 |
| `ri:filename` | 17 / 442 | 0 | 442 |
| `ac:breakout-mode` + `ac:breakout-width` | 8+8 / 392 | 2+2 / 98 | 490 |
| `data-layout`, `data-table-width` | 5+1 / 142 | 2 / 48 | 190 |
| `rowspan`, `colspan` | 11+4 / 184 | 4 / 48 | 232 (needed) |
| `ac:task-id`, `ac:task-uuid` (elements, not attributes) | 0 | 0 | none in any body |

local-id, ac:local-id, ac:macro-id and ac:schema-version together: 21219 bytes, 25% of the body bytes (roughly 5000 to 6000 tokens at 3.5 bytes per token). `style` is the next biggest (7%) but carries layout (widths, colours, alignment). Caveat: fixtures are sanitised (placeholder uuids, same length), so their byte counts hold; the real pages are from one space. Neither source had a task list, so the task list in Q2 is built by hand.

### Q2. Strip on write (page 100032, plain)

Body sent: h1, 2 paragraphs, a table (tr/th/td with `ac:local-id`, `data-layout`), a task list (2 tasks, `ac:task-id` 1 and 2, one complete), an info macro (`ac:schema-version`, `ac:local-id`, `ac:macro-id`), a ul. 14 `local-id`, 8 `ac:local-id`.

| Request | Status | Answer |
|---|---|---|
| POST /pages under folder, body with all ids | 200 | Echo equals the later GET. 11 of 14 `local-id` and all 8 `ac:local-id` kept; the 3 dropped are the `local-id` on `ac:task-list` and the two `ac:task` (the server does not keep `local-id` there; the editor uses none there either). Macro keeps the client `ac:macro-id` and `ac:schema-version`. |
| GET /pages/{id}?body-format=storage | 200 | As above. Task list intact: 2 `ac:task-id` elements (ids 1 and 2), `ac:task-status` incomplete/complete. |
| PUT version 2, same body with every `local-id`, `ac:local-id`, `ac:macro-id`, `ac:schema-version` removed | 200 | Accepted. Response equals the later GET. |
| GET after the PUT | 200 | 0 `local-id`, 0 `ac:local-id`: NOT re-added (confirms 7a: the server never invents `local-id`). The info macro regained ` ac:schema-version="1" ac:macro-id="<new uuid>"` (a new uuid, not the old one). Every other byte is as sent. `ac:task-id` and `ac:task-status` untouched (2 tasks, ids 1 and 2, statuses kept). Table `data-layout` kept. |

### Q3. Inline comment against stripping (page 100032)

| Request | Status | Answer |
|---|---|---|
| POST /inline-comments `{pageId, body:{representation:"storage",value:"<p>..</p>"}, inlineCommentProperties:{textSelection:"gamma", textSelectionMatchCount:1, textSelectionMatchIndex:0}}` | 201 | `id`, `status: current`, `resolutionStatus: open`, `properties.inlineMarkerRef` (uuid), `inlineOriginalSelection: gamma`; also legacy `inline-marker-ref`/`inline-original-selection`. |
| GET page storage | 200 | Marker inserted into the paragraph: `<p>Alpha beta <ac:inline-comment-marker ac:ref="<marker uuid>">gamma</ac:inline-comment-marker> delta.</p>`. Version number did NOT change (still 2, no new version). Side effect: the server re-serialised the page and the info macro attributes came back in alphabetical order (`ac:macro-id ac:name ac:schema-version`), not the original order. |
| PUT version 3: body with ids stripped (also `ac:macro-id`, `ac:schema-version`), marker element kept | 200 | Accepted, version 3. Response: marker kept as `<ac:inline-comment-marker ac:ref="<same uuid>">gamma</...>`; macro attributes re-added in the old order (`ac:name ac:schema-version ac:macro-id`). |
| GET /inline-comments/{id} | 200 | Still `resolutionStatus: open`, `status: current`, same `inlineMarkerRef`, same `pageId`. Comment stays attached. |
| PUT version 4 with the marker element removed (text kept) | 200 | Accepted. Storage has 0 markers. |
| GET /inline-comments/{id} after the PUT | 200 | API unchanged: `resolutionStatus: open`, `status: current`, same `inlineMarkerRef`. The API does NOT report that the marker is gone; the comment is orphaned silently (no "dangling" status in the API). So dropping the marker loses the anchor without any error. |

### Q4. Live doc (`100033`, `subtype: live`)

| Request | Status | Answer |
|---|---|---|
| POST /pages with `subtype: "live"` and the Q2 body with ids | 200 | `subtype: live`, version 1. |
| GET storage | 200 | Same as the plain page: 11 `local-id`, 8 `ac:local-id`, macro ids kept, same 3 task-element `local-id` dropped, task ids/status intact. Byte-identical to the plain page's GET. A live doc created through the API does not get extra ids; one created in the editor was not tested (ids there are written by the editor, not the server). |
| PUT version 2, stripped body | 200 | Accepted. `subtype: live` kept, version 2. 0 `local-id`/`ac:local-id`; macro regained `ac:schema-version` and a new `ac:macro-id`; tasks intact. Identical behaviour to the plain page. Nothing visible in the API broke (version, subtype, message). Real-time editor state (cursors, collab) cannot be seen through the API. |

### Q5. schema-version and macro-id re-add

Confirmed, now with the info macro: when a macro arrives without them, the server writes `ac:schema-version="1"` and a fresh `ac:macro-id="<uuid>"` on every save (plain page PUT, live doc PUT, and the PUT with a marker). The uuid changes whenever the client sent none; if the client sends it, it is kept. `ac:local-id` / `local-id` are never added by the server (0 after each PUT), so the stored value is always only what the client sent. Consequence for "nothing to do": compare after stripping the four attributes; a stripped write will always differ from storage in those two macro attributes, so a PUT of a stripped body over an unchanged page is NOT a server no-op (new `macro-id` per save), and cfl must do its own no-op check.

### What this means for cfl

- Safe to strip on read and leave out on write: `local-id`, `ac:local-id`, `ac:macro-id`, `ac:schema-version`. Evidence: server accepts bodies without them (200, plain and live), never re-adds `local-id`, re-adds only `ac:schema-version`/`ac:macro-id` on macros, tasks and the inline marker are unaffected.
- A consequence of leaving `ac:macro-id` out: every save of a page with macros mints new macro ids (version churn is not an issue, but the stored body will differ). Fine for the hybrid.
- Keep: `ac:task-id`, `ac:task-status` (elements, intact on the round trip; no `ac:task-uuid` was seen anywhere), `ac:ref` on `ac:inline-comment-marker` (dropping the marker silently orphans the comment: API still says open), `ri:*` attributes, `ac:name` (macro and parameter names), `ac:type`/`ac:breakout-*`/`data-layout` (layout), `colspan`/`rowspan`, `href`, `style`/`class` unless a later probe shows they are safe (7% of bytes, they hold widths and colours).
- Open: `ac:breakout-mode/width`, `data-table-width`, `data-layout` removal was not probed (counts only). Editor-created live docs not probed. No `ac:task-uuid` available for testing. Stripped macros made the server rewrite `ac:macro-id`, so a page with `ac:macro-id` referenced elsewhere (a Jira macro, a synced block) was not tested.

## Commit 7b probe (page move and delete)

Second live WRITE probe, same playground folder in the personal space. Auth as before (classic token via `op run`, never printed). 43 requests: 20 GET, 6 POST (create), 11 PUT (all v1 `move`), 6 DELETE (trash); every write went to a page created in this probe. Sanitised placeholders: folder `100030`, space `100010`, homepage `100011`, created pages `100060` (A, with child), `100061` (B), `100062` (C), `100063` (live doc, under C), `100064` (T, trashed before use), `100065` (A1, child of A). Only A, B and A1 ever had a parent that was another probe page; nothing was moved outside the folder subtree.

All six pages were trashed (not purged); a final GET of each shows `status: trashed`. The order of events: A, B, C, live doc, T created under the folder, A1 under A; T trashed; B moved around; A trashed with A1 still under it; the rest trashed at the end.

| Question | Request | Answer |
|---|---|---|
| Move: status and body | PUT /wiki/rest/api/content/{B}/move/append/{A} (no body) | 200 `application/json`, body `{"pageId":"<moved id>"}` and nothing else (no version, no parent, no title). No redirect, no special headers. Fixture page-move.json. |
| Does a move bump the version? | GET /pages/{B} before and after | No. `version.number` stays 1, same `createdAt`, same message. A move leaves no version. |
| What does GET show after a move? | GET /pages/{B} | `parentId` = target, `parentType: "page"`, `position` changed (825 to 758), `status: current`. Fixture page-after-move.json. |
| Append with a FOLDER as the target | PUT .../{B}/move/append/{folder} | 200, `{"pageId":...}`. Afterwards GET shows `parentType: "folder"`, `parentId` the folder, version still 1. So v1 accepts a folder as the append target and v2 is not needed. (`api describe PUT /wiki/api/v2/pages/{id}` lists `parentId` in the body, but it needs a full-body PUT and a version bump; not probed, not needed.) |
| before/after a sibling with a DIFFERENT parent | PUT .../{B}/move/after/{A1} (A1 is under A, B under the folder) | 200. B's parent changed to A (`parentType: page`), position 1241 after A1 (860). The same with `before/{C}` moved B back under the folder (position 1163). So before/after both re-parent to the target's parent. |
| append to the CURRENT parent | PUT .../{A1}/move/append/{A} (A1 already child of A, position 522 before B at 758) | 200, accepted, `{"pageId":...}`. It reorders: A1 position 522 to 860, i.e. it goes to the end (children list changed from [A1, B] to [B, A1]). Version unchanged (1). So it is NOT a no-op. Fixture page-move-same-parent-children.json (the order after). |
| Move into its own descendant | PUT .../{A}/move/append/{A1} (A1 child of A) | 400. Fixture page-move-loop-400.json: `{"statusCode":400,"data":{"authorized":true,"valid":true,"errors":[],"successful":true},"message":"com.atlassian.confluence.api.service.exceptions.api.BadRequestException: Cannot move the content here as it creates a parent-child loop."}`. The error shape is the v1 one (`statusCode`, `data`, `message`), not v2 `errors[]`. |
| Move onto itself | PUT .../{A}/move/append/{A} | 400, message `... BadRequestException: Invalid to perform any move operation where source is same as target`. Fixture page-move-self-400.json. |
| Non-existent target | PUT .../{A}/move/append/999999999 | 404, message `... NotFoundException: The target content provided does not exist.` Fixture page-move-target-missing-404.json. |
| Move a trashed page | PUT .../{T}/move/append/{C} (T trashed) | 404, message `... NotFoundException: The source content provided does not exist.` Fixture page-move-source-trashed-404.json. |
| Move onto a trashed page | PUT .../{B}/move/append/{T} | 404, same text as a missing target (`The target content provided does not exist.`). Fixture page-move-target-trashed-404.json. |
| Move a live doc | PUT .../{L}/move/append/{C} | 200, `{"pageId":...}`, same as a page. GET afterwards: `subtype: live`, version still 1, `parentType: page`, `parentId` = C. No difference. |
| Delete a page that has a child | DELETE /pages/{A} while A1 is under A | 204, empty body. GET A: 200, `status: trashed`, `parentId/parentType/position: null`, `body: {}`. Fixture page-trashed-with-children.json. |
| Where does the child end up? | GET /pages/{A1} | 200, `status: current` (NOT trashed), `parentId` = the folder (A's old parent), `parentType: folder`, `position` a large new value, version 1. So trashing a page moves its children up to the grandparent; they are not trashed. Fixture page-child-after-parent-trash.json. |
| Other surprises | all | Move returns 200 (not 204); `Content-Type: application/json`; no `Location`; no `Set-Cookie` of note. Create returns 200 as in 7a. v1 errors carry no `errors[]` and no ids. The 404 for a missing source and for a missing target differ only in the message text. |

### What this means for cfl

- `page move`: success is `200 {"pageId":...}`; no version change, so cfl must not claim a new version. After a move a GET `/pages/{id}` shows the new `parentId`/`parentType`; use it to confirm if wanted, or trust the 200.
- "Nothing to do" for `--parent P` when the page already has parent P is a cfl choice, not an API one: the API accepts it and reorders the page to the end of its siblings. A user who really wants "move to the end" has no other way, so the dry run should say `nothing to do: already a child of P` and that is a deliberate departure (document it; do not send the request). For `--before/--after X` the page's parent already equals X's parent and the position would change anyway, so never treat before/after as nothing-to-do unless the page is already directly before/after X (needs the children list; optional).
- `--parent` may be a folder: v1 append accepts a folder id. The PAGE resolver gives 404 for a folder in `/pages`, so `--parent` (and the page-ref used for before/after targets, which must be a page or folder, unprobed for folders with before/after) needs the folder fallback via `/folders/{id}`, as already noted in 7a.
- `--before/--after` take the target's parent (the page is re-parented), so the dry run should print the resulting parent: `would move X before Y (under parent Z)` and read Y's parent and type first.
- Pre-flight checks worth doing in cfl to avoid the opaque v1 errors: source and target must be current (a trashed target or source is a 404 with the "does not exist" text, with no id in it), source must differ from the target, the target must not be a descendant of the source (v1 400 "parent-child loop"; ancestors of the target give the check for one extra GET, or let the server refuse and map the message). Map the v1 error `message` (strip the Java class prefix) into the cfl error text.
- `page delete`: the 204 is empty, and a repeated DELETE gives 404 (7a), so "nothing to do" is the same GET-status check as before. Children are NOT deleted, they move up to the grandparent. The dry run therefore does not need a "children will be trashed" warning; it should say instead `would trash PAGE (N children move up to <grandparent>)`, where N comes from `direct-children`. Useful but optional, one extra GET.
- Live docs move like pages; no special handling.

### Fixtures saved

All under testdata/confluence/. Ids: folder `100030`, space `100010`/`EX`, homepage `100011`, pages `100060` (A), `100061` (B), `100065` (A1); titles `Example Page 30` (A), `31` (B), `35` (A1); host `example.atlassian.net`; author/owner the usual placeholder; tiny links dummy; dates kept as read.

| File | From | Sanitised how |
|---|---|---|
| page-move.json | 200 of a move | id |
| page-move-loop-400.json | A append A1 | none needed (no id in the body) |
| page-move-self-400.json | A append A | none needed |
| page-move-target-missing-404.json | append to a non-existent id | none needed |
| page-move-source-trashed-404.json | move of a trashed page | none needed |
| page-move-target-trashed-404.json | append onto a trashed page | none needed |
| page-after-move.json | GET B after the move under A | ids, title, host, account, tiny link |
| page-move-same-parent-children.json | GET direct-children of A after append of A1 to A | ids, titles, host |
| page-trashed-with-children.json | GET of A after DELETE | ids, title, host, account, tiny link |
| page-child-after-parent-trash.json | GET of A1 after A was trashed | same |

Leak check (new fixtures and this section): grep for the real site host, the real account id, the real folder, page and space ids (folder, the existing named page, all six created ids), the account and user name, the personal space key and the probe title prefix: no matches.

### Open items

- Cross-space move (target in another space) not probed, per the safety limits (it would need a page outside the playground). The `PUT .../move` doc does not say; treat as unknown and let the server's error through.
- before/after with a FOLDER as the target not probed (only append).
- Moving to a page under a live doc, `position` semantics beyond ordering (values are large, not dense), and whether v1 move requires the `X-Atlassian-Token` header (it was not sent and worked) are not further explored.
- Permission errors (403) on move/delete not probed.

## Commit 7c probe (comment add and labels)

Third live WRITE probe, same playground folder in the personal space. Auth as before (classic token via `op run`, never printed). 44 requests: 6 GET, 23 POST (3 page creates, 8 comment creates, 12 label adds), 15 DELETE (2 page trashes plus 1 earlier trash of T, 4 comment deletes, 8 label removes). Every write went to a page created in this probe. Sanitised placeholders: folder `100030`, space `100010`/`EX`, plain page P `100070` (`Example Page 40`), live doc L `100071` (`Example Page 41`), page T `100072` (trashed before use), comments `100073` (storage, on P), `100074` (wiki, on P), `100075` (ADF, on P), `100076` (on L), label ids `100080` to `100088`.

Final status: P, L and T are trashed (not purged). All four comments created were deleted with v2 DELETE (204). Labels left behind on the trashed P: `two`, `words`, `cfl-probe-m1`, `cfl-probe-m2` (not removed, to stay within the request budget; the page is trashed). The `my:` personal label and the other labels were removed.

| Question | Request | Answer |
|---|---|---|
| 1. Create a footer comment | POST /wiki/api/v2/footer-comments `{pageId, body:{representation:"storage", value:"<p>..</p>"}}` | 201 (not 200, unlike page create), `Content-Type: application/json`, `Location: /wiki/api/v2/footer-comments/<id>`. Body: `id`, `status: current`, `title: "Re: <page title>"`, `pageId`, `version{number:1,message:"",minorEdit,authorId,createdAt,contributorIds:[]}`, `body.storage{representation,value}` (echoed as sent), `_links{webui (with ?focusedCommentId=<id>), base}`. No `resolutionStatus`, unlike the list. Fixture comment-create.json. |
| Does the page version change? | GET /pages/{P} after the comment and again after labels | No. `version.number` stays 1, same `createdAt`. |
| 2. Other representations | POST with `wiki`, then `atlas_doc_format` (value a JSON string) | Both 201. The server converts and stores storage: `*wiki* comment` became `<p><strong>wiki</strong> comment</p>`, the ADF paragraph became `<p>adf</p>`. The response always shows `representation: storage`. Informational. Fixture comment-create-wiki.json. |
| 3. Comment on a live doc | POST with L's pageId | 201, identical shape, `title: "Re: <live title>"`. No difference. Fixture comment-create-live.json. |
| 4. Comment on a trashed page / missing id | POST with T's id; with `999999999` | Both 404 `{"errors":[{"status":404,"code":"NOT_FOUND","title":"Could not find container with id [<id>], type [page], and status [current]","detail":null}]}`. Same text for trashed and missing (the id is in the title). Fixtures comment-create-trashed-404.json, comment-create-missing-404.json. |
| 5. Malformed storage | POST with `<p>unclosed` | 400 `BAD_REQUEST`, title `Error parsing xhtml: Unexpected close tag </xml>; expected </p>.\n at [row,col {unknown-source}]: [1,376]` (the server wraps the body in an `<xml>` element, so the column is not meaningful). Fixture comment-create-malformed-400.json. |
| Empty body | POST with `value: ""` | 400 `BAD_REQUEST`, title `Could not create content with type comment`. Whitespace-only not probed. Fixture comment-create-empty-400.json. |
| 6. Blog post comments | `go run . api describe POST /wiki/api/v2/footer-comments` (offline) | Body properties, all optional in the schema: `pageId`, `blogPostId`, `attachmentId`, `customContentId`, `parentCommentId`, `body`. So a blog id needs `blogPostId`, not `pageId`; `parentCommentId` makes a reply. Not probed. |
| 7. Add one label | POST /wiki/rest/api/content/{P}/label `[{"prefix":"global","name":"cfl-probe-a"}]` | 200, `Content-Type: application/json`. Body `{"results":[{"prefix","name","id","label"}],"start":0,"limit":200,"size":N}`, where `results` is the page's WHOLE label list after the add, not just the new label. Fixture label-add.json. |
| Several in one POST | POST `[m1, m2]` | 200, one request, both added; results list all 3 labels of the page. Fixture label-add-multi.json. |
| 8. Label already present | POST `cfl-probe-a` again | 200, no duplicate, same list and ids. Idempotent; cfl cannot tell "already there" from the response, so it must compare against `label list` first for `nothing to do`. |
| 9. Uppercase | POST `CFL-Probe-B` | 200, stored lowercase as `cfl-probe-b`. |
| A space | POST `two words` | 200, split into TWO labels `two` and `words` (no error). Fixture label-add-space-split.json. |
| Special characters | POST `a:b` | 400, v1 error shape: `{"statusCode":400,"data":{"authorized":true,"valid":false,"errors":[{"message":{"key":"label.contains.invalid.chars","args":["global:a:b"," , !, #, &, (, ), *, ,, ., :, ;, <, >, ?, @, [, ], ^"]}}],"successful":false},"message":"...BadRequestException: Could not add labels to content with id ContentId{id=<id>}"}`. The args list the refused characters: space, `!`, `#`, `&`, `(`, `)`, `*`, `,`, `.`, `:`, `;`, `<`, `>`, `?`, `@`, `[`, `]`, `^`. Fixture label-add-colon-400.json. |
| Non-ASCII | POST `ä` | 200, accepted and stored as `ä`. |
| Empty name | POST `""` | 400 `{"statusCode":400,"message":"java.lang.IllegalArgumentException: Invalid label ''"}`. Fixture label-add-empty-400.json. |
| Mixed batch | POST `[ok, a:b]` | 400, the same error, and the valid label `cfl-probe-ok` was NOT added: the batch is atomic. The error names only the first bad label. |
| 10. Version change | GET /pages/{P} after all label changes | No. `version.number` still 1. |
| 11. Remove a present label | DELETE /wiki/rest/api/content/{P}/label?name=cfl-probe-a | 204, empty body. |
| Remove an absent label | DELETE ...?name=never-there | 404 `{"statusCode":404,"data":{...},"message":"...NotFoundException: No label found with name: never-there"}`. Fixture label-remove-absent-404.json. |
| URL-encoding | DELETE ...?name=%C3%A4 | 204, the percent-encoded `ä` removed the label. Names with `:` or space cannot exist, so there is nothing to encode beyond UTF-8 percent-encoding. |
| Case on delete | DELETE ...?name=CFL-Probe-B | 204, removed `cfl-probe-b`: the server lowercases the name on delete too. |
| 12. State afterwards | GET /wiki/api/v2/pages/{P}/labels | 200, `results[]` of `{id,name,prefix}` (no `label` field), `_links` with `base` only, sorted by id, not by name. Fixture labels-after.json. A `my` prefix label shows `prefix: "my"`. |
| Personal `my:` label | POST `[{"prefix":"my","name":"cfl-probe-my"}]` | 200, stored with `prefix: my`. DELETE ?name=`my:cfl-probe-my` is 404 (`No label found with name: my:cfl-probe-my`); DELETE ?name=`cfl-probe-my` is 204. So the delete takes the bare name, whatever the prefix. |
| 13. Label on the live doc | POST on L | 200, same as a page. Removal 204. No difference. |
| Label on the trashed page | POST on T; DELETE ?name= on T | Both 404 v1 shape, message `NotFoundException: No content found with id : <id> and status [current, draft]`. Fixture label-add-trashed-404.json. |
| 14. Other | all | Comment create is 201 and carries `Location`; label add is 200 (not 201); label delete is 204; comment delete (v2) is 204. The comment `authorId` in the response is the account id as on pages. v1 errors have the `statusCode/data/message` shape, v2 the `errors[]` shape (as in 7b). No redirects, no `Set-Cookie` of note. |

### What this means for cfl

- Label names: validate before sending. Lowercase them (the server does, on add and delete, so `label add` and `remove` should print the lowercased name). Refuse empty names and names containing any of space, `! # & ( ) * , . : ; < > ? @ [ ] ^` with a clear message and zero requests; this beats the server, which splits a space into two labels silently (`two words` becomes `two` and `words`) and gives a vague 400 for the rest. Non-ASCII is fine. Percent-encode the name in the DELETE query.
- Label already present or absent: add is idempotent but gives no signal, so cfl compares against `GET /pages/{id}/labels` (paged) first and prints `nothing to do: already labelled X` and sends nothing. A remove of an absent label is a 404 `No label found`, so the same pre-check gives `nothing to do: no label X`. Beware of the labels list `prefix`: a `my` label exists next to a `global` one; the plan only needs `global`, so cfl should say that `my:` labels are not handled (they are removed by bare name, which may remove the wrong one).
- Batch: one POST accepts many labels but is atomic (one bad name fails all, naming only the first). Since cfl validates names up front, a single POST for all new labels is safe and is one write for `--apply` ("exactly one write"). The response lists the page's whole label set, so confirm from it. Remove has no batch form: one DELETE per label.
- Comment bodies: the API takes storage; `wiki` and `atlas_doc_format` are converted, but cfl should keep local conversion. Follow `page create`: markdown by default (small strict subset), `--format raw` passthrough after a well-formedness check, since the server's own XML error is opaque (column of the `<xml>` wrapper). Refuse an empty body locally (server: 400 `Could not create content with type comment`). `comment add` takes `--body`/`--file` as the plan says; a `--format` flag is optional. Output: the new comment id plus its webui URL (`_links.webui` already includes `?focusedCommentId=`).
- Live docs: comments and labels work exactly like on pages, no special handling or warning. Trashed pages: both comment and label writes give 404 without saying "trashed"; cfl can map a 404 on write to a GET of the page and say `page X is trashed` (the GET gives `status: trashed`), or let the 404 text through.
- Neither writes change the page version, so cfl must not print a version for these commands, and `--expected-version` has no meaning here.
- The `comment add` dry run reads the page (exists, current) and prints `would add comment (N chars) to PAGE`; no ids come back until `--apply`.

### Fixtures saved

All under testdata/confluence/. Ids: folder `100030`, space `100010`/`EX`, pages `100070` (P), `100071` (L), `100072` (T), comments `100073` to `100076`, label ids `100080` to `100088`, host `example.atlassian.net`, author the usual placeholder, titles `Example Page 40`/`41`, dates kept as read.

| File | From | Sanitised how |
|---|---|---|
| comment-create.json | 201 of a storage comment | ids, title, host, author, space key |
| comment-create-wiki.json | 201 of a `wiki` comment | same |
| comment-create-live.json | 201 of a comment on a live doc | same |
| comment-create-trashed-404.json | comment on a trashed page | id in the title |
| comment-create-missing-404.json | comment on `999999999` | none needed |
| comment-create-malformed-400.json | unclosed `<p>` | none needed |
| comment-create-empty-400.json | empty body | none needed |
| label-add.json | add one label | label id |
| label-add-multi.json | add two more, list of 3 | label ids |
| label-add-space-split.json | `two words` | label ids |
| label-add-colon-400.json | `a:b` | page id |
| label-add-empty-400.json | empty name | none needed |
| label-remove-absent-404.json | DELETE of an absent label | none needed |
| label-add-trashed-404.json | add on a trashed page | page id |
| labels-after.json | GET v2 labels | label ids, host |

Leak check (new fixtures and this section): grep for the real site host, the real account id, the real ids, the user name, the personal space key and the probe title prefix: no matches.

### Open items

- A comment on a blog post, a reply (`parentCommentId`), `attachmentId`/`customContentId` targets and whitespace-only bodies not probed.
- Label name length limit and the maximum labels per page not probed.
- Labels of other prefixes (`team`, `system`) not probed; `my` labels could not be removed with the prefix in the name.
- Four labels were left on the trashed probe page `100070`.
- Permission errors (403) on comment and label writes not probed.

## Commit 7d probe (attachment upload)

Fourth live WRITE probe, same playground folder in the personal space. Auth as before (classic token via `op run`, never printed). 44 requests: 6 GET, 4 POST (3 page creates, 1 deliberate attachment POST), 20 PUT (all multipart attachment uploads, 8 of them error or edge cases), 14 DELETE (3 page trashes, 11 attachment deletes). Every write went to a page created in this probe. Uploaded content was only tiny files generated for the probe (10-byte text files, a 69-byte PNG, an empty file). Sanitised placeholders: folder `100030`, space `100010`/`EX`, plain page P `100100` (`Example Page 50`), live doc L `100101` (`Example Page 51`), page T `100102` (`Example Page 52`, trashed before use), attachments `att100110` (a.txt on P), `att100111`, `att100112` (the PNG), `att100113` (a.txt on L), `att100114` (empty file).

Final status: P, L and T are trashed (not purged). All 11 attachments created were deleted with v2 `DELETE /attachments/{id}` (204 each; trashes them, no purge). Nothing is left behind except the trashed pages.

| Question | Request | Answer |
|---|---|---|
| 1. New file | PUT /wiki/rest/api/content/{P}/child/attachment, header `X-Atlassian-Token: no-check`, `-F file=@a.txt` | 200 (not 201), `Content-Type: application/json`, no `Location`. Body is the v1 list envelope even for one file: `{"results":[{...}],"size":1,"_links":{"base":".../wiki","context":"/wiki"}}`. The result is a v1 content object, NOT the v2 shape: `id: "att<digits>"` (e.g. `att100110`; real ids are 8-digit numbers, not sequential), `type: "attachment"`, `status: current`, `title`, `version{by{...whole user object with email...}, when, friendlyWhen, number:1, minorEdit:false, message?, contentTypeModified}`, `container{id,type:"page",title,...}` (the page), `metadata.mediaType`, `extensions{mediaType, fileSize, mediaTypeDescription, fileId, collectionName:"contentId-<pageId>"}`, `_links{webui,self,download}`, plus `ari`, `base64EncodedAri`, `_expandable`. `_links.download` is `/rest/api/content/{pageId}/child/attachment/{attId}/download` (no `/wiki`, same form as v2 `downloadLink`). No `fileSize` or `mediaType` at the top level (they live in `extensions`), no `pageId` (use `container.id`). Fixture attachment-upload.json. |
| Page version | GET /pages/{P} before and after all uploads | Unchanged, `version.number` stays 1. |
| 2. Same name, different content, PUT | PUT same name with other content | 200, SAME id, `version.number: 2`, `fileSize` updated, new `fileId`. Not a duplicate. Fixture attachment-upload-version2.json. |
| Same name via POST | POST same path, same multipart | 400 v1 shape: `{"statusCode":400,"data":{...},"message":"...BadRequestException: Cannot add a new attachment with same file name as an existing attachment: a.txt"}`. Fixture attachment-upload-post-duplicate-400.json. |
| 3. Byte-identical content | PUT the same bytes again | 200, still a new version (3), same id, NEW `fileId`. The server never says "unchanged". Fixture attachment-upload-identical.json. |
| Hash or checksum in metadata | v2 GET /attachments/{id}, v2 GET /pages/{P}/attachments, v1 upload response | None. v2 fields: `_links, comment, createdAt, downloadLink, fileId, fileSize, id, mediaType, mediaTypeDescription, pageId, status, title, version{authorId,createdAt,message,minorEdit,number}, webuiLink`. `fileId` is a per-version UUID, not a content hash (identical bytes got a different one). So "nothing to do" needs `fileSize` equality first (cheap, from the list), then a download and compare of the bytes (or a local hash of the download). |
| 4. `comment` and `minorEdit=true` | PUT with `-F comment=... -F minorEdit=true` | Both accepted (200). `version.message` in the v1 response is the comment, `version.minorEdit: true`. The v2 list/GET show them as `comment`, `version.message` and `version.minorEdit` (not rechecked after the PUT; the v1 response is the proof). Without the fields `message` is null and `minorEdit` false. Fixture attachment-upload-comment.json. |
| 5. Media type | PNG named `t.png` (no explicit type; curl guesses) | `image/png`. |
| | file `noext` (curl sends `application/octet-stream`) | `application/octet-stream`. Re-upload of the same name with `type=text/plain` changed it to `text/plain` (new version 2). |
| | PNG bytes named `t_as_txt.txt` | `text/plain`: no sniffing of the content. |
| | text bytes named `text_as_png.png` | `image/png`: the header (curl derived it from the extension) is trusted. |
| | `octet.bin` with explicit `type=image/png` | `image/png`. So the server stores the part's Content-Type as given; it does not sniff and does not override from the filename when a type is sent. A part with NO Content-Type header could not be produced with curl and was not probed. |
| 6. Spaces in the name | `filename=sp ace.txt` | 200, title `sp ace.txt` kept. |
| Non-ASCII | `filename=ä.txt` (raw UTF-8 in the part) | 200, title `ä.txt` kept. |
| Path in the name | `filename=dir/x.txt` | 200, title `x.txt`: the directory part is stripped by the server. cfl should send only the base name anyway. |
| Case on re-upload | `filename=A.txt` while `a.txt` exists | 200, updated the EXISTING attachment (same id, version 5), and the title stayed `a.txt`. The name match is case-insensitive and the original case is kept. |
| 7. Empty file | 0-byte `empty.txt` | 200, `fileSize: 0`, `text/plain`. Accepted. Fixture attachment-upload-empty.json. |
| 8. Trashed page | PUT on T | 404 v1 shape, `NotFoundException: No content found with id : ContentId{id=<id>} and status [current], there is a content object with status : trashed`. Names the trashed state. Fixture attachment-upload-trashed-404.json. |
| Missing page | PUT on `999999999` | 404 v1 shape, `NotFoundException: No content found with id: ContentId{id=999999999}`. Fixture attachment-upload-missing-404.json. |
| No `X-Atlassian-Token` | PUT to P with Basic auth, header omitted | 200: it WORKED (it updated an existing `x.txt` to version 2, fileSize 2). With Basic auth the XSRF header is evidently not enforced here. cfl should still send `no-check`, since the docs require it and other auth routes (gateway, cookie) may enforce it. |
| No file part | PUT with the header but no body | 415 v2 shape: `{"errors":[{"status":415,"code":"UNSUPPORTED_MEDIA_TYPE","title":"org.springframework.web.HttpMediaTypeNotSupportedException: Content type '' not supported"}]}`. Fixture attachment-upload-nofile-415.json. Not reachable from cfl (it always sends a file part). |
| 9. Live doc | PUT on L | 200, identical shape, `container` is the live doc, `version.number: 1`. No difference. Fixture attachment-upload-live.json. |
| 10. Size limit | GET /wiki/rest/api/settings/systemInfo; headers of the uploads | Nothing exposes a maximum: systemInfo has no upload limit, and the upload responses carry no size header. Not probed further (nothing large was uploaded). |
| 11. Other | all | 200 not 201; no `Location`; no redirects; the response is `{results:[...]}` with one element for one file (cfl takes `results[0]`); v1 and v2 error shapes mixed as before (v1 `statusCode/data/message` for 400 and 404, v2 `errors[]` for the 415). The v1 upload response embeds a full user object including an e-mail address in `version.by`: do not print it. Fixture png: attachment-upload-png.json. |

### What this means for cfl

- Create vs new version: PUT is create-or-update by name, case-insensitive, and keeps the id. The POST route refuses an existing name with a 400. So cfl should use PUT and look the name up first (list the page's attachments, match case-insensitively on `title`): absent means "would upload NAME (N bytes) as new attachment"; present means "would upload a new version N+1 of NAME (id)". A re-upload of an existing name overwrites silently on the server, so it should need an explicit flag (suggest `--replace`, refused without it with a message naming the existing id and version); a dry run should still show it.
- Nothing to do: identical bytes still produce a new version (and a new `fileId`), and no hash is exposed. cfl compares `fileSize` from the list with the local size, and only on a match downloads the current version (the existing download path) and compares bytes; equal means `nothing to do: NAME is unchanged (att..., version N)` with no write. A mismatch in size is a change with no download.
- Filename: send only the base name of FILE (strip any directory, the server does it too); spaces and non-ASCII work. Match existing names case-insensitively, and report the stored title back (case of the existing name wins).
- Media type: the server trusts the part's Content-Type and does not sniff. cfl should send an explicit type derived from the extension (`mime.TypeByExtension`, falling back to `application/octet-stream`) and say the stored `extensions.mediaType` in the result. A wrong extension means a wrong type; there is no server-side repair.
- Flags: `comment` and `minorEdit` are accepted and worth exposing as `--message M` (mapped to the form field `comment`, matching `page update --message`) and `--minor`. Neither is needed for a first version.
- Size: no limit was discoverable. cfl should refuse an empty FILE argument only if it wants to (the server accepts 0 bytes), check that FILE is a regular file, and let the server's error report an over-limit upload (not probed). It must not read large files into memory (stream the multipart body).
- Trashed pages give a 404 that says `status : trashed` (better than the comment and label writes); a missing page gives a 404 without it. A live doc behaves exactly like a page, so no special handling or warning.
- Output: print the attachment id, title, version, media type and size from `results[0]` (`extensions.fileSize`, `extensions.mediaType`, `container.id`). The page version does not change, so print none for the page. Build the download link as origin + `/wiki` + `_links.download`.

### Fixtures saved

All under testdata/confluence/. Ids: folder `100030`, space `100010`/`EX`, pages `100100` (P), `100101` (L), `100102` (T), attachments `att100110` to `att100114`, host `example.atlassian.net`, author the usual placeholder (the whole `version.by` user object was reduced to a placeholder user with no e-mail), `ari`/`base64EncodedAri` fields removed, `fileId` dummy UUIDs, cloud id and tiny link dummies, titles `Example Page 50` to `52`, dates kept as read.

| File | From | Sanitised how |
|---|---|---|
| attachment-upload.json | 200 of a first PUT | ids, title, host, user object, ari fields, space key, UUIDs |
| attachment-upload-version2.json | PUT same name, new content | same |
| attachment-upload-identical.json | PUT identical bytes (version 3) | same |
| attachment-upload-comment.json | PUT with `comment` and `minorEdit` | same |
| attachment-upload-png.json | PUT of a PNG | same |
| attachment-upload-empty.json | PUT of a 0-byte file | same |
| attachment-upload-live.json | PUT to a live doc | same |
| attachment-upload-post-duplicate-400.json | POST with an existing name | none needed |
| attachment-upload-trashed-404.json | PUT to a trashed page | page id |
| attachment-upload-missing-404.json | PUT to a missing page | none needed (`999999999` is not a real id) |
| attachment-upload-nofile-415.json | PUT without a file part | none needed |

Leak check (new fixtures and this section): grep for the real site host, the real account id, the real ids, the user name, the personal space key and the probe title prefix: no matches.

### Open items

- A part with no Content-Type header at all was not probed (curl always sends one).
- The maximum upload size was not probed (nothing large uploaded) and no endpoint exposes it; the over-limit error is unknown.
- The v2 view of `comment` and `minorEdit` after an upload was not re-read.
- Whether the missing `X-Atlassian-Token` header is also accepted on the scoped-token gateway route was not probed.
- A re-upload to a trashed attachment, an attachment on a blog post, and 403 (no permission) were not probed.
- Re-uploading with a different case changes nothing about the stored title; renaming is not possible through this endpoint.
