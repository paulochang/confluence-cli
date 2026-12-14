# cfl

A Confluence Cloud command-line client, written for agents first and humans second. Plain text output by default (JSON output comes with the data commands), full `--help` at every level, exit codes 0 (ok), 1 (failure), 2 (usage error).

## Status

Scaffold. The only commands are `cfl version` and `cfl --version`. The Confluence commands are planned in [docs/plan.md](docs/plan.md); the architecture decisions are in [docs/ADR.md](docs/ADR.md). The agent skill in `skill/cfl` is a placeholder.

## Install

    go build -o cfl .

Put the binary on your PATH. (`go install .` would name the binary after the module, `confluence-cli`, so build with `-o cfl`.)

    cfl --version

## Tests

    gofmt -l . && go vet ./... && go test ./...

The tests are the cli-contract-tests suite: they keep the code, `--help`, the skill, this README and the changelog in agreement, check strict parsing and output size, and use no network.

## Why a CLI

The Atlassian MCP connector can read Confluence. A CLI is cheaper in tokens for an agent (only the output you ask for, no tool schemas in the context), scriptable from a shell, and keeps its own keychain login like the sibling `jira` tool.
