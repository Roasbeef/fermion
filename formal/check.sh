#!/usr/bin/env bash
set -euo pipefail

formal_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
work_dir=$(mktemp -d)
trap 'rm -rf "$work_dir"' EXIT

require() {
    if ! command -v "$1" >/dev/null; then
        printf 'Missing %s. See formal/README.md for the pinned toolchain.\n' "$1" >&2
        exit 1
    fi
}

check_lean() (
    require lean
    cd "$formal_dir/lean"
    lean --version
    lean -DwarningAsError=true Progressive.lean
    lean -DwarningAsError=true XorPIR.lean
)

check_tla() (
    require java
    local jar="${TLA2TOOLS_JAR:?Set TLA2TOOLS_JAR to the absolute path of tla2tools.jar}"
    local tla_dir="$work_dir/tla"
    mkdir -p "$tla_dir"
    cp "$formal_dir/tla/Progressive."{tla,cfg} "$tla_dir"
    cd "$tla_dir"

    java -Xmx256m -cp "$jar" pcal.trans -nocfg Progressive.tla
    tlc() {
        local config=$1
        java -Xmx256m -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
            -metadir "$tla_dir/states-$config" -config "$config.cfg" Progressive.tla
    }

    tlc Progressive | tee main.log
    grep -Fq 'Model checking completed. No error has been found.' main.log

    sed 's/PermitEarlyNegative = FALSE/PermitEarlyNegative = TRUE/' Progressive.cfg > early.cfg
    sed 's/IgnoreRequestIdentity = FALSE/IgnoreRequestIdentity = TRUE/' Progressive.cfg > replay.cfg
    sed 's/SPECIFICATION Spec/SPECIFICATION UnfairSpec/' Progressive.cfg > unfair.cfg

    reject() {
        local config=$1 expected=$2 log="$1.log"
        if tlc "$config" >"$log" 2>&1 || ! grep -Fq "$expected" "$log"; then
            cat "$log"
            printf 'TLC negative control %s did not produce its expected counterexample.\n' "$config" >&2
            return 1
        fi
        printf 'Expected TLC counterexample (%s): %s\n' "$config" "$expected"
    }

    reject early 'Invariant OnlyAuthenticatedDecisions is violated'
    reject replay 'Invariant OnlyBoundRepliesProcessed is violated'
    reject unfair 'Temporal properties were violated'
)

check_p() (
    require p
    local p_dir="$work_dir/p"
    p --version
    p compile --pproj "$formal_dir/p/Progressive.pproj" --outdir "$p_dir/build"
    p check "$p_dir/build/PChecker/net8.0/Progressive.dll" --testcase tcProgressive \
        --schedules 5000 --max-steps 1000 1000 --fail-on-maxsteps --seed 20261126 \
        --outdir "$p_dir/results"
    local summary="$p_dir/results/BugFinding/Progressive_pchecker_summary.txt"
    grep -Fxq 'bugs:0' "$summary"
    grep -Fxq 'schedules:5000' "$summary"
)

check_proverif() (
    require proverif
    local pv_dir="$work_dir/proverif"
    local model="$formal_dir/proverif/progressive.pv"
    local route
    mkdir -p "$pv_dir"

    proverif "$model" >"$pv_dir/verified.log"
    grep '^RESULT ' "$pv_dir/verified.log"
    grep -Eq '^RESULT event\(accepted\(.*==> event\(anchored\(.* is true\.$' "$pv_dir/verified.log"
    grep -Eq '^RESULT inj-event\(accepted\(.*==> inj-event\(started\(.* is true\.$' "$pv_dir/verified.log"
    for route in reconstructed direct recovery; do
        grep -Eq "^RESULT not event\(accepted\(.*,$route\[\]\)\) is false\.$" "$pv_dir/verified.log"
    done

    sed 's/if digest(rebuilt) = expected then/if rebuilt = rebuilt then/' "$model" >"$pv_dir/unverified.pv"
    proverif "$pv_dir/unverified.pv" >"$pv_dir/unverified.log"
    printf 'Expected ProVerif counterexample with the reconstructed-filter hash check removed.\n'
    grep -E '^RESULT event\(accepted\(.*==> event\(anchored\(.* is false\.$' "$pv_dir/unverified.log"
)

if (($# == 0)); then
    set -- lean tla p proverif
fi

for tool in "$@"; do
    printf '\nChecking %s\n' "$tool"
    case "$tool" in
        lean) check_lean ;;
        tla) check_tla ;;
        p) check_p ;;
        proverif) check_proverif ;;
        *) printf 'Usage: %s [lean|tla|p|proverif]...\n' "$0" >&2; exit 2 ;;
    esac
done
