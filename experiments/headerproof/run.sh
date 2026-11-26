#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 6 ]]; then
    echo "usage: run.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF HOST_LIBRARY OUT_DIR" >&2
    exit 2
fi
zkvm=$(realpath "$1")
tinygo=$(realpath "$2")
platform=$(realpath "$3")
kernel=$(realpath "$4")
hostlib=$(realpath "$5")
mkdir -p "$6"
out=$(realpath "$6")
src=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

pin=8f399329df5fea25417d9f43f09d1818efd72469
if [[ $(git -C "$zkvm" rev-parse HEAD) != "$pin" ]] ||
   [[ -n $(git -C "$zkvm" status --porcelain --untracked-files=no) ]]; then
    echo "go-zkvm must be a clean checkout at $pin" >&2
    exit 1
fi
export GOTOOLCHAIN=local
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
go test ./...
go vet ./...
"$tinygo" build -target=zkvm-platform -scheduler=none -no-debug \
    -ldflags="-extldflags=$platform" -o "$out/header.elf" ./guest
go build -o "$out/headerproof" ./host
(cd "$zkvm" && go run ./convert_to_r0bf.go "$out/header.elf" "$kernel" "$out/header.bin")
export RISC0_DEV_MODE=0 RISC0_PROVER=local RISC0_EXECUTOR=local
"$out/headerproof" "$hostlib" "$out/header.bin" "$src/testdata/headers-32245-32271.hex" "$out/header.receipt" | tee "$out/header.log"
image=$(sed -n 's/^image=\([[:xdigit:]]\{64\}\) .*/\1/p' "$out/header.log")
"$out/headerproof" verify "$hostlib" "$image" "$out/header.receipt"
