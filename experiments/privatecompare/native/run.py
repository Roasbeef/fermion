#!/usr/bin/env python3
import argparse
from pathlib import Path
import os
import re
import statistics
import subprocess
import time

parser = argparse.ArgumentParser()
parser.add_argument('tag')
parser.add_argument('queries', type=int)
parser.add_argument('--threads', type=int, default=4)
args = parser.parse_args()
root = (Path(__file__).parent / 'work' / args.tag).resolve()
main = root / 'main'
run = root / f'run-{time.time_ns()}'
run.mkdir()
servers = []
environment = dict(os.environ)
try:
    for role in ['server1', 'server2', 'client']:
        cwd = run / role / 'build'
        cwd.mkdir(parents=True)
        with (run / f'{role}.out').open('wb') as output:
            if role.startswith('server'):
                proc = subprocess.Popen([main], cwd=cwd, stdin=subprocess.PIPE, env=environment, stdout=output, stderr=subprocess.STDOUT)
                servers.append(proc)
                proc.stdin.write(f'2\n{role[-1]}\n{args.threads}\n'.encode())
                proc.stdin.close()
            else:
                time.sleep(0.15)
                if any(server.poll() is not None for server in servers):
                    raise RuntimeError(f'Servers failed to bind; see {run}')
                t0 = time.perf_counter()
                subprocess.run([main], cwd=cwd, input=f'1\n2\ny\n\n2\n{args.queries}\nn\n'.encode(), env=environment, stdout=output, stderr=subprocess.STDOUT, check=True, timeout=110)
                wall = time.perf_counter() - t0
finally:
    for server in servers:
        server.terminate()
    for server in servers:
        server.wait(timeout=5)
    for socket in root.glob('socket:*'):
        socket.unlink(missing_ok=True)

client = (run / 'client.out').read_text()
completed = len(re.findall(r'Random Access .* IS COMPLETED!', client))
assert completed == args.queries, f'completed {completed} accesses; see {run}'
print(run)
for label, pattern in [
    ('setup disk', r'Elapsed Time for Setup on Disk: (\d+) ns'),
    ('tree transfer', r'ORAM Tree Sent to Servers in (\d+) ns'),
    ('query share retrieval', r'All Shares Retrieved in (\d+) ns'),
    ('block reconstruction', r'Recovery Done in (\d+) ns'),
    ('eviction request and server completion', r'Eviction Permutation Send in (\d+) ns')
]:
    vals = [int(x) / 1e6 for x in re.findall(pattern, client)]
    if vals:
        print(f'{label}: count={len(vals)} median_ms={statistics.median(vals):.3f} min_ms={min(vals):.3f} max_ms={max(vals):.3f}')
print(f'client process wall_ms={wall * 1000:.3f}; verified_accesses={completed}')
