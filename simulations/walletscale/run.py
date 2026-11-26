"""Run the calibrated wallet rescan simulation. All transfer fields are bytes."""
import argparse
import csv
import gzip
import io
import json
import math
from dataclasses import asdict, dataclass, replace
from pathlib import Path

if __package__:
    from . import filters, pir, wallet
else:
    import filters
    import pir
    import wallet

HERE = Path(__file__).resolve().parent
DAYS = (30, 365, 1825, 3650)
ACTIVE = (0, 1, 8, 24, 96, 256, 1024)
DENSITIES = (0.0001, 0.001, 0.01, 0.1)
GAPS = (0, 5, 20, 100, 500)
SEEDS = (7, 29, 101)
END = 939326


@dataclass(frozen=True)
class Layout:
    epoch: int = 2016
    page_slots: int = 11
    keys_per_block: int = 4000
    events_per_block: int = 17400
    tx_bytes: int = 250
    branch_depth: int = 12
    manifest_bytes: int = 256
    filter_payload: float = filters.MAINNET_FILTER_BYTES
    block_payload: float = 1536050
    range_ratio: float = 0.8
    range_proof: int = 96


def body_bytes(w, o):
    # Compact evidence profile: block ID/tx position, length, stripped tx, branch.
    return w.transaction_count * (36 + 4 + o.tx_bytes + 32 * o.branch_depth)


def price_archive(w, scripts, peak, o):
    return pir.model_wallet(
        first_height=w.start_height, last_height=w.start_height + w.blocks - 1,
        epoch_blocks=o.epoch, scripts=scripts, directory_rows=o.epoch * o.keys_per_block,
        archive_events=o.epoch * o.events_per_block, page_budget=o.page_slots,
        max_wallet_events_per_epoch=peak,
    )


def descriptor_bytes(shards, o):
    # One pinned root per epoch, plus a descriptor request, reply and sibling hashes.
    return 32 + o.manifest_bytes + 32 * (shards - 1).bit_length()


def measure(w, scripts, gap, label, seed, peak, o):
    params = w.start_height, w.blocks, scripts, w.matched_heights
    basic = filters.bip157(*params, filter_bytes_per_block=o.filter_payload,
                           block_bytes=o.block_payload)
    stage = filters.progressive(*params, baseline=basic, filter_bytes_per_block=o.filter_payload)
    range_count = math.ceil((w.start_height % 16 + w.blocks) / 16)
    union = filters.range_prefilter(
        *params, range_blocks=16, range_size_ratio=o.range_ratio,
        proof_bytes=range_count * o.range_proof, filter_bytes_per_block=o.filter_payload,
        block_bytes=o.block_payload,
    )
    p = price_archive(w, scripts, peak, o)
    if p["status"] not in ("projected", "page_budget_exceeded"):
        raise ValueError(f"unexpected geometry: {p}")
    shards = p["shards_per_epoch"]
    desc = descriptor_bytes(shards, o)
    manifests = p["epochs"] * min(shards, scripts) * desc
    all_manifests = p["epochs"] * shards * desc
    bodies = body_bytes(w, o)
    full_blocks = round(w.matched_blocks * (85 + o.block_payload))
    row = dict(scenario=label, age_days=round(w.blocks / 144, 4), blocks=w.blocks,
               start_height=w.start_height, active_scripts=w.active_scripts, gap=gap,
               query_scripts=scripts, distribution=w.distribution, seed=seed,
               target_density=w.target_hit_density, hit_blocks=w.matched_blocks,
               hit_density=round(w.realized_hit_density, 8), events=w.event_count,
               transactions=w.transaction_count, epoch_blocks=o.epoch, epochs=p["epochs"],
               page_slots=o.page_slots, max_events_per_script_epoch=peak,
               shards_per_epoch=shards, shard_rows=p["logical_rows_per_costed_shard"],
               status="served" if p["complete"] else "unserved", reads=p["reads"],
               manifest_allowance=manifests, clear_body_bytes=bodies, full_body_bytes=full_blocks,
               bip157_bytes=round(basic.total_bytes), expected_false_blocks=round(basic.false_positive_blocks, 3),
               progressive_bytes=round(stage.total_bytes), range16_bytes=round(union.total_bytes),
               cached_filters_body_bytes=round(basic.candidate_block_bytes + 85 * basic.candidate_blocks))
    for name in ("xor", "ypir"):
        cost = p[name]
        locator = cost["total_bytes"]
        row[name+"_locator_up"] = cost["upload_bytes"]
        row[name+"_locator_down"] = cost["download_bytes"]
        row[name+"_server_scan"] = cost["server_scan_bytes"]
        for field, total in (("public_body_bytes", locator + manifests + bodies),
                             ("public_blocks_bytes", locator + manifests + full_blocks),
                             ("allshards_blocks_bytes", locator * shards + all_manifests + full_blocks),
                             ("allshards_body_bytes", locator * shards + all_manifests + bodies)):
            row[name+"_"+field] = total if p["complete"] else None
    return row


def generate(days, active, density, distribution, seed):
    count = days * 144
    return wallet.generate(blocks=count, start_height=END-count+1, active_scripts=active,
                           mode="targeted", targeted_queries=max(1,active), hit_density=density,
                           distribution=distribution, seed=seed)


def sweep():
    o = Layout()
    rows, chart = [], []
    for days in DAYS:
        for active in ACTIVE:
            for density in DENSITIES if active else (0.0,):
                for distribution in ("dispersed", "clustered") if active else ("dispersed",):
                    for seed in SEEDS if active else SEEDS[:1]:
                        w = generate(days, active, density, distribution, seed)
                        peak = w.max_epoch_events(o.epoch)
                        # Preserve the same activity as unused receive/change lookahead changes.
                        for gap in GAPS:
                            scripts = active + 2*gap if gap else max(1, active)
                            row = measure(w, scripts, gap, "hd" if gap else "known", seed, peak, o)
                            rows.append(row)
                            if active == 1 and distribution == "dispersed" and seed == SEEDS[0]:
                                chart.append(row)
    return rows, chart


def traces():
    rows = []
    fixtures = filters.load_fixtures()
    for seed in SEEDS:
        for name, w in wallet.replay_fixtures(seed=seed).items():
            trace = fixtures[name]
            observed = trace.observed_cost()
            profile = Layout(block_payload=trace.mean_candidate_block_bytes)
            observed_stage = filters.progressive(w.start_height, w.blocks, w.query_scripts,
                                                 w.matched_heights, baseline=observed)
            for epoch, slots in [(64, 11), (2016, 11), (2016, 64), (2016, 128), (13104, 64)]:
                o = replace(profile, epoch=epoch, page_slots=slots)
                row = measure(w, w.query_scripts, "", name, seed, w.max_epoch_events(epoch), o)
                row["observed_filter_and_block_payload"] = round(observed.total_bytes)
                row["progressive_using_observed_candidates"] = round(observed_stage.total_bytes)
                rows.append(row)
    return rows


def sensitivity():
    rows = []
    for density in (0, 0.001, 0.01, 0.1):
        active = int(density > 0)
        w = generate(365, active, density, "dispersed", 7)
        for label, o in [
            ("central", Layout()), ("64-block epochs", Layout(epoch=64)),
            ("13104-block epochs", Layout(epoch=13104)), ("64 page slots", Layout(page_slots=64)),
            ("2 page slots", Layout(page_slots=2)), ("fewer archive keys", Layout(keys_per_block=2000)),
            ("more archive keys", Layout(keys_per_block=8000)), ("small blocks", Layout(block_payload=100000)),
            ("larger stripped transactions", Layout(tx_bytes=1000)),
            ("range payload 50%", Layout(range_ratio=0.5)),
            ("range payload 100%", Layout(range_ratio=1.0)),
        ]:
            for total in (1, 41, 136):
                rows.append(measure(w, total, "", label, 7, w.max_epoch_events(o.epoch), o))
    return rows


def lookup_thresholds(w, layout, filter_mean, true_block_mean, false_block_mean):
    """Hold hits fixed, adding unused scripts until a routed restore costs more."""
    peak = w.max_epoch_events(layout.epoch)
    archive = price_archive(w, 1, peak, layout)
    result = dict(max_events_per_script_epoch=peak, served=archive["complete"],
                  xor_max_scripts=None, ypir_max_scripts=None)
    if not archive["complete"]:
        return result

    base = filters.bip157(w.start_height, w.blocks, 1, w.matched_heights,
                          filter_bytes_per_block=filter_mean, block_bytes=true_block_mean,
                          false_positive_block_bytes=false_block_mean)
    false_block_wire = false_block_mean + filters.BLOCK_REQUEST_BYTES + filters.V1_ENVELOPE
    fixed_bytes = base.total_bytes - base.false_positive_blocks * false_block_wire
    uncovered = w.blocks - w.matched_blocks
    shards = archive["shards_per_epoch"]
    descriptor = archive["epochs"] * descriptor_bytes(shards, layout)
    bodies = body_bytes(w, layout)

    for name in ("xor", "ypir"):
        locator = archive[name]["total_bytes"]
        # Marginal filter traffic is greatest at zero scripts. This bound
        # guarantees that the two cost curves have at most one crossing.
        assert locator >= uncovered * false_block_wire / filters.BIP158_M

        def wins(q):
            false_hits = uncovered * filters.false_positive_probability(q)
            public_cost = locator * q + descriptor * min(q, shards) + bodies
            return public_cost < fixed_bytes + false_hits * false_block_wire

        low, high = 0, 1
        while wins(high):
            low, high = high, high * 2
        while high - low > 1:
            mid = (high + low) // 2
            if wins(mid):
                low = mid
            else:
                high = mid
        result[name + "_max_scripts"] = low
    return result


def thresholds():
    rows = []
    layout = Layout()
    for days in DAYS:
        for density in (0.0, *DENSITIES):
            for arrangement in ("dispersed", "clustered") if density else ("dispersed",):
                w = generate(days, int(density > 0), density, arrangement, 7)
                result = lookup_thresholds(w, layout, layout.filter_payload,
                                           layout.block_payload, layout.block_payload)
                rows.append(dict(age_days=days, target_density=density,
                                 distribution=arrangement, hit_blocks=w.matched_blocks,
                                 transactions=w.transaction_count, **result))
    return rows


def write_csv(path, rows):
    def write(f):
        writer = csv.DictWriter(f, fieldnames=list(rows[0]), lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)
    if path.suffix == ".gz":
        with path.open("wb") as raw, gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as gz:
            with io.TextIOWrapper(gz, encoding="utf-8", newline="") as f:
                write(f)
    else:
        with path.open("w", newline="", encoding="utf-8") as f:
            write(f)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, default=HERE/"results")
    out = parser.parse_args().out
    out.mkdir(parents=True, exist_ok=True)
    write_csv(out/"calibration.csv", pir.calibrate())
    rows, chart = sweep()
    write_csv(out/"sweep.csv.gz", rows)
    write_csv(out/"chart.csv", chart)
    write_csv(out/"traces.csv", traces())
    write_csv(out/"sensitivity.csv", sensitivity())
    write_csv(out/"thresholds.csv", thresholds())
    (out/"parameters.json").write_text(json.dumps(asdict(Layout()), indent=2)+"\n")
    print(f"{len(rows):,} sweep rows, {len(chart)} chart cells")


if __name__ == "__main__":
    main()
