"""Deterministic wallet workloads and replay of the checked-in wallet fixture."""

from dataclasses import dataclass
from itertools import accumulate
import json
import math
from pathlib import Path
import random


FIXTURE_START = 889_327
FIXTURE_BLOCKS = 50_000
FIXTURE_PATH = Path(__file__).resolve().parents[2] / "raw" / "wallet-fixtures.json"


@dataclass(frozen=True, slots=True)
class Transaction:
    height: int
    # One entry per touched script. The value counts matching inputs/outputs.
    script_events: tuple[tuple[int, int], ...]


@dataclass(frozen=True, slots=True)
class Counts:
    events: int
    transactions: int
    matched_blocks: int


@dataclass(frozen=True)
class Wallet:
    start_height: int
    blocks: int
    active_scripts: int
    query_scripts: int
    receive_queries: int
    change_queries: int
    receive_active: int
    change_active: int
    matched_heights: tuple[int, ...]
    transactions: tuple[Transaction, ...]
    event_count: int
    mode: str
    distribution: str
    target_hit_density: float | None
    source: str
    reported_candidate_blocks: int | None = None
    reported_false_positive_blocks: int | None = None
    reported_filter_bytes: int | None = None
    reported_block_bytes: int | None = None
    reported_script_hits: tuple[int, ...] | None = None
    example_heights: tuple[int, ...] = ()

    @property
    def transaction_count(self) -> int:
        return len(self.transactions)

    @property
    def matched_blocks(self) -> int:
        return len(self.matched_heights)

    @property
    def realized_hit_density(self) -> float:
        return self.matched_blocks / self.blocks

    def epoch_counts(self, epoch_blocks: int, *, origin: int = 0) -> dict[tuple[int, int], Counts]:
        """Sparse counts keyed by script index and absolute archive epoch index."""
        if epoch_blocks <= 0:
            raise ValueError("epoch_blocks must be positive")
        totals: dict[tuple[int, int], list[int]] = {}
        last_height: dict[int, int] = {}
        for transaction in self.transactions:
            height = transaction.height
            epoch = (height - origin) // epoch_blocks
            for script, events in transaction.script_events:
                key = (script, epoch)
                counts = totals.get(key)
                if counts is None:
                    counts = totals[key] = [0, 0, 0]
                counts[0] += events
                counts[1] += 1
                if last_height.get(script) != height:
                    counts[2] += 1
                    last_height[script] = height
        return {key: Counts(*counts) for key, counts in totals.items()}

    def max_epoch_events(self, epoch_blocks: int, *, origin: int = 0) -> int:
        """Count the peak script history in any archive epoch using one epoch of memory."""
        if epoch_blocks <= 0:
            raise ValueError("epoch_blocks must be positive")
        peak = 0
        previous_epoch = None
        counts: dict[int, int] = {}
        for transaction in self.transactions:
            epoch = (transaction.height - origin) // epoch_blocks
            if epoch != previous_epoch:
                counts.clear()
                previous_epoch = epoch
            for script, events in transaction.script_events:
                total = counts.get(script, 0) + events
                counts[script] = total
                peak = max(peak, total)
        return peak


def _matched_offsets(
    rng: random.Random, blocks: int, matches: int, distribution: str
) -> list[int]:
    if distribution == "dispersed" or matches == 0:
        return sorted(rng.sample(range(blocks), matches))

    # Ten slots across the wallet age, each with one randomly placed activity window.
    # Use 20% of each slot when possible, widening windows at high hit densities.
    slots = min(10, blocks)
    width_fraction = max(0.20, matches / blocks)
    windows = []
    for slot in range(slots):
        left = slot * blocks // slots
        right = (slot + 1) * blocks // slots
        width = min(right - left, math.ceil((right - left) * width_fraction))
        start = rng.randint(left, right - width)
        windows.append((start, width))

    samples = sorted(rng.sample(range(sum(width for _, width in windows)), matches))
    offsets = []
    window_start = 0
    window_index = 0
    for sample in samples:
        start, width = windows[window_index]
        while sample >= window_start + width:
            window_start += width
            window_index += 1
            start, width = windows[window_index]
        offsets.append(start + sample - window_start)
    return offsets


def generate(
    *,
    blocks: int,
    active_scripts: int,
    hit_density: float,
    seed: int,
    mode: str = "hd",
    distribution: str = "dispersed",
    receive_gap: int = 20,
    change_gap: int = 20,
    change_fraction: float = 0.25,
    start_height: int = 0,
    targeted_queries: int | None = None,
) -> Wallet:
    """Generate synthetic activity with a specified distinct matched-block density.

    Round the requested block count to nearest, with a one-block minimum for
    positive density. Activate every requested script using extra transactions
    in those blocks when necessary. A zero-density case requires no active
    scripts. HD mode places active scripts contiguously at the start of each
    branch and includes each branch's trailing unused gap in the query set.
    Targeted mode can include explicit inactive scripts through targeted_queries.
    """
    if blocks <= 0 or start_height < 0 or active_scripts < 0:
        raise ValueError("blocks must be positive and heights and script counts nonnegative")
    if not 0 <= hit_density <= 1 or (hit_density == 0) != (active_scripts == 0):
        raise ValueError("hit_density must be in [0, 1] and positive exactly when scripts are active")
    if mode not in {"targeted", "hd"} or distribution not in {"dispersed", "clustered"}:
        raise ValueError("unsupported wallet mode or activity distribution")
    if receive_gap < 0 or change_gap < 0 or not 0 <= change_fraction <= 1:
        raise ValueError("branch gaps must be nonnegative and change_fraction in [0, 1]")
    if targeted_queries is not None and (mode != "targeted" or targeted_queries < active_scripts):
        raise ValueError("targeted_queries must be set in targeted mode and cover all active scripts")

    if mode == "hd":
        change_active = math.floor(active_scripts * change_fraction + 0.5)
        receive_active = active_scripts - change_active
        receive_queries = receive_active + receive_gap
        change_queries = change_active + change_gap
        query_scripts = receive_queries + change_queries
        active = list(range(receive_active))
        active.extend(range(receive_queries, receive_queries + change_active))
    else:
        receive_active = change_active = receive_queries = change_queries = 0
        query_scripts = active_scripts if targeted_queries is None else targeted_queries
        active = list(range(active_scripts))

    rng = random.Random(seed)
    matches = max(1, math.floor(blocks * hit_density + 0.5)) if hit_density else 0
    heights = tuple(
        start_height + offset for offset in _matched_offsets(rng, blocks, matches, distribution)
    )
    rng.shuffle(active)
    transactions = []
    event_count = 0

    for index, height in enumerate(heights):
        # Reserve each script's first hit. Spread those hits over the available
        # heights, adding transactions if several first hits share one block.
        left = index * active_scripts // matches
        right = (index + 1) * active_scripts // matches
        first_hits = active[left:right]
        if first_hits:
            groups = [tuple(first_hits[pos:pos + 2]) for pos in range(0, len(first_hits), 2)]
        else:
            groups = [(rng.choice(active),)]
        if len(groups[-1]) == 1 and active_scripts > 1 and rng.random() < 0.25:
            primary = groups[-1][0]
            second = rng.choice(active)
            while second == primary:
                second = rng.choice(active)
            groups[-1] += (second,)
        if rng.random() < 0.25:
            groups.append((rng.choice(active),))
        for group in groups:
            script_events = tuple((script, 1 + (rng.random() < 0.25)) for script in group)
            event_count += sum(events for _, events in script_events)
            transactions.append(Transaction(height, script_events))

    return Wallet(
        start_height=start_height, blocks=blocks, active_scripts=active_scripts,
        query_scripts=query_scripts, receive_queries=receive_queries, change_queries=change_queries,
        receive_active=receive_active, change_active=change_active, matched_heights=heights,
        transactions=tuple(transactions), event_count=event_count, mode=mode,
        distribution=distribution, target_hit_density=hit_density, source="synthetic",
    )


def replay_fixtures(seed: int = 0) -> dict[str, Wallet]:
    """Preserve the fixture union and script hit totals with seeded missing associations.

    Each covered height represents one modeled transaction and each script-block
    pair represents one modeled event. Actual transactions, input/output
    multiplicity and per-script heights are unreported except for the example
    script. The two reported byte fields are converted from rounded fixture MiB.
    """
    profiles = json.loads(FIXTURE_PATH.read_text())
    wallets = {}
    for name, data in profiles.items():
        heights = tuple(FIXTURE_START - 1 + gap for gap in accumulate(data["gaps"]))
        script_hits = tuple(data["script_hits"])
        example = tuple(data.get("example_heights", ()))
        if (
            not all(gap > 0 for gap in data["gaps"])
            or heights[-1] >= FIXTURE_START + FIXTURE_BLOCKS
            or len(heights) != data["candidate_blocks"] - data["false_positive_blocks"]
            or not set(example).issubset(heights)
            or len(script_hits) > data["scripts"]
            or not all(0 < count <= len(heights) for count in script_hits)
        ):
            raise ValueError(f"{name} has inconsistent fixture counts or heights")

        rng = random.Random(f"{seed}:{name}")
        example_script = script_hits.index(len(example)) if example else None
        scripts_by_height: dict[int, list[tuple[int, int]]] = {height: [] for height in heights}
        if example_script is not None:
            for height in example:
                scripts_by_height[height].append((example_script, 1))

        # Cover the union once using a shuffled set of script-hit slots. Fill
        # the unused slots from other heights, with no repeats within a script.
        uncovered = [height for height in heights if not scripts_by_height[height]]
        slots = [
            script for script, hits in enumerate(script_hits)
            if script != example_script
            for _ in range(hits)
        ]
        if len(slots) < len(uncovered):
            raise ValueError(f"{name} has too few script hits to cover the fixture union")
        rng.shuffle(slots)
        by_script: list[list[int]] = [[] for _ in script_hits]
        for height, script in zip(uncovered, slots):
            by_script[script].append(height)
        for script, hits in enumerate(script_hits):
            if script == example_script:
                continue
            selected = by_script[script]
            if len(selected) < hits:
                selected_set = set(selected)
                eligible = [height for height in heights if height not in selected_set]
                selected.extend(rng.sample(eligible, hits - len(selected)))
            for height in selected:
                scripts_by_height[height].append((script, 1))

        wallets[name] = Wallet(
            start_height=FIXTURE_START, blocks=FIXTURE_BLOCKS,
            active_scripts=len(script_hits), query_scripts=data["scripts"],
            receive_queries=0, change_queries=0, receive_active=0, change_active=0,
            matched_heights=heights, event_count=sum(script_hits),
            transactions=tuple(Transaction(height, tuple(scripts_by_height[height])) for height in heights),
            mode="targeted", distribution="fixture", target_hit_density=None, source="fixture",
            reported_candidate_blocks=data["candidate_blocks"],
            reported_false_positive_blocks=data["false_positive_blocks"],
            reported_filter_bytes=round(data["basic_mib"] * 2**20),
            reported_block_bytes=round(data["blocks_mib"] * 2**20),
            reported_script_hits=script_hits, example_heights=example,
        )
    return wallets
