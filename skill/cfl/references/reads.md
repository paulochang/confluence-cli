# Read details

Details that SKILL.md leaves out to stay short.

- `cfl space list --type global|personal` filters by space type; `--json` prints one compact line.
- `cfl page view` names the macros the converter cannot show in a `warning: page ID: N macros not rendered: ...` line on stderr. `--format stripped` and raw show them exactly.
- `cfl page children --depth 2..10` also lists deeper levels; a depth outside 1-10 is a usage error.
- `cfl page ancestors PAGE`: titles take one extra request. If it fails, the titles are empty and a `warning:` says so.
- `cfl comment list`: a mention reads `@user:<accountId>` in the body.
- `cfl attachment download`: a file whose size differs from the announced one is not kept.
- `cfl api post|put|delete`: the answer body is printed; an empty answer prints `{"method":..,"path":..,"ok":true}`.
- `cfl attachment download`: ID is `att123` or `123`; `--name` is a case-insensitive glob on the title; this is the only command that writes local files. A missing `--dir`, an existing file (without `--force`), unsafe or duplicate names and an unknown id each fail the plan with nothing written. One failed file does not stop the others (exit 1). `--json` fields `id,title,size,pageId,path,dryRun,overwrite`.
