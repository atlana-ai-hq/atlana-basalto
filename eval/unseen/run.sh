#!/usr/bin/env bash
# The unseen-questions test (US-14, see eval/README.md). It spends real usage.
#
#   eval/unseen/run.sh write    a model writes both histories and their questions
#   eval/unseen/run.sh first    four questions, one of each kind
#   eval/unseen/run.sh all      the rest; also goes on after a stop
#   eval/unseen/run.sh report   join the results (no model)
#
# BASALTO is the program under test. Claude and Codex run side by side; each
# asks one question at a time. Caps: $1 per history for the writer, $1.50 per
# history for Claude, 4 million input tokens per history for Codex.
set -euo pipefail
cd "$(dirname "$0")/../.."
DIR=${DIR:-eval/private/unseen}
BASALTO=${BASALTO:-basalto}
HOOK_P95=${HOOK_P95:-0}
mkdir -p "$DIR/bin"
go build -o "$DIR/bin/basalto-eval" ./cmd/basalto-eval
EVAL="$DIR/bin/basalto-eval"

write() {
	"$EVAL" unseen --n 1 --dir "$DIR" --max-cost 1 --about "an appointment service for a small group of veterinary clinics" &
	local one=$!
	"$EVAL" unseen --n 2 --dir "$DIR" --max-cost 1 --about "a command-line tool that prepares offline maps for hikers" &
	local two=$! bad=0
	wait "$one" || bad=1
	wait "$two" || bad=1
	return $bad
}

# lane <name> <provider:model>: both histories, one question at a time.
lane() {
	local n more
	for n in 1 2; do
		more=()
		[ -f "$DIR/$1-$n.json" ] && more+=(--resume)
		[ -n "${ONLY:-}" ] && { [ "$n" = 1 ] || continue; more+=(--ids "$ONLY"); }
		"$EVAL" run --corpus "$DIR/corpus-$n.jsonl" --questions "$DIR/questions-$n.yaml" --providers "$2" \
			--out "$DIR/$1-$n.md" --basalto "$BASALTO" --hook-p95 "$HOOK_P95" \
			--max-cost 1.5 --max-input-tokens 4000000 ${more[@]+"${more[@]}"} || return 1
	done
}

ask() {
	(cd "$DIR" && shasum -a 256 -c "$OLDPWD/eval/unseen/SHA256SUMS") # the questions are the ones that were announced
	"$BASALTO" version
	lane claude claude:claude-haiku-5-5 &
	local one=$!
	lane codex codex:gpt-6-luna &
	local two=$! bad=0
	wait "$one" || bad=1
	wait "$two" || bad=1
	return $bad
}

case "${1:-}" in
write) write ;;
first) ONLY=1-s01,1-b01,1-p01,1-a01 ask ;;
all) ask ;;
report) "$EVAL" report --merge "$DIR/claude-1.json,$DIR/claude-2.json,$DIR/codex-1.json,$DIR/codex-2.json" --results "$DIR/report.json" --out "$DIR/report.md" ;;
*) sed -n '2,13p' "$0"; exit 64 ;;
esac
