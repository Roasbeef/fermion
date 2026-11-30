#!/usr/bin/env bash
# Build what the full-chain and tree proofs need: the step guest, the join
# guest and the provechain command. See README.md for the inputs. The guests
# have to come out with the pinned image IDs, which provechain checks.
set -euo pipefail

if [[ $# != 5 ]]; then
    echo "usage: build-chain.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF OUT_DIR" >&2
    exit 2
fi
zkvm=$(realpath "$1")
tinygo=$(realpath "$2")
platform=$(realpath "$3")
kernel=$(realpath "$4")
mkdir -p "$5"
out=$(realpath "$5")
src=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

pin=b301a319944e48a6498f8f84ddf680a6f4b23a1f
if [[ $(git -C "$zkvm" rev-parse HEAD) != "$pin" ]] ||
   [[ -n $(git -C "$zkvm" status --porcelain --untracked-files=no) ]]; then
    echo "go-zkvm must be a clean checkout at $pin" >&2
    exit 1
fi
export GOTOOLCHAIN=local
unset GOROOT
if [[ $(go env GOVERSION) != go1.24.4 ]]; then
    echo "put Go 1.24.4 on PATH" >&2
    exit 1
fi
export GOROOT
GOROOT=$(go env GOROOT)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export GOWORK="$work/go.work"
go work init "$src" "$zkvm"
cd "$src"
go test . ./join
go vet . ./join ./provechain

for guest in step join; do
    "$tinygo" build -target=zkvm-platform -scheduler=none -no-debug -opt=z \
        -ldflags="-extldflags=$platform" -o "$work/$guest.elf" "./${guest}guest"
    (cd "$zkvm" && go run ./convert_to_r0bf.go \
        "$work/$guest.elf" "$kernel" "$out/$guest.bin" >/dev/null)
done
CGO_ENABLED=1 go build -o "$out/provechain" ./provechain
(cd "$out" && shasum -a 256 step.bin join.bin)
