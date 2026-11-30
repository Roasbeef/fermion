#!/usr/bin/env bash
# Prove filter A with the sort hint for the three sample blocks. It builds
# the guest, which has to have the pinned image ID, and then verifies each
# receipt in a fresh process. The ID is for a build on macOS arm64. Another
# host can give another ID. To prove on a Linux GPU host, copy filter.bin
# from a Mac and run filter-prove there. DEVICE names what HOST_LIBRARY proves on.
# BLOCK_DIR holds the files that judge -dump writes. See README.md.
set -euo pipefail

if [[ $# != 8 ]]; then
    echo "usage: prove.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF HOST_LIBRARY BLOCK_DIR DEVICE OUT_DIR" >&2
    exit 2
fi
zkvm=$(realpath "$1")
tinygo=$(realpath "$2")
platform=$(realpath "$3")
kernel=$(realpath "$4")
hostlib=$(realpath "$5")
blocks=$(realpath "$6")
device=$7
mkdir -p "$8"
out=$(realpath "$8")
src=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
image=802ac98b1689fe76506dba611f6e89b8a0afad38eacbc3acc5245e081e69dd7b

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
go test . ./directsha
go vet . ./directsha ./prove

"$tinygo" build -target=zkvm-platform -scheduler=none -no-debug -opt=2 \
    -ldflags="-extldflags=$platform" -o "$work/filter.elf" ./guest
(cd "$zkvm" && go run ./convert_to_r0bf.go \
    "$work/filter.elf" "$kernel" "$out/filter.bin" >/dev/null)
CGO_ENABLED=1 go build -o "$out/filter-prove" ./prove

export RISC0_DEV_MODE=0 RISC0_PROVER=local RISC0_EXECUTOR=local
"$out/filter-prove" -lib "$hostlib" -guest "$out/filter.bin" -label direct \
    -image "$image" -blocks "$blocks" -device "$device" -out "$out"
"$out/filter-prove" -lib "$hostlib" -image "$image" -blocks "$blocks" \
    -verify "$out"
