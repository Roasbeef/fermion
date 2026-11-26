# Wallet restore replay

For cold restore estimates calibrated to measured backend traffic, see the newer grid of 2,900 scenarios with public routing, all-shard cover, HD lookahead and hot-address capacity. [Wallet-scale study](walletscale/)

Open [wallet-restore.ipynb](wallet-restore.ipynb) or execute it with a Python 3 Jupyter kernel. It embeds the six fixtures and needs no network after installing NumPy, pandas, Matplotlib, ipykernel, nbconvert and Jupyter. To reproduce without changing the checked-in notebook, run from the repository root:

```sh
python -m pip install numpy pandas matplotlib ipykernel nbconvert jupyter
jupyter nbconvert --to notebook --execute simulations/wallet-restore.ipynb --output-dir=/tmp
```

The interval is 889,327 through 939,326 inclusive. Generated watch sets use real mainnet match heights. [Fixture export](../raw/wallet-fixtures.json) · [Upstream extraction, pinned revision](https://github.com/purszki/bitcoin_research_01/tree/9f4b6947c94cbf67d57b1136f0b8ea2a497414ac/light_client_research)

| Profile | Published basic filters + candidate blocks | Modeled progressive | Modeled private script pages |
| --- | ---: | ---: | ---: |
| Ordinary, 24 scripts | 2,544.3 MiB | 2,025.4 MiB | 189.9 MiB |
| Taproot power user, 96 scripts | 11,561.6 MiB | 11,155.6 MiB | 1,095.8 MiB |

The page model charges one physical directory read per watched script, 60 KiB useful in each 64 KiB row, 2 KiB per transaction plus evidence combined, a 0.25 MiB root allowance and the published YPIR+SP communication for a 32 GiB database. Hit blocks approximate transaction multiplicity. The model does not construct proofs or measure archive preprocessing. The six profiles, alternate padding budgets and page-size sensitivities are in the notebook. A 50,000-block result cannot establish a multi-year crossover without an archive-scale measurement.

## Batched SipHash

On x86-64 with AVX2 and GCC, run from the repository root:

```sh
g++ -std=c++17 -O3 -mavx2 -Wall -Wextra -Werror simulations/siphash-batch.cc -o /tmp/fermion-siphash
/tmp/fermion-siphash
```

The harness hashes contiguous 34-byte witness-v1 scripts under the same key per batch, changes the key for each simulated block, and includes loading and packing the lanes. Nine alternating-order trials of 20,000 keys per method yield the median nanoseconds per hash below. It checks the reference 34-byte vector, every output across batch sizes 1 through 97, and a per-trial checksum. Measurements on a shared Intel Xeon Platinum 8573C with GCC 14.2:

| Watched scripts | Scalar ns/hash | Four-lane AVX2 ns/hash | Scalar / AVX2 |
| ---: | ---: | ---: | ---: |
| 1 | 21.32 | 23.05 | 0.93× |
| 4 | 19.61 | 12.52 | 1.57× |
| 24 | 19.23 | 12.03 | 1.60× |
| 96 | 19.39 | 11.95 | 1.62× |

This compares two C++ kernels. Timing excludes script-length bucketing, range reduction, GCS decoding, Fuse lookups, persistence and networking. Measure the complete Go matcher and an ARM64 implementation before selecting a production dispatch threshold. [Source](siphash-batch.cc) · [Interpretation](../wiki/filters.md#simd-opportunities)
