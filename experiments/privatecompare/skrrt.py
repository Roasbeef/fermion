"""Price stripe layouts using only the authors' four published 64-byte shapes."""
from dataclasses import dataclass


@dataclass(frozen=True)
class Shape:
    rows: int
    batch: int
    up: int
    down: int
    server_seconds: float
    prep_seconds: int


# Reconstructed from Appendix C, Tables 5 and 7. These include the keys,
# exclude transport and short seeds, and match the paper's 0.1 KB precision.
PAPER = (
    Shape(2**24, 32, 304128, 61440, 27.0, 41),
    Shape(2**24, 256, 595456, 258048, 57.6, 33),
    Shape(2**27, 32, 308736, 61440, 165.8, 323),
    Shape(2**27, 256, 628736, 282624, 158.4, 263),
)


def ceildiv(a, b):
    return (a + b - 1) // b


def batch_plan(targets, capacity):
    small, large = [p for p in PAPER if p.rows == capacity]
    candidates = []
    for n_large in range(ceildiv(targets, large.batch) + 1):
        n_small = ceildiv(max(0, targets - n_large * large.batch), small.batch)
        up = n_small * small.up + n_large * large.up
        down = n_small * small.down + n_large * large.down
        seconds = n_small * small.server_seconds + n_large * large.server_seconds
        candidates.append((up + down, seconds, up, down, n_small, n_large))
    return min(candidates)


def stripe_table(table):
    """Store a stripe of 64-byte columns for *all* rows in each database.

    Every query touches every stripe, including misses and dummies. N rows
    times c columns use N*c physical 64-byte entries. Layout stays fixed over
    all phases. The DP minimizes bytes within this family of published shapes.
    """
    columns = ceildiv(table.record_bytes, 64)
    best = [(0, [])] + [None] * columns
    for count in range(1, columns + 1):
        candidates = []
        for width in range(1, count + 1):
            prev = best[count - width]
            if prev is None:
                continue
            for cap in sorted({p.rows for p in PAPER}):
                if table.rows * width > cap:
                    continue
                stages = []
                total = 0
                for stage in table.stages:
                    targets = width * stage.rows_per_batch
                    size, sec, up, down, small, large = batch_plan(targets, cap)
                    total += size * stage.repetitions
                    stages.append(dict(stage=stage.name, repetitions=stage.repetitions,
                                       targets=targets, batches32=small, batches256=large,
                                       up=up, down=down, paper_answer_seconds=sec))
                stripe = dict(columns=width, paper_rows=cap, stages=stages)
                candidates.append((prev[0] + total, prev[1] + [stripe]))
        if candidates:
            best[count] = min(candidates, key=lambda item: (item[0], len(item[1])))
    if best[-1] is None:
        raise ValueError("No published shape can cover this row domain")
    return best[-1][1]


def price(tables, epochs):
    up = down = batches = 0
    seconds = 0.0
    prep = raw_bytes = 0
    layouts = {}
    for table in tables:
        stripes = stripe_table(table)
        layouts[table.label] = stripes
        for stripe in stripes:
            raw_bytes += stripe["paper_rows"] * 64 * epochs
            for p in PAPER:
                if p.rows == stripe["paper_rows"] and any(
                    s[f"batches{p.batch}"] for s in stripe["stages"]
                ):
                    prep += epochs * p.prep_seconds
            for s in stripe["stages"]:
                repeat = s["repetitions"] * epochs
                up += s["up"] * repeat
                down += s["down"] * repeat
                batches += (s["batches32"] + s["batches256"]) * repeat
                seconds += s["paper_answer_seconds"] * repeat
    return dict(upload=up, download=down, batches=batches, table_plans=layouts,
                paper_answer_seconds_sum=round(seconds, 1),
                paper_server_preprocess_seconds_sum=prep, raw_striped_database_bytes=raw_bytes)


def physical_indices(logical_index, logical_rows, stripe_columns):
    """Map one logical row to private 64-byte cells within a column stripe."""
    if not 0 <= logical_index < logical_rows or stripe_columns < 1:
        raise ValueError("Invalid stripe coordinate")
    return tuple(column * logical_rows + logical_index for column in range(stripe_columns))
