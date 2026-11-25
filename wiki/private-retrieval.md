# Private reads and archive layout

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
