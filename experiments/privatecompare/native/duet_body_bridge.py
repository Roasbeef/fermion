"""Run the author artifact against a compact public Bitcoin fixture."""
import argparse
from collections import Counter
from hashlib import sha256
import json
import os
from pathlib import Path
import re
import shutil
import statistics
import subprocess
import tempfile
import time

from experiments.privatecompare.body_fixture import (
    BODY_SLOT_SENSITIVITY, DUMMY, ROW_BYTES, ROOTS_PATH,
    build_fixture, epoch_schedule, verify_row,
)

HEIGHT = 4
EVICT_RATE = 16
BUCKET_SIZE = 48
BLOCK_SIZE = 1040
THREADS = 4
CAPACITY = (1 << (HEIGHT - 1)) * EVICT_RATE - 1
ARCHIVE_SHA256 = "5c9a817a29cdc67d6ecbaef7494fe5359a0670417c33689c3cf860db38baa32e"
ARTIFACT_NAME = "DuetORAM-Online-Version"


def replace_once(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f"Unexpected artifact source for {old}")
    return text.replace(old, new, 1)


def patch_fixture(directory, port):
    config = directory / "include/config.h"
    text = config.read_text().replace("#include <boost/progress.hpp>\n", "")
    for name, value in (
        ("HEIGHT", HEIGHT), ("EVICT_RATE", EVICT_RATE), ("BUCKET_SIZE", BUCKET_SIZE),
        ("BLOCK_SIZE", BLOCK_SIZE), ("SERVER_PORT", port),
    ):
        text, count = re.subn(rf"(?m)^#define {name} .*$", f"#define {name} {value}", text)
        if count != 1:
            raise ValueError(f"Unexpected artifact configuration for {name}")
    config.write_text(text.replace("tcp://localhost", "tcp://127.0.0.1"))

    for path in sorted((directory / "src").glob("*.cpp")):
        text = path.read_text().replace("tcp://*:", "tcp://127.0.0.1:").replace(
            "tcp://localhost", "tcp://127.0.0.1")
        if path.name == "DuetORAM.cpp":
            # Only ID 1 and the subsequent matched-body IDs are requested.
            text = re.sub(r"(?m)^.*(?:boost::progress_display|\+\+show_progress).*\n", "", text)
            text = replace_once(text, "    //generate bucket ID pools", """    std::ifstream fixture("fixture.bin", std::ios::binary);
    std::vector<TYPE_DATA> words((NUM_BLOCK + 1) * DATA_CHUNKS);
    static_assert(sizeof(TYPE_DATA) == 8 && BLOCK_SIZE == 1040);
    if (!fixture.read(reinterpret_cast<char*>(words.data()), NUM_BLOCK * BLOCK_SIZE))
        std::abort();

    //generate bucket ID pools""")
            text = replace_once(text, "            bucket[0][ii] = blockIDs[iter];", """            bucket[0][ii] = blockIDs[iter];
            const auto first = (blockIDs[iter] - 1) * DATA_CHUNKS;
            for (int word = 1; word < DATA_CHUNKS; ++word)
                bucket[word][ii] = words[first + word];""")
            text = replace_once(text, "        memset(bucket[0],0,sizeof(TYPE_DATA)*BUCKET_SIZE);", """        for (int word = 0; word < DATA_CHUNKS; ++word)
            memset(bucket[word], 0, sizeof(TYPE_DATA) * BUCKET_SIZE);""")
        elif path.name == "ClientDuetORAM.cpp":
            assertion = next(line for line in text.splitlines() if "assert(recoveredBlock[0] == blockID" in line)
            text = replace_once(text, assertion, assertion + """
    std::ofstream output_rows("recovered.bin", std::ios::binary | std::ios::app);
    if (!output_rows.write(reinterpret_cast<char*>(recoveredBlock), BLOCK_SIZE))
        std::abort();""")
        elif path.name == "ServerDuetORAM.cpp":
            text = re.sub(r"(?m)^.*pthread_setaffinity_np.*\n", "", text)
            # The author's EVP fallback uses the same CTR counter ordering as the client.
            text = text.replace("if (CPUFeatures::has_aesni())", "if (false)")
            first = text.index("void* ServerDuetORAM::thread_loadRetrievalData_func")
            end = text.index("\n}", first)
            text = text[:end] + "\n    return nullptr;" + text[end:]
        elif path.name == "main.cpp":
            text = replace_once(text, "            for(int j = 1; j <= access; j++)",
                                '            std::ifstream schedule("schedule.txt");\n'
                                '            for(int j = 1; j <= access; j++)')
            text = replace_once(text, "                random_access = rand() % NUM_BLOCK + 1;",
                                "                if (!(schedule >> random_access)"
                                " || random_access < 1 || random_access > NUM_BLOCK) std::abort();")
        path.write_text(text)


def build(artifact_root, working, port):
    archive = artifact_root / "Pure-Online Version.zip"
    if sha256(archive.read_bytes()).hexdigest() != ARCHIVE_SHA256:
        raise ValueError("DuetORAM artifact does not match the Zenodo digest")
    subprocess.run(["unzip", "-q", archive, "-d", working], check=True)
    source = working / ARTIFACT_NAME
    patch_fixture(source, port)
    main = working / "main"
    cmd = [
        "g++", "-std=gnu++17", "-include", "cstdint", "-g", "-O0", "-march=native",
        "-maes", "-mpclmul", "-pthread", "-fopenmp", "-I", source / "include",
        "-I", artifact_root / "deps", "-I", artifact_root / "emp",
        *sorted((source / "src").glob("*.cpp")),
        artifact_root / "emp/emp-tool/emp-tool.cpp", "-o", main, "-l:libzmq.so.5", "-lssl", "-lcrypto",
    ]
    with (working / "build.log").open("wb") as log:
        subprocess.run(cmd, stdout=log, stderr=subprocess.STDOUT, check=True)
    return main


def write_inputs(client, fixture):
    ids = {entry.locator: index for index, entry in enumerate(fixture.entries, start=2)}
    rows = {ids[entry.locator]: entry.row() for entry in fixture.entries}
    if len(rows) + 1 > CAPACITY:
        raise ValueError("Fixture exceeds compact remapping capacity")
    with (client / "fixture.bin").open("wb") as output:
        for index in range(1, CAPACITY + 1):
            output.write(index.to_bytes(8, "little"))
            output.write(rows.get(index, DUMMY))
            output.write(bytes(BLOCK_SIZE - 8 - ROW_BYTES))
    schedule = [
        (epoch, ids[locator] if locator is not None else 1, locator)
        for epoch, locators in epoch_schedule(fixture.entries, fixture.epochs, BODY_SLOT_SENSITIVITY)
        for locator in locators
    ]
    (client / "schedule.txt").write_text("".join(f"{index}\n" for _, index, _ in schedule))
    return schedule


def run_protocol(main, working, reads, shim):
    servers = []
    environment = dict(os.environ, OMP_NUM_THREADS=str(THREADS))
    if shim is not None:
        environment["LD_PRELOAD"] = str(shim.resolve())
    try:
        for index in (1, 2):
            cwd = working / f"server{index}/build"
            cwd.mkdir(parents=True)
            with (working / f"server{index}.log").open("wb") as output:
                server = subprocess.Popen(
                    [main], cwd=cwd, stdin=subprocess.PIPE, stdout=output,
                    stderr=subprocess.STDOUT, env=environment,
                )
                servers.append(server)
                server.stdin.write(f"2\n{index}\n{THREADS}\n".encode())
                server.stdin.close()

        time.sleep(0.15)
        if any(server.poll() is not None for server in servers):
            raise RuntimeError("A server failed to start")

        started = time.perf_counter()
        with (working / "client.log").open("wb") as output:
            subprocess.run(
                [main], cwd=working / "client/build", input=f"1\n2\ny\n\n2\n{reads}\nn\n".encode(),
                stdout=output, stderr=subprocess.STDOUT, env=environment, timeout=120, check=True,
            )
        return round((time.perf_counter() - started) * 1000, 3)
    finally:
        for server in servers:
            server.terminate()
        for server in servers:
            server.wait(timeout=10)


def verify_output(working, fixture, schedule, export_directory):
    raw = (working / "client/build/recovered.bin").read_bytes()
    if len(raw) != BLOCK_SIZE * len(schedule):
        raise ValueError("Unexpected number of blocks recovered")
    expected_entries = {entry.locator: entry for entry in fixture.entries}
    recovered, heights, dummies = set(), set(), 0
    exported_rows = bytearray()
    for position, (_, index, locator) in enumerate(schedule):
        block = raw[position * BLOCK_SIZE:(position + 1) * BLOCK_SIZE]
        if int.from_bytes(block[:8], "little") != index or any(block[8 + ROW_BYTES:]):
            raise ValueError("Unexpected ORAM ID or nonzero ORAM block padding")
        row = block[8:8 + ROW_BYTES]
        verified_body = verify_row(row, locator, fixture.roots)
        if locator is None:
            dummies += 1
        else:
            if verified_body != expected_entries[locator].body:
                raise ValueError("Recovered transaction body differs from fixture")
            recovered.add(locator)
            heights.add(locator.height)
        exported_rows.extend(row)

    if recovered != set(expected_entries) or heights != set(fixture.roots):
        raise ValueError("A fixture body or root was skipped")
    if export_directory is not None:
        export_directory.mkdir(parents=True, exist_ok=True)
        (export_directory / "recovered-rows.bin").write_bytes(exported_rows)
    return {
        "real_bodies_verified": len(recovered),
        "pinned_roots_verified": len(heights),
        "dummy_responses_verified": dummies,
        "pinned_roots_sha256": sha256(ROOTS_PATH.read_bytes()).hexdigest(),
        "recovered_scheduled_rows_sha256": sha256(exported_rows).hexdigest(),
        "recovered_scheduled_rows_bytes": len(exported_rows),
    }


def read_timers(working, expected_reads):
    client_log = (working / "client.log").read_text()
    timing_path = next((working / "client/data").glob("*/log/*client*.txt"))
    samples = [[int(value) for value in line.split()] for line in timing_path.read_text().splitlines()]
    evictions = [sample[10] for sample in samples if sample[14]]
    if len(samples) != expected_reads or len(evictions) != expected_reads // EVICT_RATE:
        raise ValueError("Unexpected number of measured reads or evictions")
    return {
        "evictions_observed": len(evictions),
        "setup_on_disk_ms": int(re.search(r"Elapsed Time for Setup on Disk: (\d+) ns", client_log)[1]) / 1e6,
        "tree_send_ms": int(re.search(r"ORAM Tree Sent to Servers in (\d+) ns", client_log)[1]) / 1e6,
        "query_to_shares_median_ms": statistics.median(sample[9] for sample in samples) / 1e6,
        "client_eviction_median_ms": statistics.median(evictions) / 1e6,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--artifact-root", type=Path, required=True,
                        help="contains published ZIP, emp and deps from the artifact build harness")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--export-rows", type=Path)
    parser.add_argument("--local-loopback-shim", type=Path)
    parser.add_argument("--port", type=int, default=16845)
    parser.add_argument("--keep-working", type=Path)
    args = parser.parse_args()
    fixture = build_fixture()
    if args.keep_working is None:
        temporary = tempfile.TemporaryDirectory(prefix="duet-body-")
        working = Path(temporary.name)
    else:
        working = args.keep_working.resolve()
        working.mkdir(parents=True, exist_ok=False)

    client = working / "client/build"
    client.mkdir(parents=True)
    schedule = write_inputs(client, fixture)
    assert set(Counter(epoch for epoch, _, _ in schedule).values()) == {BODY_SLOT_SENSITIVITY}
    length = len(schedule)
    binary = build(args.artifact_root.resolve(), working, args.port)
    wall_ms = run_protocol(binary, working, length, args.local_loopback_shim)
    result = {
        "artifact": "10.5281/zenodo.20568623 pure online with existing EVP path",
        "fixture": "compact synthetic Bitcoin body-and-Merkle-proof retrieval",
        "environment": "three separate loopback TCP processes, four computation threads per server",
        "privacy_scope": "one compact remapped ORAM shared by the test schedule; no full per-epoch address-space or WAN evaluation",
        "height": HEIGHT,
        "eviction_rate": EVICT_RATE,
        "bucket_size": BUCKET_SIZE,
        "capacity": CAPACITY,
        "logical_body_row_bytes": ROW_BYTES,
        "oram_block_bytes": BLOCK_SIZE,
        "oram_row_id_bytes": 8,
        "oram_extra_padding_bytes": BLOCK_SIZE - ROW_BYTES - 8,
        "epochs": len(fixture.epochs),
        "reads_per_epoch": BODY_SLOT_SENSITIVITY,
        "scheduled_reads": length,
        "client_process_wall_ms": wall_ms,
        **verify_output(working, fixture, schedule, args.export_rows),
        **read_timers(working, length),
    }
    args.output.write_text(json.dumps(result, indent=2) + "\n")
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
