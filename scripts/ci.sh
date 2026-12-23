#!/usr/bin/env bash
# The project's checks, in one place. GitHub Actions runs lint, test and
# bench on each pull request; run them all on your machine before you open
# one: macOS is your Mac, Linux runs in Docker.
#
#   scripts/ci.sh            everything: lint test bench linux
#   scripts/ci.sh lint test  only those steps
#
# The bench step times this machine against the 50 ms p95 budget, which was
# set on a GitHub runner (docs/spike.md): locally it's a hint, and the GitHub
# run is the gate. Nothing here touches the real HOME.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"

# The pack round trip needs station with raw hook input (ADR 0021). The
# pinned one is installed in a temp folder, never over yours.
ATLANA_REF=v0.1.21
GO_IMAGE=golang:1.27

step() { printf '\n== %s\n' "$*"; }

run_lint() {
	step gofmt
	local unformatted
	unformatted=$(gofmt -l .)
	if [ -n "$unformatted" ]; then
		echo "Unformatted files:"; echo "$unformatted"; return 1
	fi
	step go vet
	go vet ./...
}

run_test() {
	step "station $ATLANA_REF"
	local bin
	bin=$(mktemp -d)
	GOBIN="$bin" go install "github.com/atlana-ai-hq/atlana-station/cmd/station@$ATLANA_REF"
	step "go test -race ($(go env GOOS))"
	ATLANA_BIN="$bin/station" BASALTO_REQUIRE_ATLANA=1 go test -race -cover ./...
	rm -rf "$bin"
}

run_bench() {
	step "hook latency (p95 <= 50 ms)"
	scripts/bench-record.sh 200
}

run_linux() {
	step "test on Linux ($GO_IMAGE in Docker)"
	if ! docker info >/dev/null 2>&1; then
		echo "Docker isn't running: start it, or leave out the linux step." >&2
		return 1
	fi
	# The source is mounted read-only and copied, so the container never
	# writes to your checkout. The volumes keep Go's caches between runs. In a
	# git worktree .git is a file naming a path on this machine, which the
	# container doesn't have, so the copy gets an empty repository instead.
	docker run --rm --cpus=2 \
		-v "$repo":/src:ro -v atlana-gomod:/go/pkg/mod -v atlana-gocache:/root/.cache/go-build \
		"$GO_IMAGE" bash -c '
			set -e
			cp -a /src /w && cd /w
			if [ -f .git ]; then rm .git && git init -q; fi
			scripts/ci.sh test'
}

steps=("$@")
[ ${#steps[@]} -gt 0 ] || steps=(lint test bench linux)
for s in "${steps[@]}"; do
	case $s in
	lint | test | bench | linux) "run_$s" ;;
	*) echo "unknown step $s: use lint, test, bench or linux" >&2; exit 2 ;;
	esac
done
printf '\nci: passed: %s\n' "${steps[*]}"
