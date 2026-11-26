#!/usr/bin/env python3
"""Measure authenticated wallet workloads through the pinned YPIR+SP artifact."""

import argparse
import csv
import hashlib
import json
import os
import platform
import re
import shutil
import subprocess
import time
from pathlib import Path

from run import (
    NATIVE_ROW_BYTES, REVISION, RUST_COMMIT, TOOLCHAIN, UPSTREAM, build, cpu_info,
)
from workload_driver import adapt_workload

ROOT = Path(__file__).resolve().parents[2]


def read_json(path):
    return json.loads(path.read_text())


def write_json(path, payload):
    path.write_text(json.dumps(payload, indent=2) + "\n")


def write_rounds(path, fixtures, rounds):
    fields = ("Padding", "Upload", "Download", "QueryUS", "ServerUS", "ServerCPUUS", "DecodeUS")
    with path.open("w", newline="") as out:
        writer = csv.writer(out, lineterminator="\n")
        writer.writerow(("Fixture", "Backend", "Workload", "Round", "Phase", *fields))
        for fixture, backends in rounds.items():
            for backend, cases in backends.items():
                for case in fixtures[fixture][backend]["Workloads"]:
                    name = case["Name"]
                    slots_per_script = case["Reads"] // case["Scripts"]
                    directory_slots = case["DirectoryRounds"] // case["Scripts"]
                    for i, sample in enumerate(cases[name]):
                        phase = "directory" if i % slots_per_script < directory_slots else "page"
                        writer.writerow((fixture, backend, name, i + 1, phase,
                                         *(sample[field] for field in fields)))


def checked(command, **kwargs):
    return subprocess.run(command, check=True, **kwargs)


def pinned_checkout(source, path, env):
    checked(["git", "init", "--quiet", str(path)], timeout=30)
    git = ["git", "-C", str(path)]
    checked(git + ["fetch", "--quiet", "--no-tags", "--depth=1", source, REVISION],
            env=env, timeout=90)
    checked(git + ["checkout", "--quiet", "--detach", "FETCH_HEAD"], timeout=30)
    head = subprocess.check_output(git + ["rev-parse", "HEAD"], text=True).strip()
    if head != REVISION:
        raise ValueError(f"expected pinned upstream source, got {head}")


def materialize(fixture, size, path):
    manifest = read_json(fixture / "manifest.json")
    rows = manifest["RowCount"]
    raw = (fixture / "rows.bin").read_bytes()
    width, trailing = divmod(len(raw), rows)
    if trailing or not (0 < rows <= size and 0 < width <= NATIVE_ROW_BYTES):
        raise ValueError("fixture exceeds the selected physical table")
    with path.open("wb") as out:
        for offset in range(0, len(raw), width):
            out.write(raw[offset:offset + width].ljust(NATIVE_ROW_BYTES, b"\x00"))
        out.write(bytes((size - rows) * NATIVE_ROW_BYTES))


def larger_record(driver, cpu, requested, out):
    label = f"stock-{requested}"
    report = out / f"{label}.json"
    stderr = out / f"{label}.stderr"
    args = ["--is-simplepir", "2048", str(requested * 8), "1", "3"]
    start = time.monotonic()
    with (out / f"{label}.stdout").open("wb") as log, stderr.open("wb") as errors:
        with subprocess.Popen(
            ["taskset", "-c", str(cpu), str(driver), *args, str(report)],
            stdout=log, stderr=errors, env={**os.environ, "RUST_LOG": "debug"},
        ) as child:
            timed_out = False
            while True:
                pid, status, usage = os.wait4(child.pid, os.WNOHANG)
                if pid:
                    child.returncode = os.waitstatus_to_exitcode(status)
                    break
                if not timed_out and time.monotonic() - start > 90:
                    child.kill()
                    timed_out = True
                time.sleep(0.05)
    width = ((requested + NATIVE_ROW_BYTES - 1) // NATIVE_ROW_BYTES) * NATIVE_ROW_BYTES
    logs = stderr.read_text().splitlines()
    setup = next((re.search(r"Created server in (\d+) us", line)
                  for line in logs if "Created server" in line), None)
    return {
        "Arguments": args,
        "RequestedRowBytes": requested,
        "PhysicalRowBytes": width,
        "EncodedDatabaseBytes": 2048 * width,
        "DatabaseConstructionUS": int(setup.group(1)) if setup else None,
        "ExitStatus": child.returncode,
        "TimedOut": timed_out,
        "WallSeconds": round(time.monotonic() - start, 6),
        "PeakRSSKiB": usage.ru_maxrss,
        "UserSeconds": usage.ru_utime,
        "SystemSeconds": usage.ru_stime,
        "UpstreamReport": read_json(report) if report.exists() else None,
        "LastDebugLines": logs[-6:],
    }


def measure_fixtures(out, driver, cpu):
    binary = out / "wallet-workload.test"
    checked(["go", "test", "-c", "-mod=readonly", "-o", str(binary), "./cmd/fermion-pir"],
            cwd=ROOT, timeout=120)
    results = {}
    rounds = {}
    for label, size, replacement in (
        ("2048", 2048, False), ("4096", 4096, False), ("replacement-2048", 2048, True),
    ):
        fixture = out / f"fixture-{label}"
        command = ["go", "run", "-mod=readonly", "./experiments/comparison",
                   "-size", str(size), "-out", str(fixture)]
        if replacement:
            command.append("-replacement")
        checked(command, cwd=ROOT, timeout=90)
        image = out / f"physical-{label}.bin"
        materialize(fixture, size, image)
        measurements = {"BIP157": read_json(fixture / "bip157.json")}
        rounds[label] = {}
        for backend in ("ypir", "xor"):
            path = out / f"{label}-{backend}.json"
            env = {
                **os.environ,
                "GOMAXPROCS": "1",
                "FERMION_PIR_WORKLOAD_BACKEND": backend,
                "FERMION_PIR_WORKLOAD_RESULT": str(path),
                "FERMION_YPIR_WORKLOAD_FIXTURE": str(fixture),
                "FERMION_YPIR_PHYSICAL_ROWS": str(size),
                "FERMION_YPIR_ROWS": str(image),
                "FERMION_YPIR_DRIVER": str(driver),
            }
            with (out / f"{label}-{backend}.log").open("wb") as log:
                checked(["taskset", "-c", str(cpu), str(binary), "-test.v",
                         "-test.run", "^TestRunPIRWalletWorkloads$"],
                        cwd=ROOT, env=env, stdout=log, stderr=subprocess.STDOUT, timeout=260)
            measurements[backend] = read_json(path)
            rounds[label][backend] = {
                case["Name"]: case.pop("OnlineRounds")
                for case in measurements[backend]["Workloads"]
            }
        for left, right, filters in zip(measurements["ypir"]["Workloads"],
                                        measurements["xor"]["Workloads"],
                                        measurements["BIP157"]["cases"], strict=True):
            fields = ("Name", "Reads", "Padding", "HistoriesSHA256")
            if any(left[field] != right[field] for field in fields):
                raise RuntimeError(f"private backends disagree on fixture {label}")
            if (left["Name"], left["Scripts"], left["Events"]) != (
                filters["name"], filters["watch_count"], filters["events"]
            ):
                raise RuntimeError(f"BIP157 disagrees with private backends on fixture {label}")
        results[label] = measurements
    original = results["2048"]["ypir"]
    replacement = results["replacement-2048"]["ypir"]
    if (original["LogicalRows"], original["LogicalRowBytes"]) != (
        replacement["LogicalRows"], replacement["LogicalRowBytes"]
    ) or original["Pin"] == replacement["Pin"] or original["ImageSHA256"] == replacement["ImageSHA256"]:
        raise RuntimeError("replacement must change the pinned image at the same dimensions")
    return results, rounds


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="new directory for fixtures, logs and receipts")
    parser.add_argument("--upstream-checkout", type=Path, help="local Git source with the pinned revision")
    parser.add_argument("--toolchain-bin", type=Path, help="path to pinned Cargo and rustc")
    parser.add_argument("--cpu", type=int)
    parser.add_argument("--larger-records", action="store_true",
                        help="also run stock 8 KiB and 64 KiB records (can need more than 5 GiB RAM)")
    args = parser.parse_args()
    if platform.system() != "Linux" or platform.machine() != "x86_64":
        parser.error("the pinned YPIR native build requires Linux x86-64")
    allowed = os.sched_getaffinity(0)
    if args.cpu is None:
        args.cpu = min(allowed)
    if args.cpu not in allowed:
        parser.error("CPU is outside the process affinity mask")
    info = cpu_info(args.cpu)
    flags = set(info["flags"].split())
    if not {"avx512f", "avx512bw", "avx512dq"} <= flags:
        parser.error("selected CPU does not expose AVX-512F, BW and DQ")

    env = {**os.environ, "CARGO_NET_GIT_FETCH_WITH_CLI": "true", "GIT_TERMINAL_PROMPT": "0"}
    for key in ("CARGO_TARGET_DIR", "RUSTC", "RUSTC_WRAPPER", "RUSTC_WORKSPACE_WRAPPER"):
        env.pop(key, None)
    if args.toolchain_bin:
        toolchain = args.toolchain_bin.resolve()
        cargo = [str(toolchain / "cargo")]
        rustc = [str(toolchain / "rustc")]
        env["PATH"] = str(toolchain) + os.pathsep + env["PATH"]
    else:
        cargo = ["cargo", f"+{TOOLCHAIN}"]
        rustc = ["rustc", f"+{TOOLCHAIN}"]
    rust_version = subprocess.check_output(rustc + ["-Vv"], env=env, text=True, timeout=30)
    if f"commit-hash: {RUST_COMMIT}\n" not in rust_version:
        parser.error("the compiler does not match upstream's pinned nightly")

    out = args.output.resolve()
    out.mkdir()
    source = str(args.upstream_checkout.resolve()) if args.upstream_checkout else UPSTREAM
    checkout = out / "upstream"
    pinned_checkout(source, checkout, env)
    lockfile = checkout / "Cargo.lock"
    lock_digest = hashlib.sha256(lockfile.read_bytes()).hexdigest()
    driver = checkout / "target/release/run"
    stock = out / "stock-run"
    if args.larger_records:
        build(checkout, cargo, env, out / "build-stock.log")
        shutil.copy2(driver, stock)

    adapt_workload(checkout / "src/scheme.rs")
    cli = checkout / "src/bin/run.rs"
    cli.write_text(cli.read_text().replace("println!", "eprintln!"))
    build(checkout, cargo, env, out / "build-wallet.log")
    fixtures, rounds = measure_fixtures(out, driver, args.cpu)
    write_rounds(out / "rounds.csv", fixtures, rounds)
    report = {
        "UpstreamRevision": REVISION,
        "CargoLockSHA256": lock_digest,
        "RustVersion": rust_version.splitlines(),
        "GoVersion": subprocess.check_output(["go", "version"], text=True).strip(),
        "CXXVersion": subprocess.check_output(["c++", "--version"], text=True).splitlines()[0],
        "Host": {
            "Kernel": platform.release(),
            "Architecture": platform.machine(),
            "CPU": info["model name"],
            "PinnedLogicalCPU": args.cpu,
            "AVX512Flags": sorted(flag for flag in flags if flag.startswith("avx512")),
        },
        "ConcurrentClients": 1,
        "WarmupRowsPerBackend": 1,
        "Fixtures": fixtures,
        "LargerStockRecords": [larger_record(stock, args.cpu, width, out)
                               for width in (8192, 65536)] if args.larger_records else [],
    }
    write_json(out / "receipt.json", report)
    print(out / "receipt.json")


if __name__ == "__main__":
    main()
