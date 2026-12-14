#!/bin/sh
# Regenerate internal/apispec/index.json.gz from Atlassian's published OpenAPI
# specs (Confluence Cloud REST v2 and v1). Public, unauthenticated downloads
# from dac-static.atlassian.com only: no credentials are read or sent, and no
# Confluence site is contacted.
set -eu
cd "$(dirname "$0")/.."
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
base=https://dac-static.atlassian.com/cloud/confluence
curl -fsSL --proto '=https' --max-time 120 -o "$dir/v2.json" "$base/openapi-v2.v3.json"
curl -fsSL --proto '=https' --max-time 120 -o "$dir/v1.json" "$base/swagger.v3.json"
go run ./internal/apispec/gen -date "$(date -u +%Y-%m-%d)" -o internal/apispec/index.json.gz "$dir/v2.json" "$dir/v1.json"
