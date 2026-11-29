#!/usr/bin/env bash
# Count guest cycles for one epoch of headers in the RISC Zero executor, for
# the reduced run and for the full header step. Nothing is proved. See
# README.md for the inputs.
set -euo pipefail

if [[ $# != 6 ]]; then
    echo "usage: cycles.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF R0VM OUT_DIR" >&2
    exit 2
fi
zkvm=$(realpath "$1")
tinygo=$(realpath "$2")
platform=$(realpath "$3")
kernel=$(realpath "$4")
r0vm=$(realpath "$5")
mkdir -p "$6"
out=$(realpath "$6")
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
go test .
go vet . ./host ./chain

guests=()
steps=()
for opt in z 2; do
    for name in epoch step; do
        dir=guest
        [[ $name == step ]] && dir=stepguest
        "$tinygo" build -target=zkvm-platform -scheduler=none -no-debug \
            -opt="$opt" -ldflags="-extldflags=$platform" \
            -o "$out/$name-opt$opt.elf" "./$dir"
        (cd "$zkvm" && go run ./convert_to_r0bf.go \
            "$out/$name-opt$opt.elf" "$kernel" "$out/$name-opt$opt.bin" >/dev/null)
    done
    guests+=("opt-$opt=$out/epoch-opt$opt.bin")
    steps+=("opt-$opt=$out/step-opt$opt.bin")
done
go run ./host -r0vm "$r0vm" -go-zkvm "$pin" \
    -tinygo "$("$tinygo" version)" -out "$out/cycles.json" "${guests[@]}"
go run ./host -step -r0vm "$r0vm" -go-zkvm "$pin" \
    -tinygo "$("$tinygo" version)" -out "$out/step-cycles.json" "${steps[@]}"
