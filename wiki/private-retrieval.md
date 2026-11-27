# Private reads and archive layout

## Executable locator lookup

The two-replica Go reference privately selects a fixed-width directory or page row together with its Merkle path. Binary search plus authenticated neighboring keys establishes absence. A hit requires every page in the committed extent. The 64-bit locator is a value inside a verified event; the physical row number is the private query index. A second endpoint that saw both query shares could recover that index.

In the 36-row fixture, each record is 512 archive bytes plus six 32-byte siblings. A public budget of five directory probes and four page probes sends 1,692 request bytes and receives 14,274 response bytes across both replicas. The fixture obtains 14 events on three pages, proves an absent key and rejects a corrupted response with the same number of requests. These are application-frame bytes for in-process handlers. Cold snapshot distribution, HTTP/TLS, transaction bodies and archive-scale serving are separate costs. [Run the lookup](../cmd/fermion-pir/) · [How verification works](../docs/private-locator-recovery.md)

The pinned upstream YPIR+SP experiment privately recovered one 704-byte proof-carrying directory row, padded to its native 3,584-byte record, from a 2,048-row table. Fermion independently verified the recovered row against the fixture root and rejected a modified sibling. That single read sent 487,424 bytes and received 12,288 bytes. Its parameters and number of reads differ from the complete two-replica lookup above. The matched workloads below closed the first backend decision: BIP157 stays the fallback, XOR is the Go reference and YPIR stays experimental. Archive-scale serving is still unmeasured. [YPIR experiment](../experiments/ypir/) · [Backend selection issue, closed](https://github.com/Roasbeef/fermion/issues/6)

## Whole-wallet comparison

A matched 64-block experiment drives the same wallet lookup against single-server YPIR and two-server XOR and rescans the same script sets using BIP157. Its 4,096-row class needed 55.19 MB of YPIR upload for five unused scripts and 11.04 MB for one heavily reused script. XOR's total locator traffic was 68,816 B for reuse. BIP157 transferred 184,992 B including all matching blocks. The clear body payload and requests add at least 16,000 B to either locator result and reveal the selected transactions. The smaller table, per-round padding, snapshot refresh and peak RSS are in the receipt. [Receipt](../experiments/ypir/wallet-receipt.json) · [Backend decision](../experiments/ypir/README.md) · [BIP157 baseline](../experiments/comparison/README.md)

The larger sweep holds wallet activity fixed while varying lookahead. At one year and 53 dispersed matched blocks, a publicly routed two-server restore plus direct bodies grows from 1.95 MB for one script to 78 MB for 41. With all-shard cover the same workloads cost 9.59 GB and 389 GB. At 10% density, concentrating 90% of events on one of 24 scripts needs 67 pages when hits are dispersed and 158 when they are clustered, so both exceed the 64-page budget. Routing completeness, body privacy and peak per-epoch script history are the remaining deployment questions. The inputs use the filter payload series CORE-BASIC and stratum sample MEMPOOL-BLOCKS. BTC-ADDR is a proxy for normalized addresses. [Results and figure](../simulations/walletscale/) · [Calibration](../simulations/walletscale/calibration/) · [Source catalog](../raw/sources.md)

A matched 41-script comparison covers both the shard and transaction selection. Final-boundary verification plus a two-page budget gives 492 MB for SkrrtPIR at published parameter sets and 1,018 MB for DuetORAM with provisioned client state and amortized evictions. For eleven pages the estimates are 1,009 MB and 2,481 MB. The native DuetORAM fixture recovered 64 transaction bodies with 53 pinned inclusion roots. The SkrrtPIR cost is paper-calibrated and local execution still needs an implementation. [Workload, receipts and privacy assumptions](../experiments/privatecompare/) · [SKRRT and DUET](../raw/sources.md)

## Layout decides the total

The restore totals above come from epoch shards, a sorted directory and one full-length selector or native query per read. A Go experiment holds the wallet fixed and changes the layout. Three hashed candidate slots per script replace the binary search. A distributed point function key of 258 bytes replaces a 131,072-byte selector. A batch code replaces one table scan per read with three table copies scanned once. On 2^20 slots of 256 bytes a 41-script two-replica restore then transfers 0.34 MB and takes 0.28 s of single-core server time, where the selector form transfers 32 MB and takes 12.5 s. The hint-based single-server read transfers 146 MB, of which 117.5 MB is the hint. A wallet acting as its own ORAM client transfers 2.5 GB before its first answer. [Experiment and receipt](../experiments/retrieval/README.md) · [Which families fit and when](retrieval-families.md)

## Schemes and evidence

A directory lookup maps a script to authenticated history pages. Body pages group receives and spends across heights and amortize one private query over many transactions. A packed locator saves response bytes, but a clear body request reveals the selected transaction to its archive. Proof-path fetches and public shard selectors can leak the same information. Compare profiles at equal leakage. [Private history RFC](../rfc/0001-private-history.md)

| Candidate | Client or server state | Published observation or limitation |
| --- | --- | --- |
| YPIR+SP | None | 32 GiB of 64 KiB records: about 2.2 MiB up and 444 KiB down. For 256-byte records at 1 GiB, 686 KiB up and 120 KiB down. Upload grows with the table |
| HintlessPIR | None | 488 KiB up and 1.7 MiB down at 1 GiB, 2.4 MiB and 3.2 MiB at 32 GiB |
| InsPIRe | None | Ethereum's account prototype serves it from a GPU: two bucket reads of 371 KiB up and 12 KiB down each over 16 GiB, plus a per-block update broadcast. Results are unauthenticated |
| ReinsPIRe | None | Abstract claims 5.9 GB/s per core and a verifiable variant. Its byte sizes were not read from the paper |
| IPIR+SP | None | 318,464 bytes against 999,424 for an untuned YPIR+SP on a synthetic nullifier snapshot. The fork's README says its security level is not established |
| SkrrtPIR | None | Stateless batches of 32 or 256 cells of 64 bytes at 1 and 8 GiB. A preprint without public code. No parameter set above 8 GiB |
| Respire | 3.9 MiB of client keys stored at the server | 256-byte records in a 256 MiB database: 4.1 KiB query and 2.0 KiB response. A cold client uploads the keys on every restore, and 0.2–0.4 GB/s makes each read seconds long |
| Pirouette | 0.65–1.2 GiB of client keys stored at the server | A 36-byte query. The key upload rules it out for cold clients |
| ZipPIR | Per-client server precomputation for each future query | 708 KiB query and 181 KiB response at 1 GiB. Returning clients only |
| SimplePIR, DoublePIR, ESCAPE, Piano | Client hint or streamed preprocessing | The hint is 121 MiB at 1 GiB and grows with the table, or the client streams the whole database. Returning clients only |
| Two-server distributed point functions | None | A key of a few hundred bytes per read and one row back from each operator. Both operators must serve the same snapshot and remain non-colluding. Discovery alone does not establish independence |

[YPIR, HINTLESS, INSP, REIN, ETH, IPIR, SKRRT, RESP, PIRO, ZIP, SPIR, ESC, PIANO and BGI](../raw/sources.md) · [Which families fit and when](retrieval-families.md)

Bitcoin-specific prior art separates address discovery and body selection. The 2019 study by Qin and coauthors priced transaction verification through PIR at 33.54 MB against 12.85 MB for BIP37. BitcoinPIR's authenticated lookup bins and attested UTXO build give a comparison for current-state queries, served through two-server, single-server, hint-based and enclave backends behind one padded schedule. A complete historical page index has to preserve fully spent scripts and all intervening events. [BTCPIR and BTCAUTH](../raw/sources.md) · [Proof scope](proofs.md)
