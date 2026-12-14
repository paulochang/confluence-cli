---
name: cfl
description: "This skill should be used when the user asks about the `cfl` Confluence Cloud CLI. Placeholder: only `cfl space list` and `cfl page view` read Confluence so far."
metadata:
  version: "0.1.0"
---

# cfl

`cfl` is a Confluence Cloud command-line client for agents. This skill is a placeholder until the skill step of docs/plan.md: only space listing and page viewing work yet.

## Commands

- `cfl space list` lists spaces sorted by key: columns `key id name type homepage`. `--type global|personal` filters, `--limit N` caps (default 25, 0 for all), `--json` prints one compact line.
- `cfl page view PAGE...` prints each page as header lines (`id title type space version updated url`), a blank line and the body as markdown (`--format storage` for the raw storage XML). PAGE is an id, a page URL on the configured site, or `KEY:Title`; a bare title is refused. `type` is `page` or `live`. Pages are separated by a line `---`. A body is cut at `--max-bytes` (default 32768, 0 for all): the cut says `more: --max-bytes 0`. Macros the converter cannot show are named in a `warning:` line. One failed page does not stop the others, and the exit code is 1.
- `cfl version` prints the version, the same as `cfl --version`.

Output is TSV with one header row. Status goes to stderr: `more: --limit 0` when the list was capped, `no results` when empty. Do not add `2>&1` or `2>/dev/null`.

Credentials: `CONFLUENCE_URL`, `CONFLUENCE_EMAIL`, `CONFLUENCE_TOKEN` (an Atlassian API token). Never put the token on a command line. An auth error names where the credential came from, never its value.

Every command takes `-h` anywhere. A mistyped command line exits 2 with one `error:` line that names the right `-h`.
