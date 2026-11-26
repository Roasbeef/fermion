# Source catalog

The identifiers below are stable citations. For a moving landing page the observation date is 2026-11-25. The Neutrino revision, benchmark inputs, papers and wiki pattern have explicit version anchors where available. The checked-in fixture is a derived research input containing height gaps and aggregate costs. Use the upstream dataset to reconstruct the original scenarios.

| ID | Source and locator | What to read |
| --- | --- | --- |
| CGKS | [Chor, Goldreich, Kushilevitz and Sudan, Private Information Retrieval](https://www.wisdom.weizmann.ac.il/~/oded/p_pir.html) | Replicated-database threat model. The Go reference uses a full-length random selector mask and does not claim the paper's sublinear communication bounds. |
| LOOM-EXEC | [Loom execution guide, d6e3551](https://github.com/Roasbeef/loom/blob/d6e3551a1c440cde8a3de5877fbf12badb84065b/docs/execution.md) | One integration owner, disjoint implementation work, independent verification and a rewritten handoff |
| B157 | [Client-side block filtering](https://bips.dev/157/) | Filter-header chain, checkpoint messages, dispute handling and block requests |
| B158 | [Compact block filters](https://bips.dev/158/) | Script coverage, block key, range mapping, Golomb–Rice encoding |
| B141 | [Segregated witness](https://bips.dev/141/) | Witness Merkle root, reserved value and coinbase commitment |
| NEU | [Neutrino, 12dd53b](https://github.com/lightninglabs/neutrino/tree/12dd53b6a09a910bcc92f1d1882fcd2f63301ca8) | Rescan cursor and filter authentication |
| RANGE | [Delving Bitcoin block-range RFC](https://delvingbitcoin.org/t/rfc-block-range-filters-a-k-a-hierarchical-filters/2735) | Sparse single-script simulation and its limits |
| FUSE | [Delving Bitcoin Binary Fuse discussion](https://delvingbitcoin.org/t/binary-fuse-filters-as-an-alternative-to-bip-158-gcs/2428) | Alternative codecs, CPU and hierarchical privacy |
| FIX | [Pinned fixtures and benchmark](https://github.com/purszki/bitcoin_research_01/tree/9f4b6947c94cbf67d57b1136f0b8ea2a497414ac/light_client_research) | Compare wallet_use_cases with the Raspberry Pi 5 result file |
| GCS | [Pieter Wuille, minimizing Golomb-coded sets](https://wuille.net/posts/minimizing-golomb-filters/) | Encoded length at a given false-positive budget |
| BULK | [block-dn](https://github.com/guggero/block-dn) | Public chain data distribution |
| YPIR | [Menon and Wu, USENIX Security 2024](https://www.usenix.org/system/files/usenixsecurity24-menon.pdf) | Table 5, large-record YPIR+SP. Include upload and download |
| RESP | [Respire, ePrint 2024/1165](https://eprint.iacr.org/2024/1165) | Table 1, online and offline traffic, single-client batches |
| INSP | [InsPIRe, ePrint 2025/1352](https://eprint.iacr.org/2025/1352) | Server preprocessing and packing |
| REIN | [ReinsPIRe, ePrint 2026/1934](https://eprint.iacr.org/2026/1934) | Throughput and verifiable PIR variant |
| IPIR | [IPIR+SP](https://github.com/valargroup/ipir-sp) | September 2026 comparisons on nullifier snapshots, implementation and parameter caveats |
| ETH | [Ethereum Foundation wallet private reads](https://reads.ethereum.foundation/projects/pir/wallets/) | September prototype, two candidate buckets per lookup |
| ZIP | [ZipPIR, USENIX Security 2026](https://www.usenix.org/conference/usenixsecurity26/presentation/mahdavi) | Server-side per-client storage and setup tradeoffs |
| ESC | [ESCAPE, ePrint 2026/2033](https://eprint.iacr.org/2026/2033) | Sublinear repeated reads with offline state |
| BTCPIR | [Applying PIR to lightweight Bitcoin clients](https://discovery.ucl.ac.uk/id/eprint/10182338/) | Address, block-position and body databases |
| BTCAUTH | [BitcoinPIR snapshot authenticity](https://docs.bitcoinpir.org/database-authenticity/) | Attested MuHash build and committed lookup bins |
| ZS | [ZeroSync header-chain demo](https://zerosync.org/demo/) | Header proof scope and verification |
| GOZK | [Go zkVM](https://github.com/roasbeef/go-zkvm) and [recursive receipt experiment](https://github.com/Roasbeef/bip32-pq-zkp/blob/main/docs/batch-aggregation.md) | Go guest and observed receipt sizes on a different workload |
| BSP | [BinarySpartan, Setty and collaborators](https://www.microsoft.com/en-us/research/publication/binaryspartan-spartan-over-binary-fields/) | Binary-field proving candidate |
| UTX | [Utreexo releases](https://delvingbitcoin.org/t/new-utreexo-releases/2371) | UTXO membership, accumulator and update considerations |
| BOLT7 | [Lightning routing gossip](https://github.com/lightning/bolts/blob/master/07-routing-gossip.md) | Channel signatures, funding script and public announcements |
| WIKI | [Karpathy's LLM Wiki, ac46de1](https://gist.githubusercontent.com/karpathy/442a6bf555914893e9891c11519de94f/raw/ac46de1ad27f92b28ac95459c782c07f6b8c964a/llm-wiki.md) | Source, schema, maintained synthesis, index and log |
| ARCH | [beefstack architecture conventions, 3b92c36](https://github.com/Roasbeef/beefstack/tree/3b92c36242cc512d5f8de012ed6341ade938aa44/skills/arch-doc) | Ownership, anchored flows and verification |
| MAG | [Magnetar, Microsoft Research, October 2026](https://www.microsoft.com/en-us/research/publication/magnetar-high-speed-post-quantumrv64-zkvm-from-standard-hashes/) | RV64I proving and BinarySpartan, for a workload-specific comparison |
| PIRO | [Pirouette, PoPETs 2026](https://petsymposium.org/popets/2026/popets-2026-0045.php) | Query compression, response expansion and setup |
| FUSE-BENCH | [Csaba Purszki, light-client block filter research](https://purszki.github.io/bitcoin_research_01/) | Tables for flat and hierarchical filters on desktop and Pi 5, filter-plus-block bytes, skipped blocks and privacy caveats. Accessed 2026-11-25 |
| SIP | [SipHash reference implementation](https://github.com/veorq/SipHash) and [64-bit test vectors](https://github.com/aead/siphash/blob/v1.0.1/siphash_test.go) | SipHash-2-4 reference semantics and the 34-byte known answer |
| YPIR-IMPL | [Menon and Wu, YPIR artifact](https://github.com/menonsamir/ypir) | AVX-512 requirement for the published implementation and record-size benchmark inputs. Accessed 2026-11-25 |
| CORE-BASIC | [Silent Payments Measurements, Bitcoin Core v31.1 filter lengths at 9cbdbcb8](https://github.com/bitsagarob/silentpayments-measurements/blob/9cbdbcb84914e5cf39872842ac4eedcbff1b1aca/PROVENANCE.md) | Per-height mainnet REST body sizes from 709,656–965,089. Strip the outer fields for BIP158 payload. [Reproduction and hash](../simulations/walletscale/calibration/) |
| MEMPOOL-BLOCKS | [Mempool REST block summaries](https://mempool.space/docs/api/rest#get-blocks-v1) and [field extraction at eaa0f321](https://github.com/mempool/mempool/blob/eaa0f3211d289d803385a7bcca3c2059f319f87a/backend/src/api/blocks.ts) | Serialized sizes and input/output counts for 1,050 pinned block hashes across seven historical bands. Sampled 2026-11-25. [Sample](../simulations/walletscale/calibration/blocks.csv) |
| BTC-ADDR | [Maketo new and cumulative addresses](https://maketo.com/bitcoin/new-addresses) | Normalized address stock and dated differences as of 2026-11-24. Exact distinct archive scripts per epoch remain unmeasured. [Recorded points](../simulations/walletscale/calibration/) |
| SKRRT | [Lee and Son, SkrrtPIR, ePrint 2026/2385](https://eprint.iacr.org/2026/2385) | Tables 3 and 5–7 give the 64-byte database shapes, preprocessing, batch answer time and communication, including keys. Accessed 2026-11-26. [Wallet pricing](../experiments/privatecompare/skrrt.py) |
| DUET | [Li et al., USENIX Security 2026](https://www.usenix.org/conference/usenixsecurity26/presentation/li-feng) · [Published artifact, DOI 10.5281/zenodo.20568623](https://doi.org/10.5281/zenodo.20568623) | Section 2 and artifact variants give client state, setup, read, write-back and eviction behavior. Both source archives pinned and tested 2026-11-26. [Native evidence](../experiments/privatecompare/native/) |
