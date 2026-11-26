"""Vary script reuse and the time span while holding wallet activity fixed.

Run from the repository root with python simulations/walletscale/skew.py.
Skew preserves each matched height and each transaction's event count.
Lifetime cases preserve the transactions and event-to-script assignments
while stretching the hit heights across the window or keeping them in the
last 30 days. Wallet-only shard counts use synthetic SHA256 range routing.
Archive page fit comes from the largest script history in a single epoch.
"""

import argparse
from collections import Counter
from dataclasses import replace
import hashlib
import math
from pathlib import Path
import random

if __package__:
    from . import run
    from .pir import EVENTS_PER_PAGE
    from .wallet import Transaction, Wallet, generate
else:
    import run
    from pir import EVENTS_PER_PAGE
    from wallet import Transaction, Wallet, generate


ACTIVE = 24
GAP = 20
SEED = 7
FOCUSED_SCRIPT = 0
HERE = Path(__file__).resolve().parent


def baseline(days: int, density: float, distribution: str) -> Wallet:
    blocks = days * 144
    return generate(
        blocks=blocks, start_height=run.END - blocks + 1,
        active_scripts=ACTIVE, hit_density=density, seed=SEED,
        distribution=distribution, receive_gap=GAP, change_gap=GAP,
    )


def assign_scripts(base: Wallet, focused_share: float | None) -> Wallet:
    """Allocate an exact event budget per script and shuffle over existing events."""
    scripts = [*range(base.receive_active), *range(
        base.receive_queries, base.receive_queries + base.change_active
    )]
    events = base.event_count
    if focused_share is not None:
        focused_events = math.floor(events * focused_share + 0.5)
        scripts.remove(FOCUSED_SCRIPT)
        if focused_events < 1 or events - focused_events < len(scripts):
            raise ValueError("Focused share and total events must activate every script")
        events -= focused_events
    each, extra = divmod(events, len(scripts))
    assignments = []
    for index, script in enumerate(scripts):
        assignments.extend([script] * (each + (index < extra)))
    if focused_share is not None:
        assignments.extend([FOCUSED_SCRIPT] * focused_events)
    random.Random(SEED).shuffle(assignments)

    cursor = 0
    transactions = []
    for tx in base.transactions:
        total = sum(count for _, count in tx.script_events)
        counts = Counter(assignments[cursor:cursor + total])
        transactions.append(Transaction(tx.height, tuple(sorted(counts.items()))))
        cursor += total
    return replace(base, transactions=tuple(transactions))


def lifetime(base: Wallet, days: int, active_days: int) -> Wallet:
    """Relocate every matched block and its transactions to a fixed-size hit set."""
    sampled = baseline(active_days, base.matched_blocks / (active_days * 144), base.distribution)
    by_height = dict(zip(base.matched_heights, sampled.matched_heights, strict=True))
    tx = tuple(replace(transaction, height=by_height[transaction.height]) for transaction in base.transactions)
    blocks = days * 144
    return replace(
        base, blocks=blocks, start_height=run.END - blocks + 1,
        target_hit_density=None, matched_heights=sampled.matched_heights, transactions=tx,
    )


def price(w: Wallet, scenario: str, share: float | None, activity_days: int) -> list[dict]:
    layout = run.Layout()
    epochs = w.epoch_counts(layout.epoch)
    totals: Counter[int] = Counter()
    for (script, _), values in epochs.items():
        totals[script] += values.events
    peak = max(values.events for values in epochs.values())

    rows = []
    for page_slots in (11, 64):
        cost = run.measure(
            w, w.query_scripts, GAP, scenario, SEED, peak, replace(layout, page_slots=page_slots),
        )
        shards = cost["shards_per_epoch"]
        routing = {
            script: int.from_bytes(hashlib.sha256(str(script).encode()).digest(), "big") * shards >> 256
            for script in totals
        }
        shard_counts: Counter[tuple[int, int]] = Counter()
        for (script, epoch), values in epochs.items():
            shard_counts[routing[script], epoch] += values.events
        rows.append({
            "scenario": scenario,
            "age_days": int(cost["age_days"]),
            "activity_days": activity_days,
            "distribution": w.distribution,
            "seed": SEED,
            "active_scripts": w.active_scripts,
            "receive_queries": w.receive_queries,
            "change_queries": w.change_queries,
            "query_scripts": w.query_scripts,
            "start_height": w.start_height,
            "end_height": w.start_height + w.blocks - 1,
            "blocks": w.blocks,
            "matched_blocks": w.matched_blocks,
            "realized_hit_density": format(w.realized_hit_density, ".9f"),
            "wallet_transactions": w.transaction_count,
            "wallet_events": w.event_count,
            "focused_script_target_share": share,
            "focused_script_realized_share": format(totals[FOCUSED_SCRIPT] / w.event_count, ".9f"),
            "hottest_script_realized_share": format(max(totals.values()) / w.event_count, ".9f"),
            "epoch_blocks": layout.epoch,
            "shards_per_epoch": shards,
            "peak_wallet_events_in_one_shard_epoch": max(shard_counts.values()),
            "peak_events_in_one_script_epoch": peak,
            "peak_pages_in_one_script_epoch": math.ceil(peak / EVENTS_PER_PAGE),
            "page_slots": page_slots,
            "status": cost["status"],
            "bip157_bytes": cost["bip157_bytes"],
            "xor_public_blocks_bytes": cost["xor_public_blocks_bytes"],
            "ypir_public_blocks_bytes": cost["ypir_public_blocks_bytes"],
            "xor_public_body_bytes": cost["xor_public_body_bytes"],
            "ypir_public_body_bytes": cost["ypir_public_body_bytes"],
            "xor_allshards_blocks_bytes": cost["xor_allshards_blocks_bytes"],
            "ypir_allshards_blocks_bytes": cost["ypir_allshards_blocks_bytes"],
        })
    return rows


def sweep() -> list[dict]:
    rows = []
    for distribution in ("dispersed", "clustered"):
        for density in (0.01, 0.10):
            base = baseline(365, density, distribution)
            for share in (None, 0.01, 0.25, 0.50, 0.90):
                label = "uniform" if share is None else "focused_script"
                rows.extend(price(assign_scripts(base, share), label, share, 365))

        fixed = assign_scripts(baseline(365, 0.01, distribution), 0.90)
        for days in run.DAYS:
            rows.extend(price(lifetime(fixed, days, days), "fixed_activity_spread", 0.90, days))
            rows.extend(price(lifetime(fixed, days, 30), "fixed_activity_recent", 0.90, 30))
    return rows


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=HERE / "skew.csv")
    args = parser.parse_args()
    run.write_csv(args.output, sweep())


if __name__ == "__main__":
    main()
