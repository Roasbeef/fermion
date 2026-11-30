# CUDA proofs on RunPod

These steps prove epochs 483 and 484 on one rented NVIDIA GPU, join them, and
bring the receipts back. They give the CUDA row to set beside the Apple
results. [Chain proof experiment](README.md)

**These steps have run on four GPUs**: an RTX 4090, an RTX 5090, an H100 and
an H200. Scripts outside this repository ran them, with everything under
`/root/w` on the container disk. The results are in the
[README](README.md#on-rented-gpus). What the runs taught is
[at the end](#what-the-runs-showed).

## Before renting anything

A pod is billed while it runs, so finish these first.

1. **Finish the local run.** [compose.sh](compose.sh) writes `step.bin`,
   `compose.json` and the two receipts to its output directory. Set `OUT` to
   that directory. The pod proves the same `step.bin`, so the image ID
   matches and the pod needs no TinyGo.
2. **Have an SSH key on the RunPod account.** Add the public key on the
   account's Credentials page.
3. **Agree on the GPU and its hourly price.** The console shows the price
   when you choose the GPU.

Three things stay off the pod.

- **The RunPod API key.** These steps use the web console and SSH, so
  `RUNPOD_KEY` is not needed. If a later script creates or deletes pods, run
  it on the local machine and read the key from the environment. Do not pass
  it to the pod, print it, or write it to a file.
- **GitHub credentials.** go-zkvm and the RISC Zero fork are public. This
  repository is private, so copy over only `experiments/chainproof`. That
  still puts private source on a rented machine. Use Secure Cloud and
  terminate the pod afterwards.
- **SSH agent forwarding.** Do not pass `-A` to `ssh`. If your SSH
  configuration turns forwarding on, pass `-a`.

## 1. Create the pod

One prover used up to 13,380 MiB of GPU memory on the 4090 and up to
14,901 MiB on the larger GPUs, at the default segment size.

| Setting | Value | Reason |
| --- | --- | --- |
| GPU | One RTX 4090, 24 GB | The script refuses more than one GPU, so the result is per GPU |
| Cloud | Secure Cloud | RunPod says public IPs should stay stable there. They may change on Community Cloud |
| Template | `runpod/pytorch:2.4.0-py3.11-cuda12.4.1-devel-ubuntu22.04`. For the 5090, `runpod/pytorch:2.2.0-cu1281-torch291-ubuntu2404` | Both include `nvcc` and `sshd`. The 5090 was built with CUDA 12.8, and the others with 12.4 |
| CPU and memory | About 16 vCPUs and 64 GB | Compiling the C++ and CUDA kernels is the long part of the setup |
| Container disk | 40 GB | The runs used it for everything. Stopping the pod clears it, so terminate the pod instead |
| TCP ports | 22 | Copying files needs full SSH. The proxied `ssh.runpod.io` connection does not support SCP or SFTP |

Choose a pod with a public IP. The Connect menu lists the address and port
under "SSH over exposed TCP". The port changes whenever the pod resets.
[SSH](https://docs.runpod.io/pods/configuration/use-ssh) ·
[Ports](https://docs.runpod.io/pods/configuration/expose-ports) ·
[Stop and terminate](https://docs.runpod.io/pods/manage-pods)

On the local machine, with the address and port from that menu:

```sh
export POD_IP=203.0.113.10 POD_PORT=12345
ssh -a -p "$POD_PORT" "root@$POD_IP" 'nvidia-smi; /usr/local/cuda/bin/nvcc --version; df -h /'
```

Continue only if this shows one GPU, a CUDA 12 `nvcc` and 40 GB of disk.
`nproc` reports the host's CPUs, not the pod's limit. The limit is in
`/sys/fs/cgroup/cpu.max`, or on an older host in
`/sys/fs/cgroup/cpu/cpu.cfs_quota_us`. Divide it by the period beside it.

## 2. Copy the inputs

From the root of this repository on the local machine:

```sh
ssh -a -p "$POD_PORT" "root@$POD_IP" mkdir -p /root/w/in /root/w/fermion/experiments
scp -P "$POD_PORT" "$OUT/step.bin" "$OUT/compose.json" "root@$POD_IP:/root/w/in/"
scp -r -P "$POD_PORT" experiments/chainproof "root@$POD_IP:/root/w/fermion/experiments/"
```

## 3. Install the tools

The remaining setup runs on the pod. Use `tmux`, so a dropped connection
does not end a build or a proof.

```sh
apt-get update
apt-get install -y build-essential clang curl git git-lfs libclang-dev \
  libssl-dev pkg-config protobuf-compiler tmux
tmux new -s prove
```

With `cuda` on, the Groth16 dependency also builds. Its build script needs
`protoc` and `libclang`. These steps do not use Groth16.

Inside `tmux`, install Rust and Go under `/root/w`:

```sh
cat > /root/w/env.sh <<'ENV'
export CARGO_HOME=/root/w/cargo RUSTUP_HOME=/root/w/rustup
export PATH=/root/w/go/bin:/root/w/cargo/bin:/usr/local/cuda/bin:$PATH
unset GOROOT
ENV
. /root/w/env.sh
cd /root/w
curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs |
  sh -s -- -y --no-modify-path --profile minimal --default-toolchain 1.97.1
curl -fsSLO https://go.dev/dl/go1.24.4.linux-amd64.tar.gz
echo '77e5da33bb72aeaef1ba4418b6fe511bc4d041873cbf82e5aa6318740df98717  go1.24.4.linux-amd64.tar.gz' |
  sha256sum -c - && tar xzf go1.24.4.linux-amd64.tar.gz
go version && cargo --version && nvcc --version
```

The Go hash is the one go.dev lists.

## 4. Check out the sources

go-zkvm finds RISC Zero in the directory beside it.

```sh
mkdir -p /root/w/src && cd /root/w/src
git clone https://github.com/Roasbeef/go-zkvm
git -C go-zkvm checkout --detach b301a319944e48a6498f8f84ddf680a6f4b23a1f
git -C go-zkvm apply /root/w/fermion/experiments/chainproof/go-zkvm-cuda.patch
git lfs install --skip-repo
GIT_LFS_SKIP_SMUDGE=1 git clone --branch release/v3.1.0-go --single-branch \
  https://github.com/Roasbeef/risc0
GIT_LFS_SKIP_SMUDGE=1 git -C risc0 checkout --detach 2da8bf6dff33cbb6e148d5f3b9b639929a582d7c
git -C risc0 lfs pull --include='risc0/circuit/*/src/zkrs.tar.xz'
ls -l risc0/risc0/circuit/*/src/zkrs.tar.xz
```

Both archives should be real files. A file of about 130 bytes is a Git LFS
pointer, which means the pull failed.

The patch adds a `cuda` feature to go-zkvm's two host crates and updates the
lockfile, since the build uses `--locked`. Cargo first chose `sppark` 0.1.16.
The patch pins it to 0.1.12, the version in the RISC Zero fork's lockfile,
because it runs the core GPU arithmetic. Three small added packages
(`fixedbitset`, `rustc-hash` and `unicode-width`) are newer than the fork's
versions. [Patch](go-zkvm-cuda.patch)

## 5. Build the host library

```sh
cd /root/w/src/go-zkvm
set -o pipefail
export CARGO_BUILD_JOBS=13  # The CPU limit, rounded down.
{ time cargo +1.97.1 build --locked --release --features cuda \
  --manifest-path host-ffi/Cargo.toml; } 2>&1 | tee /root/w/build.log
ldd host-ffi/target/release/libgo_zkvm_host.so | grep libcuda
```

Build on the pod that will prove. The fork compiles its CUDA kernels with
`-arch=native` unless `NVCC_PREPEND_FLAGS` or `NVCC_APPEND_FLAGS` is set.
With those unset, the kernels target the GPU in that machine, so rebuild if
the GPU changes. The build took 5 to 22 minutes. `build.log` ends with the
time. The last command should print a line for `libcuda.so.1`.
`compose-cuda.sh` refuses a library without one, because it would prove on
the CPU.

## 6. Prove

```sh
. /root/w/env.sh
set -o pipefail
/root/w/fermion/experiments/chainproof/compose-cuda.sh \
  /root/w/src/go-zkvm /root/w/src/risc0 \
  /root/w/in/step.bin /root/w/in/compose.json /root/w/out \
  2>&1 | tee /root/w/prove.log
echo "exit $?"
```

[compose-cuda.sh](compose-cuda.sh) works in this order.

1. **Check the inputs.** It stops if go-zkvm is not the pin plus this patch,
   if RISC Zero is not at its clean pin, if `step.bin` is not the guest in
   the local `compose.json`, or if the host library does not link
   `libcuda`.
2. **Prove.** It runs the same program as the local lane: epoch 483, the six
   bad predecessors, the control and the joined proof.
3. **Verify.** It compares the image ID with the local one and verifies the
   joined receipt in a fresh process.
4. **Check the GPU.** It samples the GPU every second and fails if fewer than
   five samples reach 50% use. A library built with a GPU feature can still
   prove on the CPU, so the feature alone is not evidence. Passing shows that
   the GPU was busy, not that every stage ran on it. Read `gpu.csv` before
   describing the result.

Use the result only if the last line before `exit` is the GPU sample count
and the exit status is 0.

## 7. Prove the chain or a tree

This is optional, and it needs the results of step 6 only to show that the
GPU works. The pod has no TinyGo, so run
[build-chain.sh](build-chain.sh) on the local machine first. Copy its
`join.bin` and the bulk header files, which `provechain` checks against
`chain.json`.

```sh
ssh -a -p "$POD_PORT" "root@$POD_IP" mkdir -p /root/w/headers
scp -P "$POD_PORT" "$BUILD/join.bin" "root@$POD_IP:/root/w/in/"
scp -P "$POD_PORT" "$HEADERS"/headers-*.bin "root@$POD_IP:/root/w/headers/"
```

On the pod, make the Go workspace and build the prover. `compose-cuda.sh`
deletes its own workspace when it ends, so it cannot be used here.

```sh
. /root/w/env.sh
export GOTOOLCHAIN=local GOWORK=/root/w/go.work RISC0_DEV_MODE=0
export RISC0_PROVER=local RISC0_EXECUTOR=local
C=/root/w/fermion/experiments/chainproof
[ -f "$GOWORK" ] || go work init "$C" /root/w/src/go-zkvm
(cd "$C" && CGO_ENABLED=1 go build -o /root/w/provechain ./provechain)
```

Then run the commands in the
[README](README.md#a-tree-of-proofs) with these paths:

| Name | Path |
| --- | --- |
| `OUT_DIR/provechain` | `/root/w/provechain` |
| `HOST_LIBRARY` | `/root/w/src/go-zkvm/host-ffi/target/release/libgo_zkvm_host.so` |
| `OUT_DIR/step.bin`, `OUT_DIR/join.bin` | `/root/w/in/step.bin`, `/root/w/in/join.bin` |
| `HEADER_DIR` | `/root/w/headers` |
| `OUT_DIR/full`, `OUT_DIR/tree` | `/root/w/full`, `/root/w/tree` |
| `experiments/chainproof/chain.json` | `$C/chain.json` |

For several workers on one GPU, start one process for each `-worker` number
with the same `-workers` and `-out`. Stop all of them if one fails. Copy
each output directory back when its run ends, before starting another. Sample
the GPU with `nvidia-smi` as `compose-cuda.sh` does. These commands match
what the session scripts ran. Nobody has followed this page by hand.

## 8. Copy the results back and verify them

On the local machine. `LIB` is the CPU host library built from the pinned
fork without this patch:

```sh
mkdir -p "$OUT/cuda"
for f in out/compose.json out/step-483.receipt out/step-484.receipt \
  out/gpu.csv build.log prove.log; do
  scp -P "$POD_PORT" "root@$POD_IP:/root/w/$f" "$OUT/cuda/"
done
IMAGE=$(sed -n 's/^  "ImageID": "\(.*\)",$/\1/p' "$OUT/compose.json")
RISC0_DEV_MODE=0 "$OUT/compose" -verify -lib "$LIB" -image "$IMAGE" \
  -data experiments/chainproof -receipt "$OUT/cuda/step-484.receipt"
```

This check is the one to rely on. It runs on a machine you control, uses the
unpatched CPU library, and takes the image ID from the local run. Everything
the pod reports about itself, including its timings and GPU samples, is only
as trustworthy as the pod.

## 9. Stop the charges

Do this once the local check passes, or as soon as you stop working.

- **Terminate** the pod when you have the files. This permanently deletes
  everything that is not on a network volume, including the private source.
  Use the trash icon in the console, then check that the pod is gone. If you
  attached a network volume, delete the source from it as well.
- **Do not stop** it instead. Stopping clears the container disk, so the
  build and any results that were not copied are lost.

## What to record

- The GPU, driver, CUDA version, CPU, hourly price and rental time.
- The build time, the three proof times and the join time from
  `compose.json`.
- GPU use and peak GPU memory from `gpu.csv`. The peak decides whether a
  smaller GPU or a larger segment is worth trying.
- The cost per epoch, from the joined proof time and the hourly price. Leave
  out setup time and report it separately.

A full-chain time or cost worked out from these rows is a projection. The
4090 proved the full chain, so its time and cost are measured.

## What the runs showed

- **Copy each result as soon as it exists.** The first 4090 pod was deleted
  before its results were copied, and they were lost. Nobody knows what
  deleted it. Later scripts copied and verified each proof run before
  starting the next.
- **A script that waits for the pod has to notice when the job dies.** The
  5090's tree test stopped before its first proof, because the scripts
  never created a `go.work` file it needed. The local script waited only
  for a marker that the job never wrote, and the pod cost about $1.41 while
  it waited, a session estimate. The job now writes its exit status however it ends.
- **Set a deadline that deletes the pod.** A separate process on the local
  machine deleted the 5090 at its deadline. It only works while that
  machine is awake. RunPod may offer a limit of its own. That was not
  checked.
- **Limit the build jobs.** On the 4090, the first build started 32 jobs on
  a container limited to 13.6 CPUs, a session reading. It was stopped and restarted with 13.
- **Check that a second prover fits first.** Two provers ran out of memory
  on the 4090's 24 GB. A prover that fails leaves others waiting for its
  receipts, so stop all of them when any fails.
