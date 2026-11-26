# Decisions and experiments

| Status | Decision or question | Revisit when |
| --- | --- | --- |
| Implemented reference | Pinned sorted directory and private proof-carrying locator pages with two independently operated replicas | Test actual block-derived extraction in [#5](https://github.com/Roasbeef/fermion/issues/5) and compare the single-server backend under measured parameters in [#6](https://github.com/Roasbeef/fermion/issues/6). [Reference](../docs/private-locator-recovery.md) |
| Design choice | Follow the live tip with ordinary P2P filters | A competing design beats its cost at equal privacy for a short live tail |
| Design choice | Preserve private selection through body and proof retrieval | An application explicitly chooses locator-only discovery and accepts its leakage |
| Open | Physical bucket fan-out and cost at archive scale | A deterministic placement has been built on all scripts, including empty lookahead probes and heavy hitters |
| Open | Best PIR suite and page size | Cold and warm HD restores, repeated addresses and a large watch-only fixture have measured uplink, downlink, server CPU and tail latency |
| Open | Header proof system and index proving budget | Receipt and witness benchmarks include SHA256d, prevout resolution, retarget boundaries and reorg rollback |
| Open | Range size, per-block cascade and SIMD crossover | Compare GCS, flat Fuse, Fuse8→GCS and range-plus-leaf variants on identical watch sets. Record total authenticated bytes, p95 scan time, ARM energy, server build time and setup costs. [Benchmark evidence](filters.md#two-ways-to-combine-filters) |
| Open | Filter object wire encoding and negotiation | Two implementations agree on bytes, error cases and authenticated negative vectors |

The [replay](../simulations/README.md) measures which input assumptions matter. A real archive experiment should publish the fixture revision, root, suite parameters, setup cost, database sizes including replication, public shard policy, hit/miss counts, proof sizes and server hardware. The primary comparison is the 24-script and reused-address workloads at equal privacy budgets.
