#!/usr/bin/env bash
# Count guest cycles for each filter and method in the RISC Zero executor.
# Nothing is proved. BLOCK_DIR holds small.block, median.block and
# large.block, which the judge command writes. See README.md.
set -euo pipefail

if [[ $# != 7 ]]; then
    echo "usage: cycles.sh GO_ZKVM TINYGO PLATFORM_ARCHIVE KERNEL_ELF R0VM BLOCK_DIR OUT_DIR" >&2
    exit 2
fi
zkvm=$(realpath "$1")
tinygo=$(realpath "$2")
platform=$(realpath "$3")
kernel=$(realpath "$4")
r0vm=$(realpath "$5")
blocks=$(realpath "$6")
mkdir -p "$7"
out=$(realpath "$7")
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
go test . ./directsha
go vet . ./directsha ./host

guests=()
for opt in z 2; do
    "$tinygo" build -target=zkvm-platform -scheduler=none -no-debug \
        -opt="$opt" -ldflags="-extldflags=$platform" \
        -o "$out/filter-opt$opt.elf" ./guest
    (cd "$zkvm" && go run ./convert_to_r0bf.go \
        "$out/filter-opt$opt.elf" "$kernel" "$out/filter-opt$opt.bin" >/dev/null)
    guests+=("opt-$opt=$out/filter-opt$opt.bin")
done
go run ./host -r0vm "$r0vm" -blocks "$blocks" -go-zkvm "$pin" \
    -tinygo "$("$tinygo" version)" -out "$out/cycles.json" "${guests[@]}"
