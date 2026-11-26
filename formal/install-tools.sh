#!/usr/bin/env bash
set -euo pipefail

if (($# != 2)); then
    printf 'Usage: %s {lean|tla|p|proverif|all} DIRECTORY\n' "$0" >&2
    exit 2
fi

selection=$1
case "$selection" in
    lean|tla|p|proverif|all) ;;
    *) printf 'Unknown tool: %s\n' "$selection" >&2; exit 2 ;;
esac

mkdir -p "$2/bin"
install_dir=$(cd "$2" && pwd)
work_dir=$(mktemp -d)
trap 'rm -rf "$work_dir"' EXIT

download() {
    local remote=$1 target=$2 digest=$3
    curl --fail --silent --show-error --location --retry 3 --connect-timeout 15 \
        "$remote" --output "$target"
    printf '%s  %s\n' "$digest" "$target" | sha256sum --check
}

install_lean() {
    if [[ "$(uname -s)-$(uname -m)" != Linux-x86_64 ]]; then
        printf 'The Lean release installer targets Linux x86_64. Use elan with formal/lean/lean-toolchain on other platforms.\n' >&2
        return 1
    fi
    local tarball="$work_dir/lean.tar.zst"
    download https://github.com/leanprover/lean4/releases/download/v4.19.0/lean-4.19.0-linux.tar.zst \
        "$tarball" 6fe3ce97a58f44e2b3567d455b994eacec5bfe9ae7774f2a573444480ba813fe
    tar --zstd -xf "$tarball" -C "$install_dir"
    ln -sf ../lean-4.19.0-linux/bin/lean "$install_dir/bin/lean"
}

install_tla() {
    download https://github.com/tlaplus/tlaplus/releases/download/v1.7.4/tla2tools.jar \
        "$work_dir/tla2tools.jar" 936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
    cp "$work_dir/tla2tools.jar" "$install_dir/tla2tools.jar"
}

install_p() {
    dotnet tool install P --version 3.0.4 --tool-path "$install_dir/bin"
}

install_proverif() {
    local tarball="$work_dir/proverif.tar.gz"
    download https://bblanche.gitlabpages.inria.fr/proverif/proverif2.05.tar.gz \
        "$tarball" 4871f53c32ab4a04669a060c4886ba5d9080496963fb980a9a62d2c429ceabc4
    tar -xzf "$tarball" -C "$work_dir"
    (cd "$work_dir/proverif2.05" && ./build -nointeract)
    cp "$work_dir/proverif2.05/proverif" "$install_dir/bin/proverif"
}

if [[ "$selection" == all ]]; then
    install_lean
    install_tla
    install_p
    install_proverif
else
    "install_$selection"
fi
