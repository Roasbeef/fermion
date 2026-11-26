# Private reads and archive layout

## Executable locator lookup

The two-replica Go reference privately selects a fixed-width directory or page row together with its Merkle path. Binary search plus authenticated neighboring keys establishes absence. A hit requires every page in the committed extent. The 64-bit locator is a value inside a verified event; the physical row number is the private query index. A second endpoint that saw both query shares could recover that index.

In the 36-row fixture, each record is 512 archive bytes plus six 32-byte siblings. A public budget of five directory probes and four page probes sends 1,692 request bytes and receives 14,274 response bytes across both replicas. The fixture obtains 14 events on three pages, proves an absent key and rejects a corrupted response with the same number of requests. These are application-frame bytes for in-process handlers. Cold snapshot distribution, HTTP/TLS, transaction bodies and archive-scale serving are separate costs. [Run the lookup](../cmd/fermion-pir/) · [How verification works](../docs/private-locator-recovery.md)

The pinned upstream YPIR+SP experiment privately recovered one 704-byte proof-carrying directory row, padded to its native 3,584-byte record, from a 2,048-row table. Fermion independently verified the recovered row against the fixture root and rejected a modified sibling. That single read sent 487,424 bytes and received 12,288 bytes. Its parameters and number of reads differ from the complete two-replica lookup above. Archive-scale measurements and a backend decision are still open. [YPIR experiment](../experiments/ypir/) · [Backend selection issue](https://github.com/Roasbeef/fermion/issues/6)

## Whole-wallet comparison

A matched 64-block experiment drives the same wallet lookup against single-server YPIR and two-server XOR and rescans the same script sets using BIP157. Its 4,096-row class needed 55.19 MB of YPIR upload for five unused scripts and 11.04 MB for one heavily reused script. XOR's total locator traffic was 68,816 B for reuse. BIP157 transferred 184,992 B including all matching blocks. The clear body payload and requests add at least 16,000 B to either locator result and reveal the selected transactions. The smaller table, per-round padding, snapshot refresh and peak RSS are in the receipt. [Receipt](../experiments/ypir/wallet-receipt.json) · [Backend decision](../experiments/ypir/README.md) · [BIP157 baseline](../experiments/comparison/README.md)

The larger sweep holds wallet activity fixed while varying lookahead. At one year and 53 dispersed matched blocks, a publicly routed two-server restore plus direct bodies grows from 1.95 MB for one script to 78 MB for 41. With all-shard cover the same workloads cost 9.59 GB and 389 GB. At 10% density concentrating 90% of events on one of 24 scripts exceeds even the 64-page budget in the controlled clustered case. Routing completeness, body privacy and peak per-epoch script history are the remaining deployment questions. The inputs use the filter payload series CORE-BASIC and stratum sample MEMPOOL-BLOCKS. BTC-ADDR is a proxy for normalized addresses. [Results and figure](../simulations/walletscale/) · [Calibration](../simulations/walletscale/calibration/) · [Source catalog](../raw/sources.md)

A matched 41-script comparison covers both the shard and transaction selection. Final-boundary verification plus a two-page budget gives 492 MB for SkrrtPIR at published parameter sets and 1,018 MB for DuetORAM with provisioned client state and amortized evictions. For eleven pages the estimates are 1,009 MB and 2,481 MB. The native DuetORAM fixture recovered 64 transaction bodies with 53 pinned inclusion roots. The SkrrtPIR cost is paper-calibrated and local execution still needs an implementation. [Workload, receipts and privacy assumptions](../experiments/privatecompare/) · [SKRRT and DUET](../raw/sources.md)

## Schemes and evidence

A directory lookup maps a script to authenticated history pages. Body pages group receives and spends across heights and amortize one private query over many transactions. A packed locator saves response bytes, but a clear body request reveals the selected transaction to its archive. Proof-path fetches and public shard selectors can leak the same information. Compare profiles at equal leakage. [Private history RFC](../rfc/0001-private-history.md)

| Candidate | Benchmark role | Published observation or limitation |
| --- | --- | --- |
| YPIR+SP | Baseline for body pages | 32 GiB, 64 KiB record, about 2.2 MiB up and 444 KiB down. The notebook uses this as a sensitivity point |
| Respire | Batched small directory records | 256-byte record in a 256 MB database, 6.1 KB online and 3.9 MB offline. Cold and warm totals differ |
| InsPIRe / ReinsPIRe | Cold clients, archive throughput | Ethereum's account prototype uses two bucket reads and reports 742 KB up plus 24 KB down and a public update stream for its 16 GB database |
| IPIR+SP | Alternative for larger records | Authors report 318,464 bytes against 999,424 bytes in their tuned same-snapshot nullifier comparison. Repeat on a Bitcoin archive and assess its parameter assumptions |
| Pirouette | Uplink-sensitive lookups | Compare its short query with total transfer including setup, response and authentication |
| ZipPIR / ESCAPE | Returning clients | Include server-side per-client state or client hints, setup and snapshot refresh in comparisons |
| Two-server distributed point functions | Independent-operator profile | Both operators must serve the same snapshot and remain non-colluding. Discovery alone does not establish independence |

[YPIR, RESP, INSP, REIN, ETH, IPIR, ZIP, PIRO and ESC](../raw/sources.md)

Bitcoin-specific prior art separates address discovery and body selection. BitcoinPIR's authenticated lookup bins and attested UTXO build give a comparison for current-state queries. A complete historical page index has to preserve fully spent scripts and all intervening events. [BTCPIR and BTCAUTH](../raw/sources.md) · [Proof scope](proofs.md)
