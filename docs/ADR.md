# Architecture decisions

Describes the architecture as designed. Items marked "planned" are not implemented yet; the scaffold only has the dispatcher, help, version and exit codes. See [plan.md](plan.md) for the commit sequence.

## 1. Data source: Confluence Cloud REST v2 (planned)

Use the v2 API wherever it has the endpoint. Use v1 only where v2 lacks one: CQL search, adding and removing labels, attachment upload and download, and move. Reason: v2 is the supported, paginated direction; v1 is needed only for those gaps, so each v1 use is a documented exception.

## 2. Two layers: hand-written commands and an `api` passthrough (implemented)

Frequent or noisy uses get their own command with a compact output; everything else goes through `cfl api`. Reason: an agent should never be blocked by a missing command, and a command should exist only where it saves tokens or adds safety.

## 3. Credential source (implemented as a library, not wired to commands yet)

The keychain comes first, filled by `cfl login`. The `CONFLUENCE_URL`, `CONFLUENCE_EMAIL` and `CONFLUENCE_TOKEN` environment variables are only a fallback when there is no keychain login. The token is never written to a file, never passed in argv and never printed. Scoped tokens go through the Atlassian gateway. Reason: the keychain keeps the secret out of shell history and dotfiles, and an environment fallback lets CI and agents run without a login. Confluence answers a wrong or wrong-product token with 403 "caller cannot access Confluence", never 401 (probe 2026-12-14), so the client treats that body as the auth answer: it names the credential source and tries the gateway route.

## 4. Output formats (implemented for help and errors, planned for data)

Plain text, tab-separated with one header row, is the default. `--json` prints one compact line. Status lines (`more:`, `no results`, `dry run:`) go to stderr. Reason: plain text costs the fewest tokens for an agent, and stdout stays parseable because status never mixes into it.

## 5. Exit codes (implemented)

0 success, 1 failure, 2 usage error (a mistyped command line, with one `error:` line naming the right `-h`). Reason: a script or agent can tell "I called it wrong" from "the call failed".

## 6. Redirects are not followed, except for attachment download (implemented)

The HTTP client never follows redirects, so credentials cannot be sent to a URL the server supplies. A 3xx is an error that names the target without its query. Reason: a redirect is the usual way a token leaks to a third host.

The one exception is `cfl attachment download`, implemented in `internal/client/download.go`. The request is built from ids (`GET /wiki/rest/api/content/{pageId}/child/attachment/{attId}/download`), never from the `downloadLink` the server returns. It goes through the authenticated client, which answers 302. Exactly one redirect is then followed, and only when all of these hold:

- the Location is an absolute `https` URL with a host and no user info (anything else is refused, and nothing is requested);
- the method is GET;
- the request uses a separate `http.Client` that has no Authorization header, no cookie jar and no credentials of any kind (it shares only the transport's TLS settings), and whose CheckRedirect refuses any further redirect (the error names scheme, host and path of the second target);
- the Location's query is a signed URL: it is never printed or logged, and error messages name scheme, host and path only.

A non-2xx answer from the media host is an error about the media host. It is never taken for an answer of the configured site: it cannot trigger the gateway fallback, is not an auth error and is not retried. A 200 from the site itself with a body is saved as well. The binary GETs are not retried; the metadata reads use the normal read retry. Probe: docs/confluence-probe-2026-12-14.md ("Commit 4-5 probe").

## 7. Bodies are converted locally; writes are storage-first (implemented)

The REST API has no markdown representation, so `cfl` converts page bodies between storage format and markdown itself. Reason: there is no server-side option, and converting locally keeps the output small for agents.

Writes are storage-first (decision 2026-12-14, user): `page update` takes `--format raw` by default (`page create` takes markdown: a new page has nothing to lose, and raw is for macros, layouts, colours, mentions and page links) (Confluence storage format, XHTML, sent byte for byte after a well-formedness check; `storage` was renamed to `raw` so it is clear cfl changes nothing); `--format markdown` is an explicit opt-in for convenience. Reason: a round trip through the converter loses macros and formatting, while the native format is exact. The edit workflow is `page view PAGE --format stripped --body-only > f.xml`, edit, `page update PAGE --format stripped --file f.xml --expected-version N`. Three formats: `markdown` (compact, lossy read; the `page view` default), `stripped` (the storage body without editor ids the server does not need; exact, for edits) and `raw` (storage unchanged). `stripped` removes `local-id` and `ac:local-id` only on plain XHTML elements and `ac:schema-version` only when it is "1"; it keeps `ac:macro-id`, ids on `ac:` elements and every other byte (`convert.Strip`; evidence: docs/confluence-probe-2026-12-14.md, "Hybrid format probe"). Measured on the fixtures, raw to stripped is 32338 to 31018, 4567 to 4391 and 23473 to 16454 bytes, against 5559, 1785 and 5548 for the lossy markdown view.

A lossless markdown plus ```` ```storage ```` island "hybrid" was built and dropped (commit 15b1e01): it measured 32338 to 31142, 4567 to 4447 and 23473 to 16767 bytes, so nearly all of its saving came from the id stripping and not from markdown, the extensions estimated at 1.7 to 3.4 times the lossy view at best, and it needed a fence syntax an agent can break. `--format hybrid` is an unknown format. `page view --body-only` prints just the body, byte for byte, so the file round-trips to `nothing to do`. A storage body cut by `--max-bytes` warns `do not use it for page update` and sets `truncated` in `--json`. Input that does not start with a tag is refused with a `use --format markdown` hint, because a well-formedness check alone accepts bare text.

## 8. Writes are a dry run until `--apply` (implemented for `page create`, `page update`, `page move` and `page delete`)

A write command does its reads and checks, prints `would <one line>` on stdout and `dry run: add --apply to write` on stderr, and sends no write; `-n`/`--dry-run` says the same and is not listed in help, `-n --apply` is a usage error. `--apply` sends exactly one write. A change that would change nothing prints `nothing to do: ...` on stderr (exit 0) and sends none. The `api post|put|delete` passthrough is the one exception (decision 2): it sends unless `--dry-run`, because the request is the whole command. Page updates compare normalised storage (`ac:macro-id`, `ac:schema-version` and `local-id` removed) because the server rewrites those, send a full-body PUT at version N+1 (title-only goes to `/pages/{id}/title`), refuse a stale `--expected-version` and map the 409 to `page changed: current version is V`. A live doc needs `--expected-version`: the API accepts a full-body replace, but it can overwrite edits in progress, so that is a cfl choice. Reason: an agent should see what a write would do before it does it, and a repeated run should not create versions. Unreadable or unconvertible body input is a usage error (exit 2) found before any request, as for `api --body`. `page move` and `page delete` follow the same rules (probe: docs/confluence-probe-2026-12-14.md, "Commit 7b probe"). `page move` sends one v1 `PUT /wiki/rest/api/content/{id}/move/{append|before|after}/{target}` (decision 1: v2 has no move); it leaves no version, `append` takes a page or a folder, and `before`/`after` also re-parent the page to the target's parent. A move of a page to the parent it already has is "nothing to do" in cfl, although the server accepts it and moves the page to the end of its siblings: this is a cfl choice (the nothing-to-do rule of this decision wins over reordering). Moves across spaces are refused by cfl (not probed), and so are a trashed source or target and a folder as a `before`/`after` target (not probed). The v1 refusals (`{statusCode,data,message}`, Java class prefix) are worded in one line (`move refused: ...`). `page delete` sends one `DELETE /wiki/api/v2/pages/{id}` with no query, so it only trashes and never purges; children are not trashed but move up to the page's parent, so the dry run names them; an already trashed page (also found out by a 404 followed by a read) is "nothing to do"; PAGE is an id or URL only.
