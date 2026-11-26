"""Weighted mainnet era projections for fixed-height restore windows.

Run from the repository root with python -m simulations.walletscale.history.
This reports filter payloads, full-block bytes and transaction input/output
counts. These are per-era sample projections except where a filter cohort
has an exact measured total.
"""

import argparse
import csv
from dataclasses import dataclass, fields
from fractions import Fraction
import json
import math
from pathlib import Path

from simulations.walletscale.filters import BIP158_M


HERE = Path(__file__).resolve().parent
CALIBRATION = HERE / "calibration" / "mainnet.json"
STOP_HEIGHT = 965_089
BLOCKS_PER_DAY = 144
AGES = {
    "1_month": 30 * BLOCKS_PER_DAY,
    "1_year": 365 * BLOCKS_PER_DAY,
    "5_years": 1_825 * BLOCKS_PER_DAY,
    "10_years": 3_650 * BLOCKS_PER_DAY,
}
FILTER_COHORTS = (
    (709_656, 799_999),
    (800_000, 849_999),
    (850_000, 899_999),
    (900_000, 912_529),
    (912_530, 949_999),
    (950_000, 960_769),
    (960_770, 965_089),
)
BIP158_P = 19
# N mapped elements contribute N * (P+1) bits and a unary quotient sum
# at most N*M/2**P. Reserve nine bytes for CompactSize and one for rounding.
GCS_BYTES_PER_ELEMENT_MAX = (BIP158_P + 1 + Fraction(BIP158_M, 1 << BIP158_P)) / 8
GCS_OVERHEAD_MAX = 10


@dataclass(frozen=True)
class HistoryRow:
    age: str
    row: str
    start_height: int
    stop_height: int
    blocks: int
    block_era_start: int | None
    block_era_stop: int | None
    block_sample_count: int | None
    full_block_bytes: int
    outputs: int
    non_coinbase_inputs: int
    filter_cohort_start: int | None
    filter_cohort_stop: int | None
    filter_sample_count: int | None
    filter_measured_cohort_bytes: int | None
    filter_payload_lower_bytes: int
    filter_payload_upper_bytes: int
    filter_payload_source: str


def _height_span(row: dict) -> tuple[int, int]:
    return row["first_height"], row["last_height"]


def _contributions(
    eras: list[dict], filter_cohorts: dict[tuple[int, int], dict], start: int, stop: int,
) -> list[tuple[int, int, dict, dict | None]]:
    """Partition by all source boundaries and require full block-era coverage."""
    boundaries = {start, stop + 1}
    for left, right in [_height_span(era) for era in eras] + list(filter_cohorts):
        if start < left <= stop:
            boundaries.add(left)
        if start <= right < stop:
            boundaries.add(right + 1)

    cuts = sorted(boundaries)
    contributions = []
    for left, end in zip(cuts, cuts[1:]):
        right = end - 1
        matching = [era for era in eras if era["first_height"] <= left <= right <= era["last_height"]]
        if len(matching) != 1:
            raise ValueError(f"Missing or ambiguous block calibration for heights {left}–{right}")
        filter_rows = [
            row for (first, last), row in filter_cohorts.items() if first <= left <= right <= last
        ]
        contributions.append((left, right, matching[0], filter_rows[0] if filter_rows else None))
    return contributions


def _era_row(age: str, left: int, right: int, era: dict, filter_row: dict | None) -> HistoryRow:
    count = right - left + 1
    block_samples = era["sample_blocks"]
    outputs = Fraction(era["receive_events"]["total"], block_samples) * count
    inputs = Fraction(era["spend_events"]["total"], block_samples) * count
    block_bytes = Fraction(era["block_bytes"]["total"], block_samples) * count

    filter_start = filter_stop = filter_samples = filter_bytes = None
    if filter_row is None:
        # The projection counts every output and every non-coinbase input.
        # Excluded outputs and duplicate scripts can only lower the element count.
        low = count
        high = math.ceil(GCS_OVERHEAD_MAX * count + GCS_BYTES_PER_ELEMENT_MAX * (outputs + inputs))
        source = "conditional envelope at sampled input/output means"
    else:
        filter_start, filter_stop = _height_span(filter_row)
        filter_samples = filter_row["measured_blocks"]
        filter_bytes = filter_row["basic_filter_bytes"]["total"]
        if filter_samples != filter_stop - filter_start + 1:
            raise ValueError(f"Filter cohort {filter_start}–{filter_stop} is incomplete")
        projection = Fraction(filter_bytes * count, filter_samples)
        low, high = math.floor(projection), math.ceil(projection)
        source = "measured cohort total" if count == filter_samples else "measured cohort mean projected over overlap"

    era_start, era_stop = _height_span(era)
    return HistoryRow(
        age, "era", left, right, count, era_start, era_stop, block_samples,
        round(block_bytes), round(outputs), round(inputs),
        filter_start, filter_stop, filter_samples, filter_bytes, low, high, source,
    )


def project(calibration: dict) -> list[HistoryRow]:
    source_filters = {_height_span(row): row for row in calibration["filters"]}
    # The source also publishes overlapping aggregates. Use disjoint cohorts.
    filter_cohorts = {span: source_filters[span] for span in FILTER_COHORTS}
    rows = []
    for age, blocks in AGES.items():
        start = STOP_HEIGHT - blocks + 1
        parts = [
            _era_row(age, left, right, era, filter_row)
            for left, right, era, filter_row
            in _contributions(calibration["blocks"], filter_cohorts, start, STOP_HEIGHT)
        ]
        rows.append(HistoryRow(
            age, "total", start, STOP_HEIGHT, blocks, None, None, None,
            sum(row.full_block_bytes for row in parts),
            sum(row.outputs for row in parts),
            sum(row.non_coinbase_inputs for row in parts),
            None, None, None, None,
            sum(row.filter_payload_lower_bytes for row in parts),
            sum(row.filter_payload_upper_bytes for row in parts),
            "sum of era contributions",
        ))
        rows.extend(parts)
    return rows


def write(rows: list[HistoryRow], destination: Path) -> None:
    columns = [field.name for field in fields(HistoryRow)]
    with destination.open("w", encoding="utf-8", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=columns, lineterminator="\n")
        writer.writeheader()
        for row in rows:
            writer.writerow(vars(row))


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--calibration", type=Path, default=CALIBRATION)
    parser.add_argument("--output", type=Path, default=HERE / "history.csv")
    args = parser.parse_args()
    with args.calibration.open(encoding="utf-8") as stream:
        calibration = json.load(stream)
    write(project(calibration), args.output)


if __name__ == "__main__":
    main()
