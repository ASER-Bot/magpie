#!/usr/bin/env bash
# Run from the checkout root. OUT must be a dedicated directory outside the checkout.
set -euo pipefail
: "${OUT:?set OUT to an absolute scratch directory}"
mkdir -p "$OUT"
image=golang:1.26.12
case "$1" in
  build|helper)
    # Prepopulate ~/go/pkg/mod first. No network is available during compilation.
    base=(--rm --network none --cpus=4 --memory=7g -e GOMAXPROCS=4 -e GOMEMLIMIT=4900MiB -v "$PWD:/src:ro" -w /src -v "$HOME/go/pkg/mod:/go/pkg/mod:ro" -v magpie-test-cache:/root/.cache/go-build -v "$OUT:/out")
    if [[ "$1" == helper ]]; then
      docker run "${base[@]}" -e CGO_ENABLED=0 "$image" go build -tags nogui,grpcnotrace -trimpath -ldflags '-s -w' -o /out/magpie .
      exit
    fi
    shift
    docker run "${base[@]}" "$image" go test -overlay=downstream/stress/overlay.json -tags nogui -race -c -o /out/ "$@"
    ;;
  regression)
    shift
    for pkg; do
      args=()
      if [[ "$pkg" == gateway ]]; then
        args=(-test.run 'TestClaude|TestCompactedConversation|TestAnotherConversation|TestTurnSentAgain|TestHungRSS')
      fi
      docker run --rm --init --network none --cpus=2 --memory=2g -e GOMAXPROCS=2 -e GOMEMLIMIT=1300MiB \
        -v "$PWD:/src:ro" -w "/src/internal/$pkg" -v "$OUT:/out:ro" "$image" "/out/$pkg.test" -test.v -test.timeout=25m "${args[@]}"
    done
    ;;
  A|B|C|D|Park|Slow)
    [[ "$2" == 2 || "$2" == 3 ]] || exit 2
    docker run --rm --init --network none --cpus=2 --memory=2g --memory-swap=2g --user 65532:65532 \
      -e HOME=/tmp -e GOMAXPROCS=2 -e GOMEMLIMIT=1300MiB -e MAGPIE_STRESS="$1" -e STRESS_LIMIT="$2" \
      -v "$PWD/downstream/stress:/fixture:ro" -v "$OUT:/out:ro" -w /tmp "$image" python3 /fixture/monitor.py
    ;;
  *) exit 2 ;;
esac
