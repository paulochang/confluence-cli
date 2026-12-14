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
