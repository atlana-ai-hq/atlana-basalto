#!/usr/bin/env bash
# The related-words test (US-15, see eval/README.md). It spends real usage.
#
#   eval/related/run.sh check    12 known questions on Codex, before anything else
#   eval/related/run.sh write    a model writes two new histories and their questions
#   eval/related/run.sh first    four new questions, one of each kind
#   eval/related/run.sh all      the rest; also goes on after a stop
#   eval/related/run.sh report   join the results (no model)
#
# BASALTO is the program under test and BEFORE is v0.5.0. Claude and Codex run
# side by side; each asks one question at a time. Caps: $1 per history for the
# writer, $1.50 per history for Claude; 1 million input tokens per history for
# the check on Codex, and 6 million per new history.
set -euo pipefail
cd "$(dirname "$0")/../.."
DIR=${DIR:-eval/private/related}
HOOK_P95=${HOOK_P95:-0}
mkdir -p "$DIR/bin"
go build -o "$DIR/bin/basalto-eval" ./cmd/basalto-eval
EVAL="$DIR/bin/basalto-eval"

# both <command> <a> <b>: run it with a and with b at the same time.
both() {
	"$1" "$2" &
	local one=$!
	"$1" "$3" &
	local two=$! bad=0
	wait "$one" || bad=1
	wait "$two" || bad=1
	return $bad
}

check() {
	local ids=1-p01,1-s06,1-b03,1-p05,1-a01,1-a02,1-a03
	[ "$1" = 1 ] || ids=2-s01,2-s03,2-b01,2-a01,2-a02
	"$EVAL" run --corpus "eval/unseen/corpus-$1.jsonl" --questions "eval/unseen/questions-$1.yaml" --ids "$ids" \
		--providers codex:gpt-6-luna --memory-only --out "$DIR/check-$1.md" --basalto "$BASALTO" --max-input-tokens 1000000
}

write() {
	local about="a budget app for a small theatre company"
	[ "$1" = 3 ] || about="a tool that updates the sensors in greenhouses"
	"$EVAL" unseen --n "$1" --dir "$DIR" --max-cost 1 --about "$about"
}

# lane <provider>: both histories, one question at a time.
lane() {
	local n more model=claude:claude-haiku-5-5
	[ "$1" = claude ] || model=codex:gpt-6-luna
	for n in 3 4; do
		more=()
		[ -f "$DIR/$1-$n.json" ] && more+=(--resume)
		[ -n "${ONLY:-}" ] && { [ "$n" = 3 ] || continue; more+=(--ids "$ONLY"); }
		"$EVAL" run --corpus "$DIR/corpus-$n.jsonl" --questions "$DIR/questions-$n.yaml" --providers "$model" \
			--out "$DIR/$1-$n.md" --basalto "$BASALTO" --before "$BEFORE" --hook-p95 "$HOOK_P95" \
			--max-cost 1.5 --max-input-tokens 6000000 ${more[@]+"${more[@]}"} || return 1
	done
}

ask() {
	(cd "$DIR" && shasum -a 256 -c "$OLDPWD/eval/related/SHA256SUMS") # the questions are the ones that were announced
	"$BASALTO" version
	"$BEFORE" version
	both lane claude codex
}

case "${1:-}" in
check) both check 1 2 ;;
write) both write 3 4 ;;
first) ONLY=3-s01,3-b01,3-p01,3-a01 ask ;;
all) ask ;;
report) "$EVAL" report --merge "$DIR/claude-3.json,$DIR/claude-4.json,$DIR/codex-3.json,$DIR/codex-4.json" --results "$DIR/report.json" --out "$DIR/report.md" ;;
*) sed -n '2,15p' "$0"; exit 64 ;;
esac
