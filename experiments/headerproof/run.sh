#!/usr/bin/env bash
# Prove the 16-header interval as a succinct receipt through go-zkvm's host
# library, then verify the receipt in a fresh process. See README.md for the
# inputs. DEVICE names what the host library proves on: cpu, cuda or metal.
set -euo pipefail

if [[ $# != 8 ]]; then
    echo "usage: run.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF HOST_LIBRARY RISC0 DEVICE OUT_DIR" >&2
    exit 2
fi
zkvm=$(realpath "$1")
tinygo=$(realpath "$2")
platform=$(realpath "$3")
kernel=$(realpath "$4")
hostlib=$(realpath "$5")
risc0=$(realpath "$6")
device=$7
mkdir -p "$8"
out=$(realpath "$8")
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
if [[ $(uname -s) == Darwin ]]; then
    machine=$(sysctl -n machdep.cpu.brand_string)
else
    machine=$(sed -n '/^model name/{s/^[^:]*: //p;q;}' /proc/cpuinfo)
fi
if [[ -n $(git -C "$risc0" status --porcelain --untracked-files=no) ]]; then
    echo "the RISC Zero checkout has uncommitted changes" >&2
    exit 1
fi
risc0_rev=$(git -C "$risc0" rev-parse HEAD)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export GOWORK="$work/go.work"
go work init "$src" "$zkvm"
cd "$src"
go test ./...
go vet ./...
"$tinygo" build -target=zkvm-platform -scheduler=none -no-debug -opt=z \
    -ldflags="-extldflags=$platform" -o "$out/header.elf" ./guest
CGO_ENABLED=1 go build -o "$out/headerproof" ./host
(cd "$zkvm" && go run ./convert_to_r0bf.go \
    "$out/header.elf" "$kernel" "$out/header.bin" >/dev/null)
export RISC0_DEV_MODE=0 RISC0_PROVER=local RISC0_EXECUTOR=local
"$out/headerproof" -out "$out/measurement.json" -device "$device" \
    -machine "$machine" -os "$(uname -srm)" -go-zkvm "$pin" \
    -risc0 "$risc0_rev" -tinygo "$("$tinygo" version)" \
    "$hostlib" "$out/header.bin" "$src/testdata/headers-32245-32271.hex" \
    "$out/header.receipt" | tee "$out/header.log"
image=$(sed -n 's/^image=\([[:xdigit:]]\{64\}\) .*/\1/p' "$out/header.log")
"$out/headerproof" verify "$hostlib" "$image" "$out/header.receipt"
