#!/bin/sh
# Prints a version's section of CHANGELOG.md and how to install it.
#
#   scripts/release-notes.sh 0.3.1
set -eu
version=${1:?usage: scripts/release-notes.sh <version without v>}
cd "$(dirname "$0")/.."
notes=$(awk -v v="$version" 'index($0, "## [" v "]") == 1 {on=1; next} /^## \[/ {on=0} on' CHANGELOG.md)
if [ -z "$notes" ]; then
	echo "CHANGELOG.md has no section ## [$version]" >&2
	exit 1
fi
cat <<NOTES
$notes

## Install

\`\`\`sh
go install github.com/atlana-ai-hq/atlana-basalto/cmd/basalto@v$version
\`\`\`

On Linux you can also download the archive for your system and check it with \`checksums.txt\`. The macOS programs aren't signed by Apple yet, so macOS blocks them when a browser downloads them: use Go there. Then restart agents that are open.
NOTES
