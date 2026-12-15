# cfl

`cfl` is a small program you run in the Terminal to work with your company's Confluence Cloud. A program like this is called a command-line tool, or CLI: you type a command, press Enter, and it prints the answer as text.

People can use it directly. Claude Code can use it too, through a skill called `cfl` that comes with the installer. The default output is kept short (plain tab-separated tables and `key: value` lines, with Confluence's editor markup left out) so it is quick to read and cheap for Claude to process. Add `--json` to a data command when a program needs exact values instead of a table. Exit codes are 0 (ok), 1 (failure) and 2 (usage error).

It talks to Confluence Cloud (REST API v2, and v1 where v2 has no endpoint). Confluence Server and Data Center are not supported.

## What you can do with it

A page can be named by its id, its URL or `KEY:Title` (the space key and the page title).

Find pages by words in them, or with CQL, which is Confluence's query language:

```
cfl page find release checklist --space DOCS
cfl page find --cql 'label = "runbook" AND lastmodified > now("-30d")'
cfl page recent --mine --limit 10
```

Read a page as markdown (the default), or see where it sits in the page tree:

```
cfl page view "DOCS:Release checklist"
cfl page children 12345 --depth 2
cfl page ancestors 12345
```

List the spaces you can see:

```
cfl space list --limit 5
```

Read a page's comments, labels and attachments, and download attachments (the download plans and checks everything first, and `--dry-run` shows the plan):

```
cfl comment list 12345
cfl label list 12345
cfl attachment list 12345
cfl attachment download --page 12345 --name '*.pdf' --dir ./files
```

Create a page from markdown, or edit one exactly. `--format stripped` gives the page's storage format (Confluence's XHTML) without the editor ids, so an edit changes only what you changed:

```
cfl page create --title "Meeting notes" --parent "DOCS:Team" --file notes.md --apply
cfl page view 12345 --format stripped --body-only > page.xml
cfl page update 12345 --format stripped --file page.xml --expected-version 7 --apply
```

Markdown covers headings, lists, tables, links, code and emphasis. Macros, layouts, colours, mentions and page links need `--format raw`.

Move or trash pages, add a comment, change labels and upload a file:

```
cfl page move 12345 --parent "DOCS:Archive" --apply
cfl page delete 12345 --apply
cfl comment add 12345 --body "Reviewed, looks good." --apply
cfl label add 12345 runbook ops --apply
cfl attachment upload 12345 report.pdf --replace --apply
```

The program works in two layers. The commands above are hand-written and print short output; use them when one exists. For anything else there is a generic layer: find an endpoint in the built-in index (`api search`, `api describe`), then call it (`api get`, or `api post`/`put`/`delete` for changes).

Read any other Confluence endpoint with `cfl api get`. The path starts with `/wiki/`. The body is printed as received and cut at 64 KB (`--max-bytes 0` prints all of it):

```
cfl api get /wiki/api/v2/pages/12345/versions
cfl api get "/wiki/rest/api/content/12345?expand=restrictions.read"
```

To find an endpoint, search the index of Atlassian's OpenAPI specs built into the program (no network needed), then look at its parameters:

```
cfl api search page restrictions
cfl api describe GET /wiki/api/v2/pages/12345/versions
```

`cfl api post PATH`, `cfl api put PATH` and `cfl api delete PATH` change data and are sent right away. Put `--dry-run` on them to see the request without sending anything; the body comes from `--body JSON`, `--body @file` or `--body -`. To let Claude Code read freely but ask before any write, allow only the read subcommands in `.claude/settings.json` and never `Bash(cfl api:*)`:

```
{ "permissions": { "allow": ["Bash(cfl api get:*)", "Bash(cfl api search:*)", "Bash(cfl api describe:*)"] } }
```

`cfl -h` lists every command, and `cfl <command> -h` (or `cfl help <command>`) lists the flags of one command.

## Safety

Reading is always safe. Commands that change something are `page create`, `page update`, `page move`, `page delete`, `comment add`, `label add`, `label remove` and `attachment upload`, all with `--apply`, plus `api post`, `api put`, `api delete` and `login`. Run them only when you mean to. The Claude skill follows the same rule: it asks before it writes.

`attachment download` changes nothing in Confluence. It writes files to disk atomically and never over an existing file without `--force`.

The write commands are dry runs by default. A dry run is a rehearsal: the tool reads what it needs, shows what it would do, and sends nothing. Nothing is written until you add `--apply`:

```
cfl page move 12345 --parent "DOCS:Archive"
cfl page move 12345 --parent "DOCS:Archive" --apply
```

The dry run prints `would ...` on stdout and `dry run: add --apply to write` on stderr. A write that would change nothing (the page is already there, the labels are already on it, the file is identical) prints `nothing to do: ...` and exits 0. Some guards hold even with `--apply`:

- `page update` refuses a page that changed since you read it when you give `--expected-version`, and warns when the edit drops macros or formatting.
- `page delete` only moves pages to the trash, never purges them. Their children move up to the parent.
- `page create` refuses a title that already exists in the space.
- `attachment upload` refuses a file name already on the page unless you add `--replace`.

## Getting started

### For colleagues (macOS)

Download `cfl-VERSION.dmg` from the repository's Releases page, or get it from whoever maintains the tool. Open it and run the `.pkg` inside. It installs three things: the `cfl` command, an app called Confluence Setup in Applications, and the Claude Code plugin files.

Confluence Setup needs macOS 15 or later. It opens when the installation finishes (or open it from Applications). It asks for three things.

- The address of your Confluence Cloud site, starting with `https://` (for example `https://your-site.atlassian.net`).
- Your Atlassian email.
- An Atlassian API token. An API token is a long password made for programs. You create it on Atlassian's account page (Create API token), and the app links to it. A classic token works. A token with scopes works too: `cfl` finds the way to Confluence itself, and the check shows `route: gateway`.

Confluence Setup checks the login before it saves it and keeps the token in your macOS keychain (macOS's built-in password store). It also has a Claude Code section where you can install or update the `cfl` plugin. Start a new Claude Code session afterwards. Then open Terminal (Applications > Utilities > Terminal) and try `cfl space list --limit 5`, or `cfl check` to see which site and account your login uses and where the email and token come from.

If your company's network re-signs HTTPS traffic and `cfl` says the certificate is not trusted, add `--ca-file FILE` (your proxy's CA certificates, in PEM) to the command. As a last resort, `--insecure` skips certificate checks and prints a warning. Both are flags only: they are never read from the environment or saved by the login.

Never paste a token into a chat. Confluence Setup is the place for it.

### Logging in from the Terminal

Confluence Setup runs these commands for you. To do it by hand, read the token from stdin (never as an argument):

```
printf %s "$TOKEN" | cfl login --url https://your-site.atlassian.net --email you@example.com --token-stdin
cfl check
```

The login is checked first, and nothing is saved if it fails. The token goes to the keychain, and the site and email to `~/.config/cfl/config.json` (`CFL_CONFIG` overrides the path). `cfl check --url URL --email EMAIL --token-stdin` tests other details without saving them.

A saved login always wins. Only without one does `cfl` read `CONFLUENCE_URL`, `CONFLUENCE_EMAIL` and `CONFLUENCE_TOKEN`. It never reads a `.env` file, and errors name where the token came from, never its value.

### For developers

You need Go (the version in `go.mod`). From the repository root:

```
go build -o cfl .          # compile (go install would name the binary confluence-cli)
go vet ./... && gofmt -l . # lint; gofmt should print nothing
go test ./...              # all tests, fully offline
go run . space list        # try your change without installing it
```

Install `cfl` for daily use only from the `.pkg` (see above), not with `go install`: a copy in `~/go/bin` usually comes first on `PATH` and hides the installed one.

The tests never contact a real Confluence. They use local fake servers, and any new test should do the same. The contract tests also keep the code, `-h`, the skill, this README and the changelog in agreement, and check strict parsing and output size.

Building the installer needs Xcode's `swiftc`. Running `scripts/package-macos.sh` (it reads the version from the `VERSION` file) produces `cfl-VERSION.pkg`, `cfl-VERSION.dmg`, `cfl-VERSION.plugin` and `cfl-skill-VERSION.zip` in `dist/`. It signs and notarizes only when the environment says so (`TEAM_ID`, `APP_IDENTITY`, `INSTALLER_IDENTITY`, `NOTARY_PROFILE`), and `UNSIGNED=1` builds an unsigned test package. IDs and names are environment settings with neutral defaults: `PKG_ID` (default `io.github.paulochang.cfl`), `PLUGIN_MARKETPLACE` (default `cfl-marketplace`; the plugin id is `cfl@` plus it) and `PLUGIN_OWNER` (default `cfl`). Claude Code picks up a changed skill only when the version number is higher, so raise `VERSION` (and add an entry to `CHANGELOG.md`) whenever a file under `skill/cfl/` changes. After the release commit is on `main`, `scripts/release.sh` checks the tree, tags the release, builds the installer and prints the `gh release create` command that publishes it.

`macos/AppIcon.svg` is the icon source. `scripts/make-icon.sh` regenerates `macos/AppIcon.icns` (commit both).

## How the code is laid out

- The repository root (`package main`) has the commands and everything printed to the screen, one file per command group.
- `internal/client` is the only code that makes HTTP requests. It finds the Atlassian gateway for scoped tokens and never follows redirects, except for one credential-free download from the attachment media host.
- `internal/convert` converts between Confluence storage format and markdown, and produces the stripped format.
- `internal/apispec` holds the embedded index of Atlassian's OpenAPI specs behind `api search` and `api describe`.
- `internal/config` loads settings from the config file and environment variables, and stores the token in the macOS keychain.
- `macos` has the Confluence Setup app (a single SwiftUI file), its icon and the installer's `postinstall` script.
- `skill/cfl` is the source of the Claude skill: `SKILL.md` plus `references/` with the detail it loads on demand.
- `scripts` has the packaging script (`package-macos.sh`), the release script (`release.sh`), the icon build (`make-icon.sh`) and the API index refresh (`update-apispec.sh`).

`docs/ADR.md` records the design decisions, `docs/plan.md` the plan and commit order, and `docs/confluence-probe-2026-12-14.md` what the live API probes found.

## Why a CLI

The Atlassian MCP connector can read Confluence. A CLI is cheaper in tokens for an agent (only the output you ask for, no tool schemas in the context), scriptable from a shell, and keeps its own keychain login like the sibling `jira` tool.
