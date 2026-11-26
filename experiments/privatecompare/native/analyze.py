#!/usr/bin/env python3
"""Read the artifact's per-access timers and phase logs from a run directory."""
from pathlib import Path
import statistics
import sys
import re

run = Path(sys.argv[1])
split = len(sys.argv) > 2 and sys.argv[2] == "split"
client = (run / "client.out").read_text()
server = [(run / f"server{i}.out").read_text() for i in (1, 2)]
raw = next((run / "client/data").glob("*/log/*client*.txt"))
rows = [[int(word) for word in line.split()] for line in raw.read_text().splitlines()]
completed = re.findall(r"Random Access for (\d+) IS COMPLETED!", client)
evictions = re.findall(r"^EVICTION-(\d+) COMPLETED$", client, flags=re.MULTILINE)

def print_times(label, times_ns):
    times_ms = [t / 1e6 for t in times_ns]
    if times_ms:
        print(f"{label}: n={len(times_ms)} min={min(times_ms):.3f} ms "
              f"median={statistics.median(times_ms):.3f} ms max={max(times_ms):.3f} ms")

def from_client(pattern):
    return [int(t) for t in re.findall(pattern, client)]

print(run.name)
print(f"Completed accesses: {len(completed)} (unique {len(set(completed))})")
print(f"Completed evictions: {len(evictions)}")
print(f"Client abort: {'Assertion ' in client}")
print_times("Client setup on disk", from_client(r"Elapsed Time for Setup on Disk: (\d+) ns"))
print_times("Setup tree sent to servers", from_client(r"ORAM Tree Sent to Servers in (\d+) ns"))
if split:
    print_times("PIR query build through shares received", (r[4] for r in rows))
    print_times("Client matrix generation", (r[8] for r in rows if r[8]))
    print_times("Client matrix transmit and ACK", (r[9] for r in rows if r[9]))
    print_times("Client online eviction", (r[14] for r in rows if r[14]))
else:
    print_times("PIR query build through shares received", (r[9] for r in rows))
    print_times("Client pure-online eviction", (r[10] for r in rows if r[14]))
print_times("Server eviction handler (both servers pooled)",
            [int(t) for log in server for t in re.findall(r"Eviction Matrix Processed in (\d+) ns", log)])
print_times("Client block reconstruction", from_client(r"Recovery Done in (\d+) ns"))
