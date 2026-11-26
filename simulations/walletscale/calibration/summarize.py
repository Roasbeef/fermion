"""Summarize pinned Bitcoin mainnet block and filter calibration inputs."""
import argparse
import csv
import hashlib
import json
from pathlib import Path
import statistics

ROOT = Path(__file__).resolve().parent
BLOCK_BANDS = (
    (0, 199_999), (200_000, 399_999), (400_000, 549_999),
    (550_000, 709_655), (709_656, 799_999), (800_000, 899_999),
    (900_000, 977_435),
)
FILTER_BANDS = (
    (709_656, 799_999), (800_000, 849_999), (850_000, 899_999),
    (900_000, 949_999), (950_000, 965_089),
    (900_000, 965_089), (709_656, 965_089), (889_327, 939_326),
    (900_000, 912_529), (912_530, 949_999), (950_000, 960_769),
    (960_770, 965_089),
)
FILTER_SHA256 = "d4c1674288228f1c9fc288b6b067073ecb7400615b765af9b64a0bcf5dd6824b"


def sample_ends(low, high):
    """The centers of 10 equal-width strata, rounded down to a height."""
    return [low + ((2 * i + 1) * (high - low + 1)) // 20 for i in range(10)]


def summarize(values):
    deciles = statistics.quantiles(values, n=10, method="inclusive")
    return {
        "total": sum(values),
        "mean": round(statistics.mean(values), 3),
        "p10": round(deciles[0], 1),
        "median": statistics.median(values),
        "p90": round(deciles[8], 1),
    }


def blocks(path):
    with path.open(newline="") as stream:
        rows = {int(row["height"]): row for row in csv.DictReader(stream)}
    expected = {h for low, high in BLOCK_BANDS for center in sample_ends(low, high)
                for h in range(center - 14, center + 1)}
    if rows.keys() != expected:
        raise ValueError("Block sample differs from the fixed sampling plan")
    for low, high in BLOCK_BANDS:
        band = [row for h, row in rows.items() if low <= h <= high]
        spends = [int(row["spend_events"]) for row in band]
        receives = [int(row["receive_events"]) for row in band]
        yield {
            "first_height": low,
            "last_height": high,
            "sample_blocks": len(band),
            "block_bytes": summarize([int(row["block_bytes"]) for row in band]),
            "transaction_count": summarize([int(row["transaction_count"]) for row in band]),
            "spend_events": summarize(spends),
            "receive_events": summarize(receives),
            "events": summarize([s + r for s, r in zip(spends, receives)]),
        }


def filter_payload_length(length):
    # The Bitcoin Core REST body contains type, block hash and a CompactSize
    # prefix for the full serialized filter. The filter's own count stays in.
    compact_size_ranges = (
        (1, 0, 252), (3, 253, 65_535), (5, 65_536, 2**32 - 1),
        (9, 2**32, 2**64 - 1),
    )
    for prefix, lower, upper in compact_size_ranges:
        payload_length = length - 33 - prefix
        if lower <= payload_length <= upper:
            return payload_length
    raise ValueError(f"Impossible REST frame length: {length}")


def filters(path):
    if hashlib.sha256(path.read_bytes()).hexdigest() != FILTER_SHA256:
        raise ValueError("Unexpected upstream filter data SHA-256")
    with path.open(newline="") as stream:
        rows = {int(row["height"]): int(row["bip158_bytes"]) for row in csv.DictReader(stream)}
    for low, high in FILTER_BANDS:
        values = [filter_payload_length(rows[h]) for h in range(low, high + 1)]
        yield {
            "first_height": low,
            "last_height": high,
            "measured_blocks": len(values),
            "basic_filter_bytes": summarize(values),
        }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--blocks", type=Path, default=ROOT / "blocks.csv")
    parser.add_argument("--filters", type=Path,
                        help="Pinned silentpayments-measurements bip158.csv")
    args = parser.parse_args()
    result = {"blocks": list(blocks(args.blocks))}
    if args.filters:
        result["filters"] = list(filters(args.filters))
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
