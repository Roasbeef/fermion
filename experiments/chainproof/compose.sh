#!/usr/bin/env bash
# Prove epochs 483 and 484 with the step guest, the second on top of the
# first's receipt, then verify the joined receipt in a fresh process. A
# control proof of epoch 484 runs in between. See README.md for the
# inputs. DEVICE names what the host library proves on, such as cpu or
# metal-hybrid.
set -euo pipefail

if [[ $# != 8 ]]; then
    echo "usage: compose.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF HOST_LIBRARY RISC0 DEVICE OUT_DIR" >&2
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
go test .
go vet . ./host ./compose

"$tinygo" build -target=zkvm-platform -scheduler=none -no-debug -opt=z \
    -ldflags="-extldflags=$platform" -o "$out/step.elf" ./stepguest
(cd "$zkvm" && go run ./convert_to_r0bf.go \
    "$out/step.elf" "$kernel" "$out/step.bin" >/dev/null)
CGO_ENABLED=1 go build -o "$out/compose" ./compose

export RISC0_DEV_MODE=0 RISC0_PROVER=local RISC0_EXECUTOR=local
"$out/compose" -lib "$hostlib" -guest "$out/step.bin" -out "$out" \
    -device "$device" -machine "$machine" -os "$(uname -srm)" \
    -go-zkvm "$pin" -risc0 "$risc0_rev" \
    -tinygo "$("$tinygo" version)"
image=$(sed -n 's/^  "ImageID": "\([[:xdigit:]]\{64\}\)",$/\1/p' "$out/compose.json")
"$out/compose" -verify -lib "$hostlib" -image "$image" \
    -receipt "$out/step-484.receipt"
