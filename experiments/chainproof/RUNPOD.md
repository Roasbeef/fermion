# CUDA proofs on RunPod

These steps prove epochs 483 and 484 on one rented NVIDIA GPU, join them, and
bring the receipts back. They give the CUDA row to set beside the Apple
results. [Chain proof experiment](README.md)

**Nobody has run these steps yet.** The patch applies to the pinned go-zkvm
source and its locked dependencies resolve. No CUDA build has been tried,
because it needs an NVIDIA machine. Correct this page after the first run.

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

The sizes are estimates, not measurements. The prover process peaked at
8.5 GB of main memory for the reduced guest on the hybrid Metal lane. Nobody
has measured GPU memory.

| Setting | Value | Reason |
| --- | --- | --- |
| GPU | One RTX 4090, 24 GB | The script refuses more than one GPU, so the result is per GPU |
| Cloud | Secure Cloud | RunPod says public IPs should stay stable there. They may change on Community Cloud |
| Template | The official RunPod PyTorch template, with a CUDA 12 tag and Ubuntu 22.04 | RunPod says full SSH is already configured on it |
| CPU and memory | About 16 vCPUs and 64 GB | Compiling the C++ and CUDA kernels is the long part of the setup |
| Volume disk | 100 GB at `/workspace` | Stopping a pod keeps `/workspace` and clears the container disk |
| TCP ports | 22 | Copying files needs full SSH. The proxied `ssh.runpod.io` connection does not support SCP or SFTP |

Choose a pod with a public IP. The Connect menu lists the address and port
under "SSH over exposed TCP". The port changes whenever the pod resets.
[SSH](https://docs.runpod.io/pods/configuration/use-ssh) ·
[Ports](https://docs.runpod.io/pods/configuration/expose-ports) ·
[Stop and terminate](https://docs.runpod.io/pods/manage-pods)

On the local machine, with the address and port from that menu:

```sh
export POD_IP=203.0.113.10 POD_PORT=12345
ssh -a -p "$POD_PORT" "root@$POD_IP" 'nvidia-smi; nvcc --version; nproc; df -h /workspace'
```

Continue only if this shows one GPU, a CUDA 12 `nvcc` and the volume.
Upstream's release container uses CUDA 12.2.2, and other 12.x releases are
untested here. The template may not include `nvcc`. If it is missing,
terminate the pod and make a custom template from
`nvidia/cuda:12.2.2-devel-ubuntu22.04`. Check that the tag exists first, since
upstream uses the Ubuntu 20.04 variant. A custom image also needs the start
command on RunPod's SSH page, which installs and starts `sshd`. That command
reads `PUBLIC_KEY`, and the page does not say what sets it.

## 2. Copy the inputs

From the root of this repository on the local machine:

```sh
ssh -a -p "$POD_PORT" "root@$POD_IP" mkdir -p /workspace/in /workspace/fermion/experiments
scp -P "$POD_PORT" "$OUT/step.bin" "$OUT/compose.json" "root@$POD_IP:/workspace/in/"
scp -r -P "$POD_PORT" experiments/chainproof "root@$POD_IP:/workspace/fermion/experiments/"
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

Inside `tmux`, install Rust and Go under `/workspace`, so they survive a
stopped pod:

```sh
cat > /workspace/env.sh <<'ENV'
export CARGO_HOME=/workspace/cargo RUSTUP_HOME=/workspace/rustup
export PATH=/workspace/go/bin:/workspace/cargo/bin:/usr/local/cuda/bin:$PATH
unset GOROOT
ENV
. /workspace/env.sh
cd /workspace
curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs |
  sh -s -- -y --no-modify-path --profile minimal --default-toolchain 1.97.1
curl -fsSLO https://go.dev/dl/go1.24.4.linux-amd64.tar.gz
echo '77e5da33bb72aeaef1ba4418b6fe511bc4d041873cbf82e5aa6318740df98717  go1.24.4.linux-amd64.tar.gz' |
  sha256sum -c - && tar xzf go1.24.4.linux-amd64.tar.gz
go version && cargo --version && nvcc --version
```

The Go hash is the one go.dev lists. After a restart, install the apt
packages again, then run `. /workspace/env.sh` and
`git lfs install --skip-repo`.

## 4. Check out the sources

go-zkvm finds RISC Zero in the directory beside it.

```sh
mkdir -p /workspace/src && cd /workspace/src
git clone https://github.com/Roasbeef/go-zkvm
git -C go-zkvm checkout --detach b301a319944e48a6498f8f84ddf680a6f4b23a1f
git -C go-zkvm apply /workspace/fermion/experiments/chainproof/go-zkvm-cuda.patch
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
cd /workspace/src/go-zkvm
set -o pipefail
{ time cargo +1.97.1 build --locked --release --features cuda \
  --manifest-path host-ffi/Cargo.toml; } 2>&1 | tee /workspace/build.log
ldd host-ffi/target/release/libgo_zkvm_host.so | grep libcuda
```

Build on the pod that will prove. The fork compiles its CUDA kernels with
`-arch=native` unless `NVCC_PREPEND_FLAGS` or `NVCC_APPEND_FLAGS` is set.
With those unset, the kernels target the GPU in that machine, so rebuild if
the GPU changes. Build time is unknown. `build.log` ends with it.
The last command should print a line for `libcuda`. `compose-cuda.sh`
refuses a library without one, because it would prove on the CPU. The name
comes from the build script of a dependency. No build has confirmed it.

## 6. Prove

```sh
. /workspace/env.sh
set -o pipefail
/workspace/fermion/experiments/chainproof/compose-cuda.sh \
  /workspace/src/go-zkvm /workspace/src/risc0 \
  /workspace/in/step.bin /workspace/in/compose.json /workspace/out \
  2>&1 | tee /workspace/prove.log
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

## 7. Copy the results back and verify them

On the local machine. `LIB` is the CPU host library built from the pinned
fork without this patch:

```sh
mkdir -p "$OUT/cuda"
for f in out/compose.json out/step-483.receipt out/step-484.receipt \
  out/gpu.csv build.log prove.log; do
  scp -P "$POD_PORT" "root@$POD_IP:/workspace/$f" "$OUT/cuda/"
done
IMAGE=$(sed -n 's/^  "ImageID": "\(.*\)",$/\1/p' "$OUT/compose.json")
RISC0_DEV_MODE=0 "$OUT/compose" -verify -lib "$LIB" -image "$IMAGE" \
  -data experiments/chainproof -receipt "$OUT/cuda/step-484.receipt"
```

This check is the one to rely on. It runs on a machine you control, uses the
unpatched CPU library, and takes the image ID from the local run. Everything
the pod reports about itself, including its timings and GPU samples, is only
as trustworthy as the pod.

## 8. Stop the charges

Do this once the local check passes, or as soon as you stop working.

- **Terminate** the pod when you have the files. This permanently deletes
  everything that is not on a network volume, including the private source.
  Use the trash icon in the console, then check that the pod is gone. If you
  attached a network volume, delete the source from it as well.
- **Stop** it only if you will return soon. Stopping releases the GPU and
  keeps `/workspace`. RunPod still charges for the volume disk.

## What to record

- The GPU, driver, CUDA version, CPU, hourly price and rental time.
- The build time, the three proof times and the join time from
  `compose.json`.
- GPU use and peak GPU memory from `gpu.csv`. The peak decides whether a
  smaller GPU or a larger segment is worth trying.
- The cost per epoch, from the joined proof time and the hourly price. Leave
  out setup time and report it separately.

One run on one GPU gives one measured row. Any full-chain time or cost
worked out from it is a projection. Decide whether to rent more GPUs after
this run.
