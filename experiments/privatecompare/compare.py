"""Compare both schemes using the same bounded private restore schedule."""
import argparse
import csv
from dataclasses import dataclass
import json
from pathlib import Path

from simulations.walletscale import run
from . import duet, skrrt

HERE = Path(__file__).resolve().parent
WATCHED = 41


@dataclass(frozen=True)
class Stage:
    name: str
    rows_per_batch: int
    repetitions: int


@dataclass(frozen=True)
class Table:
    label: str
    rows: int
    record_bytes: int
    stages: tuple[Stage, ...]


def tables(shards, dirs, page_slots, compact, body_slots):
    result = []
    levels = dirs.bit_length()
    if compact:
        result.append(Table("routing keys", shards * dirs, 64,
                            (Stage("routing", WATCHED, levels),)))
        directory = Stage("authenticated boundaries", 2 * WATCHED, 1)
    else:
        directory = Stage("authenticated directory", WATCHED, levels)
    result.append(Table("authenticated locator records", shards * 4096, 896,
                        (directory, Stage("pages", WATCHED * page_slots, 1))))
    result.append(Table("transaction bodies and Bitcoin proofs", 2016 * 4096 + 1,
                        1024, (Stage("bodies", body_slots, 1),)))
    return result


def compare():
    w = run.generate(365, 1, 0.001, "dispersed", 7)
    layout = run.Layout()
    geometry = run.price_archive(w, WATCHED, w.max_epoch_events(layout.epoch), layout)
    shards, epochs = geometry["shards_per_epoch"], geometry["epochs"]
    dirs = geometry["directory_rows_per_costed_shard"]
    body = json.loads((HERE/"body-oracle.json").read_text())
    peaks = max(body["real_bodies_by_epoch"].values())
    if (epochs, w.transaction_count, w.matched_blocks) != (
            len(body["real_bodies_by_epoch"]), body["unique_bodies_verified"],
            body["synthetic_matched_block_roots"]):
        raise ValueError("Body fixture and wallet schedule disagree")
    with (run.HERE/"results"/"chart.csv").open() as stream:
        control, = [r for r in csv.DictReader(stream) if float(r["age_days"]) == 365
                    and float(r["target_density"]) == 0.001 and int(r["query_scripts"]) == WATCHED]
    p2p = {k: int(control[k]) for k in ("bip157_bytes", "progressive_bytes", "cached_filters_body_bytes")}
    # Everyone receives the same full vector of shard roots. Root pins and
    # a fixed authenticated routing layout are part of the client inputs.
    manifest = epochs * shards * 32
    results = []
    for compact in (False, True):
        for pages in (2, 11):
            model = tables(shards, dirs, pages, compact, 16)
            if w.max_epoch_events(2016) > 6 * pages or peaks > 16:
                raise ValueError("Declared schedule is too small")
            s = skrrt.price(model, epochs)
            d = duet.price(model, epochs)
            results.append(dict(directory="boundaries" if compact else "full", page_slots=pages,
                                skrrt=s, duet=d, skrrt_client_bytes=manifest+s["upload"]+s["download"],
                                duet_pure_amortized_client_bytes=manifest+d["transfer"]["amortized"]["pure"]))
    return dict(epochs=epochs, watched=WATCHED, shards=shards, roots_broadcast_bytes=manifest,
                directory_slots=dirs, directory_rounds=dirs.bit_length(), body_slots=16,
                peak_script_events=w.max_epoch_events(2016), peak_epoch_bodies=peaks,
                controls=p2p, cases=results)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=HERE/"comparison.json")
    args = parser.parse_args()
    args.output.write_text(json.dumps(compare(), indent=2)+"\n")
