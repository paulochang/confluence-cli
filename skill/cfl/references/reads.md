# Read details

Details that SKILL.md leaves out to stay short.

- `cfl space list --type global|personal` filters by space type; `--json` prints one compact line.
- `cfl page view` names the macros the converter cannot show in a `warning: page ID: N macros not rendered: ...` line on stderr. Hybrid and raw show them exactly.
- `cfl page children --depth 2..10` also lists deeper levels; a depth outside 1-10 is a usage error.
- `cfl page ancestors PAGE`: titles take one extra request. If it fails, the titles are empty and a `warning:` says so.
- `cfl comment list`: a mention reads `@user:<accountId>` in the body.
- `cfl attachment download`: a file whose size differs from the announced one is not kept.
- `cfl api post|put|delete`: the answer body is printed; an empty answer prints `{"method":..,"path":..,"ok":true}`.
