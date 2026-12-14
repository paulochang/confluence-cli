# Architecture decisions

Describes the architecture as designed. Items marked "planned" are not implemented yet; the scaffold only has the dispatcher, help, version and exit codes. See [plan.md](plan.md) for the commit sequence.

## 1. Data source: Confluence Cloud REST v2 (planned)

Use the v2 API wherever it has the endpoint. Use v1 only where v2 lacks one: CQL search, adding and removing labels, attachment upload and download, and move. Reason: v2 is the supported, paginated direction; v1 is needed only for those gaps, so each v1 use is a documented exception.

## 2. Two layers: hand-written commands and an `api` passthrough (planned)

Frequent or noisy uses get their own command with a compact output; everything else goes through `cfl api`. Reason: an agent should never be blocked by a missing command, and a command should exist only where it saves tokens or adds safety.

## 3. Credential source (implemented as a library, not wired to commands yet)

The keychain comes first, filled by `cfl login`. The `CONFLUENCE_URL`, `CONFLUENCE_EMAIL` and `CONFLUENCE_TOKEN` environment variables are only a fallback when there is no keychain login. The token is never written to a file, never passed in argv and never printed. Scoped tokens go through the Atlassian gateway. Reason: the keychain keeps the secret out of shell history and dotfiles, and an environment fallback lets CI and agents run without a login. Confluence answers a wrong or wrong-product token with 403 "caller cannot access Confluence", never 401 (probe 2026-12-14), so the client treats that body as the auth answer: it names the credential source and tries the gateway route.

## 4. Output formats (implemented for help and errors, planned for data)

Plain text, tab-separated with one header row, is the default. `--json` prints one compact line. Status lines (`more:`, `no results`, `dry run:`) go to stderr. Reason: plain text costs the fewest tokens for an agent, and stdout stays parseable because status never mixes into it.

## 5. Exit codes (implemented)

0 success, 1 failure, 2 usage error (a mistyped command line, with one `error:` line naming the right `-h`). Reason: a script or agent can tell "I called it wrong" from "the call failed".

## 6. Redirects are not followed (implemented as a library, not wired to commands yet)

The HTTP client never follows redirects, so credentials cannot be sent to a URL the server supplies. The one exception is attachment download (planned, not implemented yet), which is documented in its command. Reason: a redirect is the usual way a token leaks to a third host.

## 7. Bodies are converted locally (planned)

The REST API has no markdown representation, so `cfl` converts page bodies between storage format and markdown itself. Reason: there is no server-side option, and converting locally keeps the output small for agents.
