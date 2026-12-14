# cfl

A Confluence Cloud command-line client, written for agents first and humans second. Plain text (TSV) output by default, `--json` on data commands, full `--help` at every level, exit codes 0 (ok), 1 (failure), 2 (usage error).

## Status

Every command below is built. The commands are `cfl page find [WORDS...]` and `cfl page recent` (CQL search: `--space`, `--title`, `--label`, `--cql`, `--mine`; columns id, space, title, updated), `cfl page view PAGE...` (id, URL or `KEY:Title`; markdown, stripped (storage without editor ids, for edits) or raw storage body; `--body-only` prints just the body for editing), `cfl page children PAGE` and `cfl page ancestors PAGE` (the page tree), `cfl comment list PAGE`, `cfl attachment list PAGE`, `cfl attachment download (ID... | --page PAGE)` (saves files, planned first, `--dry-run`) and `cfl label list PAGE`, `cfl page create` (markdown by default; `--format raw` for macros, layouts, colours, mentions and page links) and `cfl page update` (raw by default; edit with `page view --format stripped --body-only`, which is exact; a dry run unless `--apply`), `cfl page move PAGE (--parent|--before|--after PAGE)` (within a space; a folder can be the parent; a page already there is nothing to do) and `cfl page delete PAGE...` (trash only; children move up), both a dry run unless `--apply`, `cfl comment add PAGE (--body|--file)` (a footer comment; markdown by default), `cfl label add PAGE LABEL...` and `cfl label remove PAGE LABEL...` (names lowercased and checked; present or absent labels are nothing to do), `cfl attachment upload PAGE FILE` (a new file, or with `--replace` a new version; identical content is nothing to do; `--message`, `--minor`), all a dry run unless `--apply`, `cfl api get|post|put|delete PATH` (raw passthrough to any `/wiki/` REST path; writes are sent unless `--dry-run`) and `cfl api search WORDS...` / `cfl api describe METHOD PATH` (offline endpoint lookup), `cfl space list` (read-only: key, id, name, type, homepage; `--type`, `--limit`, `--json`), `cfl login --url URL --email EMAIL --token-stdin` and `cfl check [--json]` (credentials, below), `cfl version` and `cfl --version`. Not built yet: the macOS setup app and installer ([docs/plan.md](docs/plan.md), commit 10). The architecture decisions are in [docs/ADR.md](docs/ADR.md). The agent skill in `skill/cfl` covers every command above (`SKILL.md`, with details in `references/`).

## Configuration

Log in once (macOS): the token is read from stdin only and goes to the keychain; URL and email go to `~/.config/cfl/config.json` (mode 0600, no secret; `CFL_CONFIG` overrides the path). The credentials are verified first, and nothing is saved if they fail.

    printf %s "$TOKEN" | cfl login --url https://example.atlassian.net --email me@example.com --token-stdin
    cfl check            # site, route (site or gateway), user, where email and token came from
    cfl check --json     # one line: site,route,apiUrl,user,accountId,email,emailSource,tokenSource

A saved login always wins. Only without one are `CONFLUENCE_URL` (the site; a trailing `/wiki` is accepted), `CONFLUENCE_EMAIL` and `CONFLUENCE_TOKEN` (an Atlassian API token) used; the environment never overrides a login, and `JIRA_*` is never read. Errors name the source (`token from keychain (cfl login)` or `token from CONFLUENCE_TOKEN (no keychain login)`), never the value. `cfl check --url URL --email EMAIL --token-stdin` tests candidate credentials without saving them. Scoped API tokens work: when the site refuses the token, the Atlassian gateway is found and used automatically (`route: gateway`). Credentials are never taken from arguments or a dotenv file.

Behind a corporate TLS proxy, every command that connects takes `--ca-file FILE` (extra CA certificates, PEM, added to the system ones) or, as a last resort, `--insecure` (skips certificate verification and prints a warning). They apply to the site, the gateway and the attachment media host. They are flags only: not read from the environment and not saved by `cfl login`.

    cfl check --ca-file ~/proxy-ca.pem

    cfl space list --limit 5

## Install

### For colleagues (macOS)

You need the installer, `cfl-VERSION.dmg`, from whoever maintains the tool. Open it and run the `.pkg` inside. It installs three things: the `cfl` command, an app called Confluence Setup in Applications, and the Claude Code plugin files. Confluence Setup needs macOS 15 or later.

Confluence Setup opens when the installation finishes (or open it from Applications). It asks for three things.

- The address of your Confluence Cloud site, starting with `https://` (for example `https://your-site.atlassian.net`).
- Your Atlassian email.
- An Atlassian API token. An API token is a long password made for programs. You create it on Atlassian's account page (Create API token), and the app links to it. A classic token works. A token with scopes works too: `cfl` finds the way to Confluence itself, and the check shows `route: gateway`. `cfl` has only this one token.

Confluence Setup checks the login before it saves it and keeps the token in your macOS keychain (macOS's built-in password store). It also has a Claude Code section where you can install or update the `cfl` plugin. Start a new Claude Code session afterwards. Then open Terminal (Applications > Utilities > Terminal) and try `cfl space list --limit 5`, or `cfl check` to see which site and account your login uses.

If your company's network re-signs HTTPS traffic and `cfl` says the certificate is not trusted, add `--ca-file FILE` to the command (see above).

Never paste a token into a chat. Confluence Setup is the place for it.

### For developers

    go build -o cfl .

Put the binary on your PATH. (`go install .` would name the binary after the module, `confluence-cli`, so build with `-o cfl`.)

    cfl --version

Install `cfl` for daily use only from the `.pkg`: a copy in `~/go/bin` usually comes first on `PATH` and hides the installed one. Try unreleased code with `go run .` and remove a stale `~/go/bin/cfl`.

To build the installer: `scripts/package-macos.sh` reads `VERSION` and writes `cfl-VERSION.dmg`, `.plugin` and `cfl-skill-VERSION.zip` to `dist/` (needs Go and Xcode's `swiftc`). It signs and notarizes only when the environment says so (`TEAM_ID`, `APP_IDENTITY`, `INSTALLER_IDENTITY`, `NOTARY_PROFILE`); `UNSIGNED=1` ignores every identity in the keychain and builds a test package. `scripts/release.sh` checks the tree, tags and runs it. `macos/AppIcon.svg` is the icon source; `scripts/make-icon.sh` regenerates `macos/AppIcon.icns` (commit both).

## Tests

    gofmt -l . && go vet ./... && go test ./...

The tests are the cli-contract-tests suite: they keep the code, `--help`, the skill, this README and the changelog in agreement, check strict parsing and output size, and use no network.

## Why a CLI

The Atlassian MCP connector can read Confluence. A CLI is cheaper in tokens for an agent (only the output you ask for, no tool schemas in the context), scriptable from a shell, and keeps its own keychain login like the sibling `jira` tool.
