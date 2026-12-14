#!/usr/bin/env bash
# Package the tool: the binary plus the WHOLE skill folder (SKILL.md and
# references/), as a folder and a zip under dist/.
#
#   scripts/package.sh [VERSION]
#
# The version comes from the VERSION file at the repository root. An argument
# or $VERSION overrides it, for test builds only (use scripts/release.sh for a
# release). There is no default version: a missing or empty VERSION file
# without an override is an error. A made-up fallback would install as a
# downgrade that a plugin update ignores.
#
set -euo pipefail

cd "$(dirname "$0")/.."

NAME=cfl
SKILL_DIR=skill/cfl
BUILD=(go build -trimpath)

VERSION="${1:-${VERSION:-}}"
if [[ -z "$VERSION" ]]; then
	[[ -f VERSION ]] || { echo "error: no VERSION file and no version argument" >&2; exit 2; }
	VERSION="$(tr -d '[:space:]' <VERSION)"
fi
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "error: version must be X.Y.Z, got '$VERSION'" >&2; exit 2; }
[[ -f "$SKILL_DIR/SKILL.md" ]] || { echo "error: $SKILL_DIR/SKILL.md not found" >&2; exit 2; }

out="dist/$NAME-$VERSION"
rm -rf "$out"
mkdir -p "$out"

"${BUILD[@]}" -o "$out/$NAME" .

# Copy the whole skill folder, not SKILL.md alone: SKILL.md links references/.
mkdir -p "$out/skill"
cp -R "$SKILL_DIR" "$out/skill/"
diff -r "$SKILL_DIR" "$out/skill/$(basename "$SKILL_DIR")" >/dev/null ||
	{ echo "error: the packaged skill differs from $SKILL_DIR" >&2; exit 1; }

# Every references/...md link in the packaged SKILL.md must resolve in the copy.
packaged="$out/skill/$(basename "$SKILL_DIR")"
while IFS= read -r link; do
	[[ -f "$packaged/$link" ]] || { echo "error: SKILL.md links $link, which is not in the package" >&2; exit 1; }
done < <(grep -oE 'references/[A-Za-z0-9_.-]+\.md' "$packaged/SKILL.md" | sort -u)

(cd dist && zip -qr "$NAME-$VERSION.zip" "$NAME-$VERSION")
echo "packaged dist/$NAME-$VERSION.zip"
