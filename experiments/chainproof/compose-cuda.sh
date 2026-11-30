#!/usr/bin/env bash
# Prove and join epochs 483 and 484 on an NVIDIA GPU, with a step guest that
# compose.sh already built and proved elsewhere. Build the host library
# first. See RUNPOD.md for the steps and inputs.
set -euo pipefail

if [[ $# != 5 ]]; then
    echo "usage: compose-cuda.sh GO_ZKVM RISC0 STEP_BIN LOCAL_COMPOSE_JSON OUT_DIR" >&2
    exit 2
fi
zkvm=$(realpath "$1")
risc0=$(realpath "$2")
guest=$(realpath "$3")
reference=$(realpath "$4")
mkdir -p "$5"
out=$(realpath "$5")
src=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

fail() {
    echo "$*" >&2
    exit 1
}

# The go-zkvm checkout is the pin plus exactly the patch beside this script.
pin=b301a319944e48a6498f8f84ddf680a6f4b23a1f
risc0_pin=2da8bf6dff33cbb6e148d5f3b9b639929a582d7c
[[ $(git -C "$zkvm" rev-parse HEAD) == "$pin" ]] ||
    fail "go-zkvm must be at $pin"
# Another diff algorithm gives the same change another patch ID.
applied=$(git -C "$zkvm" diff HEAD --no-color --no-ext-diff --full-index \
    --diff-algorithm=myers | git -C "$zkvm" patch-id --stable | cut -d' ' -f1)
expected=$(git -C "$zkvm" patch-id --stable <"$src/go-zkvm-cuda.patch" |
    cut -d' ' -f1)
if [[ -z $expected || $applied != "$expected" ]]; then
    fail "go-zkvm must carry go-zkvm-cuda.patch and no other change"
fi
[[ $(git -C "$risc0" rev-parse HEAD) == "$risc0_pin" ]] ||
    fail "RISC Zero must be at $risc0_pin"
[[ -z $(git -C "$risc0" status --porcelain --untracked-files=no) ]] ||
    fail "the RISC Zero checkout has uncommitted changes"
[[ $(realpath "$zkvm/../risc0") == "$risc0" ]] ||
    fail "the host library builds against the risc0 beside go-zkvm"

# The guest is the one the local run proved, so the image ID is the same.
field() {
    sed -n "s/^  \"$1\": \"\\(.*\\)\",\$/\\1/p" "$reference"
}
image=$(field ImageID)
[[ ${#image} == 64 ]] || fail "$reference names no image ID"
[[ $(sha256sum "$guest" | cut -d' ' -f1) == $(field GuestSHA256) ]] ||
    fail "$guest is not the guest in $reference"

hostlib=$zkvm/host-ffi/target/release/libgo_zkvm_host.so
[[ -f $hostlib ]] || fail "build the host library with the cuda feature first"
# A library built without the feature would prove on the CPU for the whole
# rental, so refuse it before proving.
linked=$(ldd "$hostlib")
[[ $linked == *libcuda.so* ]] ||
    fail "the host library does not link libcuda: rebuild it with the cuda feature"
[[ $linked != *"not found"* ]] || fail "the host library misses a dependency: $linked"
export GOTOOLCHAIN=local
unset GOROOT
[[ $(go env GOVERSION) == go1.24.4 ]] || fail "put Go 1.24.4 on PATH"

gpu=$(nvidia-smi --query-gpu=name,memory.total,driver_version \
    --format=csv,noheader)
[[ $(wc -l <<<"$gpu") == 1 ]] || fail "use one GPU, found: $gpu"
cuda=$(nvcc --version | sed -n 's/.*release \([0-9.]*\),.*/\1/p')
cpu=$(sed -n '/^model name/{s/^[^:]*: //p;q;}' /proc/cpuinfo)

work=$(mktemp -d)
sampler=
cleanup() {
    [[ -z $sampler ]] || kill "$sampler" 2>/dev/null || true
    rm -rf "$work"
}
trap cleanup EXIT
export GOWORK="$work/go.work"
go work init "$src" "$zkvm"
cd "$src"
go test .
CGO_ENABLED=1 go build -o "$out/compose" ./compose

# A build with the feature is not evidence that the GPU ran. Sample it.
nvidia-smi --query-gpu=timestamp,utilization.gpu,memory.used,power.draw \
    --format=csv,noheader,nounits -l 1 >"$out/gpu.csv" &
sampler=$!

export RISC0_DEV_MODE=0 RISC0_PROVER=local RISC0_EXECUTOR=local
"$out/compose" -lib "$hostlib" -guest "$guest" -data "$src" -out "$out" \
    -device cuda -machine "$gpu, CUDA $cuda; $cpu" -os "$(uname -srm)" \
    -go-zkvm "$pin+go-zkvm-cuda.patch" -risc0 "$risc0_pin" \
    -tinygo "$(field TinyGo)"
kill "$sampler" 2>/dev/null || true
wait "$sampler" 2>/dev/null || true
sampler=

grep -q "^  \"ImageID\": \"$image\",\$" "$out/compose.json" ||
    fail "the guest has another image ID on this machine"
"$out/compose" -verify -lib "$hostlib" -image "$image" -data "$src" \
    -receipt "$out/step-484.receipt"
# Adding zero makes a reading such as [N/A] count as idle.
busy=$(awk -F', ' '$2+0 >= 50 {n++} END {print n+0}' "$out/gpu.csv")
echo "GPU at or above 50% in $busy of $(wc -l <"$out/gpu.csv") one-second samples"
((busy >= 5)) || fail "the GPU stayed idle: do not report this as a CUDA run"
