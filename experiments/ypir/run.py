#!/usr/bin/env python3
"""Run bounded upstream YPIR+SP cases and check the recovered opaque record."""

import argparse
import hashlib
import json
import os
import platform
import re
import subprocess
import sys
import tempfile
import time
from pathlib import Path


UPSTREAM = "https://github.com/menonsamir/ypir.git"
REVISION = "a73e550a469605c2fa23945a4d96c20fb2f4a839"
TOOLCHAIN = "nightly-2024-02-07"
RUST_COMMIT = "256b6fb19a2c018eaad4806d2369d1f6a71fc6ec"
ROW_COUNT = 2048
NATIVE_ROW_BYTES = 3584
TRIALS = 3


def cpu_info(cpu):
    for processor in Path("/proc/cpuinfo").read_text().strip().split("\n\n"):
        data = dict(line.split(":", 1) for line in processor.splitlines() if ":" in line)
        data = {key.strip(): value.strip() for key, value in data.items()}
        if data.get("processor") == str(cpu):
            return data
    raise RuntimeError(f"cannot read CPU {cpu} features")


def build(checkout, cargo, env, output):
    with output.open("wb") as log:
        try:
            subprocess.run(
                cargo + ["build", "--locked", "--release", "--bin", "run", "-j", "2"],
                cwd=checkout, env=env, stdout=log, stderr=subprocess.STDOUT,
                check=True, timeout=300,
            )
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            print(f"see {output}", file=sys.stderr)
            raise


def measure(checkout, env, output, cpu, name, item_bytes):
    report = output / f"{name}.json"
    stdout = output / f"{name}.stdout"
    stderr = output / f"{name}.stderr"
    command = [
        "taskset", "-c", str(cpu), "target/release/run", "--is-simplepir",
        str(ROW_COUNT), str(item_bytes * 8), "1", str(TRIALS), str(report),
    ]
    start = time.perf_counter()
    with stdout.open("wb") as out, stderr.open("wb") as err:
        try:
            subprocess.run(
                command, cwd=checkout, env={**env, "RUST_LOG": "debug"},
                stdout=out, stderr=err, check=True, timeout=90,
            )
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            print(f"see {stderr}", file=sys.stderr)
            raise
    wall_time = time.perf_counter() - start
    setup = re.search(r"Created server in (\d+) us", stderr.read_text())
    physical_width = (item_bytes + NATIVE_ROW_BYTES - 1) // NATIVE_ROW_BYTES
    physical_width *= NATIVE_ROW_BYTES
    return {
        "arguments": command[3:-1],
        "requestedRowBytes": item_bytes,
        "physicalRowBytes": physical_width,
        "physicalDatabaseBytes": ROW_COUNT * physical_width,
        "databaseConstructionUs": int(setup.group(1)) if setup else None,
        "processWallSeconds": round(wall_time, 6),
        "upstreamReport": json.loads(report.read_text()),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="new directory for receipt and logs")
    parser.add_argument("--rows", type=Path, help="optional concatenated logical rows")
    parser.add_argument("--row-bytes", type=int, default=704)
    parser.add_argument("--target", type=int, default=11)
    parser.add_argument("--manifest", type=Path, help="the M1 demo manifest for proof verification")
    parser.add_argument("--toolchain-bin", type=Path, help="alternative pinned toolchain bin directory")
    args = parser.parse_args()
    if platform.system() != "Linux" or platform.machine() != "x86_64":
        parser.error("this upstream native build requires Linux x86-64")
    if args.rows is None and (args.row_bytes != 704 or args.target != 11):
        parser.error("use --rows to override the deterministic 36-row fixture")
    if args.manifest and not args.rows:
        parser.error("--manifest requires --rows")

    cpu = min(os.sched_getaffinity(0))
    info = cpu_info(cpu)
    flags = set(info["flags"].split())
    if not {"avx512f", "avx512bw", "avx512dq"} <= flags:
        parser.error("selected CPU does not expose AVX-512F, BW and DQ")

    source_dir = Path(__file__).resolve().parent
    env = {**os.environ, "CARGO_NET_GIT_FETCH_WITH_CLI": "true", "GIT_TERMINAL_PROMPT": "0"}
    for key in ("CARGO_TARGET_DIR", "RUSTC", "RUSTC_WRAPPER", "RUSTC_WORKSPACE_WRAPPER"):
        env.pop(key, None)
    cargo = ["cargo", f"+{TOOLCHAIN}"]
    rustc = ["rustc", f"+{TOOLCHAIN}"]
    if args.toolchain_bin:
        toolchain_bin = args.toolchain_bin.resolve()
        cargo = [str(toolchain_bin / "cargo")]
        rustc = [str(toolchain_bin / "rustc")]
        env["PATH"] = str(toolchain_bin) + os.pathsep + env["PATH"]
    rust_version = subprocess.check_output(rustc + ["-Vv"], env=env, text=True, timeout=30)
    if f"commit-hash: {RUST_COMMIT}\n" not in rust_version:
        parser.error("the compiler does not match upstream's pinned nightly")
    output = args.output.resolve()
    output.mkdir()

    with tempfile.TemporaryDirectory(prefix="fermion-ypir-") as scratch:
        scratch = Path(scratch)
        checkout = scratch / "upstream"
        subprocess.run(["git", "init", "--quiet", checkout], check=True, timeout=30)
        git = ["git", "-C", str(checkout)]
        subprocess.run(
            git + ["fetch", "--quiet", "--no-tags", "--depth=1", UPSTREAM, REVISION],
            env=env, check=True, timeout=90,
        )
        subprocess.run(git + ["checkout", "--quiet", "--detach", "FETCH_HEAD"], check=True, timeout=30)
        head = subprocess.check_output(git + ["rev-parse", "HEAD"], text=True, timeout=30).strip()
        if head != REVISION:
            raise RuntimeError("upstream source did not match the pinned revision")

        build(checkout, cargo, env, output / "build-upstream.log")
        baseline = measure(checkout, env, output, cpu, "native-small", NATIVE_ROW_BYTES)
        command = [sys.executable, str(source_dir / "prepare_fixture.py"), str(checkout), str(scratch)]
        if args.rows:
            command += [str(args.rows.resolve()), str(args.row_bytes), str(args.target)]
        fixture = json.loads(subprocess.check_output(command, text=True, timeout=30))
        build(checkout, cargo, env, output / "build-fixture.log")
        recovered = scratch / "recovered.bin"
        fixture_env = {
            **env,
            "FERMION_YPIR_ROWS": str(scratch / "rows.bin"),
            "FERMION_YPIR_TARGET": str(fixture["targetIndex"]),
            "FERMION_YPIR_RECOVERED": str(recovered),
        }
        fixture_measurement = measure(
            checkout, fixture_env, output, cpu, "opaque-record", NATIVE_ROW_BYTES,
        )
        data = recovered.read_bytes()
        if data != (scratch / "expected.bin").read_bytes():
            raise RuntimeError("the recovered physical row differs from the known answer")
        logical = data[:fixture["logicalRowBytes"]]
        if logical != (scratch / "logical.bin").read_bytes():
            raise RuntimeError("the recovered logical row differs from the clear input")
        fixture["recoveredPhysicalRowSha256"] = hashlib.sha256(data).hexdigest()
        fixture["recoveredLogicalRowSha256"] = hashlib.sha256(logical).hexdigest()
        if args.manifest:
            verify = [
                "go", "run", "-mod=readonly", "./experiments/ypir/verify",
                str(args.manifest.resolve()), str(recovered), str(fixture["targetIndex"]),
            ]
            verified = subprocess.check_output(
                verify, cwd=source_dir.parent.parent, text=True, timeout=90,
            )
            fixture["archiveVerification"] = json.loads(verified)

        report = {
            "upstreamRevision": head,
            "rustVersion": rust_version.splitlines(),
            "host": {
                "architecture": platform.machine(),
                "kernel": platform.release(),
                "cpu": info["model name"],
                "pinnedLogicalCpu": cpu,
                "avx512Flags": sorted(flag for flag in flags if flag.startswith("avx512")),
            },
            "trialCountAfterWarmup": TRIALS,
            "upstreamNativeRecord": baseline,
            "opaqueFixture": {**fixture, "measurement": fixture_measurement},
        }
        receipt = output / "receipt.json"
        receipt.write_text(json.dumps(report, indent=2) + "\n")
        print(receipt)


if __name__ == "__main__":
    main()
