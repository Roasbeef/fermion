# DuetORAM native body retrieval

This experiment builds the authors' C++ artifact and runs a client and two servers in separate processes on loopback. It verifies 64 synthetic stripped transactions and their branches against 53 pinned roots while traversing a fixed 432-read schedule. The compact tree has 127 possible IDs. The 64 used body IDs and one dummy ID are remapped before the run. Each ORAM block has a 1,024-byte application record, eight-byte internal ID and eight bytes of alignment. The 368 dummy reads are also checked. [Machine-readable receipt](duet-body-receipt.json) · [Published artifact](https://doi.org/10.5281/zenodo.20568623)

On x86-64 Linux with AES-NI, Bash, GCC, unzip, OpenSSL development headers and libzmq.so.5, run from the repository root. The dependency script checks both published source archives, EMP and the ZeroMQ headers. Network access is needed to fetch dependencies. The three processes require loopback sockets.

```sh
native=experiments/privatecompare/native
bash "$native/fetch.sh"
python -B -m experiments.privatecompare.native.duet_body_bridge --artifact-root "$native" --output /tmp/duet-body.json
```

The build uses the artifact's EMP/OpenSSL implementation for compatible AES-CTR handling. During the full-payload checks, the artifact's default dedicated AES path produced inconsistent data after eviction. The bounded body run used four threads per server and finished in 8.28 seconds. An independent rerun of this repository wrapper finished in 8.07 seconds and recovered the identical byte stream. The SHA-256 of the concatenation of all 432 recovered application rows is in the receipt, allowing replays to compare outputs independently of timings.

Additional full-word fixtures ran on an AMD EPYC 9V74, GCC 14.2, separate working directories and the upstream unoptimized build. In the pure-online variant, 4,095 rows at widths of 896, 1,024 and 2,048 bytes each passed 129 reads and two evictions. Median times for query construction through receipt of both shares were 1.94, 2.62 and 3.07 ms, respectively. The latter two runs overlapped. With the split variant, 79 rows of 128 bytes passed 19 reads and one eviction. Its client also sleeps for 30 seconds between phases. The full-word runner binds to loopback, removes progress output and CPU pinning, and supplies a missing worker return. Transport costs at archive scale are modeled separately. [Raw timing summaries](smoke-test-receipt.txt)

```sh
cd experiments/privatecompare/native
bash build.sh DuetORAM-Online-Version 7 64 96 15959 on-896 896
OMP_NUM_THREADS=4 python run.py on-896 129
```
