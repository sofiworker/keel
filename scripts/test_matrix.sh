#!/usr/bin/env sh
set -eu

CROSS_ONLY=0
SKIP_ADAPTERS=0
SKIP_CROSS=0
WITH_INTEGRATION=0
FAIL_ON_SKIP=0

for arg in "$@"; do
    case "$arg" in
        --cross-only) CROSS_ONLY=1 ;;
        --skip-adapters) SKIP_ADAPTERS=1 ;;
        --skip-cross) SKIP_CROSS=1 ;;
        --with-integration) WITH_INTEGRATION=1 ;;
        --fail-on-skip) FAIL_ON_SKIP=1 ;;
        -h|--help)
            echo "Usage: $0 [--cross-only] [--skip-adapters] [--skip-cross] [--with-integration] [--fail-on-skip]"
            exit 0
            ;;
        *)
            echo "Unknown flag: $arg" >&2
            exit 2
            ;;
    esac
done

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$REPO_ROOT"

if [ "$CROSS_ONLY" -eq 0 ]; then
    echo "==> root: go mod tidy -diff"
    go mod tidy -diff
    echo "==> root: go vet ./..."
    go vet ./...

    TMP_JSON="$(mktemp)"
    trap 'rm -f "$TMP_JSON"' EXIT

    TEST_ARGS="-json"
    if [ "$WITH_INTEGRATION" -eq 1 ]; then
        TEST_ARGS="-tags=integration -json"
    fi

    echo "==> root: go test $TEST_ARGS ./..."
    set +e
    # shellcheck disable=SC2086
    go test $TEST_ARGS ./... > "$TMP_JSON"
    TEST_EXIT=$?
    set -e

    if [ "$FAIL_ON_SKIP" -eq 1 ]; then
        go run ./scripts/checkskips -input "$TMP_JSON" -fail-on-skip
    else
        go run ./scripts/checkskips -input "$TMP_JSON"
    fi
    if [ "$TEST_EXIT" -ne 0 ]; then
        exit "$TEST_EXIT"
    fi

    if [ "$SKIP_ADAPTERS" -eq 0 ]; then
        for adapter in otel prometheus otlp otelprometheus; do
            echo "==> adapter ${adapter}: go mod tidy -diff, go vet, go test -race"
            (
                cd "otel/adapters/$adapter"
                go mod tidy -diff
                go vet ./...
                go test -race ./...
            )
        done
    fi
fi

if [ "$SKIP_CROSS" -eq 0 ]; then
    TARGETS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64 freebsd/amd64 freebsd/arm64 openbsd/amd64 openbsd/arm64 netbsd/amd64 netbsd/arm64 dragonfly/amd64"
    for target in $TARGETS; do
        goos="${target%/*}"
        goarch="${target#*/}"
        echo "==> cross-compile ${goos}/${goarch}: go vet + test compile (with -tags=integration)"
        GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go vet -tags=integration ./...
        GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go test -tags=integration -run='^$' -exec=true ./...
    done
fi

echo "Matrix checks completed successfully."
