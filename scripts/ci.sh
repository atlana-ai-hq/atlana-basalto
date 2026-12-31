#!/usr/bin/env bash
# The project's checks, in one place. GitHub Actions runs lint, test, compat,
# release and bench on each pull request; run them all on your machine before you open
# one: macOS is your Mac, Linux runs in Docker.
#
#   scripts/ci.sh            everything: lint test compat release bench linux
#   scripts/ci.sh lint test  only those steps
#
# The bench step times this machine against the 50 ms p95 budget, which was
# set on a GitHub runner (docs/spike.md): locally it's a hint, and the GitHub
# run is the gate. Nothing here touches the real HOME.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"

# The pack is tested with the current Station and with the oldest one it
# supports. They are installed in a temp folder, never over yours.
STATION_REF=v0.1.29
STATION_MIN_REF=v0.1.21
# Station's check that the released products work together, at a fixed commit.
# https://github.com/atlana-ai-hq/atlana-station/blob/develop/docs/compatibility.md
COMPAT_REF=5511296c3f7986a20f62df112caf7f1ee53ae428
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
	step "station $STATION_REF and $STATION_MIN_REF"
	local bin ref
	bin=$(mktemp -d)
	for ref in "$STATION_REF" "$STATION_MIN_REF"; do
		GOBIN="$bin/$ref" go install "github.com/atlana-ai-hq/atlana-station/cmd/station@$ref"
	done
	step "go test -race ($(go env GOOS)), station $STATION_REF"
	ATLANA_BIN="$bin/$STATION_REF/station" BASALTO_REQUIRE_ATLANA=1 go test -race -cover ./...
	step "the pack with station $STATION_MIN_REF"
	ATLANA_BIN="$bin/$STATION_MIN_REF/station" BASALTO_REQUIRE_ATLANA=1 go test -count=1 ./internal/pack
	rm -rf "$bin"
}

run_compat() {
	step "this basalto with the current Station and Moons"
	local bin
	bin=$(mktemp -d)
	go build -o "$bin/basalto" ./cmd/basalto
	go run "github.com/atlana-ai-hq/atlana-station/compat@$COMPAT_REF" --set current --basalto "$bin/basalto" --pack pack/basalto-memory
	rm -rf "$bin"
}

# Builds the release files without publishing, and checks what is in them.
run_release() {
	step "release files"
	local dir files f name got
	dir=$(mktemp -d)
	scripts/release.sh 9.8.7 "$dir/dist"
	files=$(cd "$dir/dist" && ls)
	if [ "$(wc -l <<<"$files" | tr -d ' ')" != 9 ]; then
		echo "want 8 archives and checksums.txt, got:"; echo "$files"; return 1
	fi
	(cd "$dir/dist" && if command -v sha256sum >/dev/null; then sha256sum -c checksums.txt; else shasum -a 256 -c checksums.txt; fi) >/dev/null
	# Nothing but these three files: no logs, databases or test corpora.
	for f in "$dir"/dist/basalto_{darwin,linux}_{amd64,arm64}.tar.gz; do
		name=$(basename "$f" .tar.gz)
		got=$(tar tzf "$f" | grep -v '/$' | LC_ALL=C sort | tr '\n' ' ')
		if [ "$got" != "$name/LICENSE $name/README.md $name/basalto " ]; then
			echo "$name.tar.gz has: $got"; return 1
		fi
	done
	step "this system's program records and recalls"
	name=basalto_$(go env GOOS)_$(go env GOARCH)
	tar xzf "$dir/dist/$name.tar.gz" -C "$dir"
	[ "$("$dir/$name/basalto" version)" = "basalto 9.8.7" ]
	export BASALTO_DB="$dir/basalto.db"
	"$dir/$name/basalto" record decision --session s "Paint the widget teal"
	"$dir/$name/basalto" recall "widget" | grep -q "teal"
	"$dir/$name/basalto" doctor
	unset BASALTO_DB
	rm -rf "$dir"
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
			scripts/ci.sh test compat release'
}

steps=("$@")
[ ${#steps[@]} -gt 0 ] || steps=(lint test compat release bench linux)
for s in "${steps[@]}"; do
	case $s in
	lint | test | compat | release | bench | linux) "run_$s" ;;
	*) echo "unknown step $s: use lint, test, compat, release, bench or linux" >&2; exit 2 ;;
	esac
done
printf '\nci: passed: %s\n' "${steps[*]}"
