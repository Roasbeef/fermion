"""Expected cold filter and block transfer on one fixed chain interval.

The size calibration comes from raw/wallet-fixtures.json, a modern mainnet
sample at heights 889,327–939,326. Modeled transfer uses interval-average
sizes. Bitcoin headers, peer handshakes, and redundant peer checks are
outside this comparison.
"""

from dataclasses import dataclass
from itertools import accumulate
import json
import math
from pathlib import Path
from typing import Iterable


MIB = 1 << 20
FIXTURE_START = 889_327
FIXTURE_BLOCKS = 50_000
FIXTURE_PATH = Path(__file__).resolve().parents[2] / "raw" / "wallet-fixtures.json"
BIP158_M = 784_931

# Published fixture averages. The Lightning candidate mean is a proxy for
# block size, not an unconditional mean of all blocks in the interval.
MAINNET_FILTER_BYTES = 972.147 * MIB / FIXTURE_BLOCKS
MAINNET_BLOCK_BYTES = 6030.89 * MIB / 4055

V1_ENVELOPE = 24
FILTER_REQUEST_BYTES = V1_ENVELOPE + 1 + 4 + 32
BLOCK_REQUEST_BYTES = V1_ENVELOPE + 1 + 4 + 32
FILTERS_PER_REQUEST = 1000
FILTER_HASHES_PER_REQUEST = 2000
CHECKPOINT_INTERVAL = 1000
STAGE_GROUP_SIZE = 16
STAGE_REFINEMENTS = 3
STAGE_DEFERRED_BITS = 12
CATALOG_MAX_RECORDS = 4096
CATALOG_HEADER_BYTES = 12
CATALOG_RECORD_BYTES = 96
STAGE_MAX_ELEMENTS = 100_000


@dataclass(frozen=True)
class FilterCost:
    filter_bytes: float
    true_blocks: int
    false_positive_blocks: float
    candidate_block_bytes: float
    range_filter_bytes: float = 0
    authentication_bytes: int = 0
    wire_overhead_bytes: float = 0
    total_ranges: int = 0
    occupied_ranges: int = 0
    expected_opened_ranges: float = 0
    expected_scanned_blocks: float = 0
    catalog_bytes: int = 0
    stage_zero_bytes: float = 0
    refinement_bytes: float = 0
    expected_refined_blocks: float = 0

    @property
    def candidate_blocks(self) -> float:
        return self.true_blocks + self.false_positive_blocks

    @property
    def total_bytes(self) -> float:
        return (
            self.filter_bytes + self.range_filter_bytes + self.authentication_bytes
            + self.candidate_block_bytes + self.wire_overhead_bytes
        )


@dataclass(frozen=True)
class FilterFixture:
    watch_scripts: int
    hit_heights: tuple[int, ...]
    script_hit_counts: tuple[int, ...]
    filter_bytes: float
    candidate_blocks: int
    false_positive_blocks: int
    candidate_block_bytes: float

    @property
    def mean_candidate_block_bytes(self) -> float:
        return self.candidate_block_bytes / self.candidate_blocks

    def observed_cost(self) -> FilterCost:
        """Published payload totals at reported precision, without added overhead."""
        return FilterCost(
            filter_bytes=self.filter_bytes,
            true_blocks=len(self.hit_heights),
            false_positive_blocks=self.false_positive_blocks,
            candidate_block_bytes=self.candidate_block_bytes,
            expected_scanned_blocks=FIXTURE_BLOCKS,
        )


def load_fixtures(path: Path = FIXTURE_PATH) -> dict[str, FilterFixture]:
    """Decode gaps relative to the height preceding the pinned interval."""
    profiles = json.loads(Path(path).read_text(encoding="utf-8"))
    fixtures = {}
    for name, profile in profiles.items():
        hits = tuple(accumulate(profile["gaps"], initial=FIXTURE_START - 1))[1:]
        script_counts = tuple(profile["script_hits"])
        candidates = profile["candidate_blocks"]
        false_positives = profile["false_positive_blocks"]
        if (
            any(gap <= 0 for gap in profile["gaps"])
            or (hits and hits[-1] >= FIXTURE_START + FIXTURE_BLOCKS)
            or len(hits) + false_positives != candidates
            or len(script_counts) > profile["scripts"]
            or any(count <= 0 or count > len(hits) for count in script_counts)
            or sum(script_counts) < len(hits)
        ):
            raise ValueError(f"Invalid wallet filter fixture {name!r}")
        fixtures[name] = FilterFixture(
            watch_scripts=profile["scripts"],
            hit_heights=hits,
            script_hit_counts=script_counts,
            filter_bytes=profile["basic_mib"] * MIB,
            candidate_blocks=candidates,
            false_positive_blocks=false_positives,
            candidate_block_bytes=profile["blocks_mib"] * MIB,
        )
    return fixtures


def false_positive_probability(watch_scripts: int, inverse_fp_rate: int = BIP158_M) -> float:
    """Probability of at least one match with independent absent-script probes."""
    if watch_scripts < 0 or inverse_fp_rate <= 1:
        raise ValueError("Watch count must be nonnegative and inverse FP rate above one")
    return -math.expm1(watch_scripts * math.log1p(-1 / inverse_fp_rate))


def _compact_size(number: int) -> int:
    if number < 253:
        return 1
    if number <= 0xFFFF:
        return 3
    if number <= 0xFFFFFFFF:
        return 5
    return 9


def _full_and_partial_requests(count: int, limit: int) -> int:
    return (count + limit - 1) // limit


def _cold_metadata_bytes(start_height: int, block_count: int) -> int:
    """One checkpoint exchange plus cfheaders from a verified predecessor."""
    if block_count == 0:
        return 0
    checkpoints = (start_height + block_count - 1) // CHECKPOINT_INTERVAL
    checkpoint_request_and_response = (
        2 * (V1_ENVELOPE + 1 + 32)
        + _compact_size(checkpoints) + 32 * checkpoints
    )
    full, tail = divmod(block_count, FILTER_HASHES_PER_REQUEST)
    response_base = V1_ENVELOPE + 1 + 32 + 32
    pairs = full * (
        FILTER_REQUEST_BYTES + response_base + _compact_size(FILTER_HASHES_PER_REQUEST)
    )
    if tail:
        pairs += FILTER_REQUEST_BYTES + response_base + _compact_size(tail)
    return checkpoint_request_and_response + pairs + 32 * block_count


def _interval_hits(
    start_height: int, block_count: int, watch_scripts: int, hit_heights: Iterable[int],
) -> set[int]:
    if start_height < 0 or block_count < 0 or watch_scripts < 0:
        raise ValueError("Start height, block count and watch count must be nonnegative")
    hits = set(hit_heights)
    if any(height < start_height or height >= start_height + block_count for height in hits):
        raise ValueError("True hits must lie inside the scanned interval")
    if hits and not watch_scripts:
        raise ValueError("True hits require at least one watched script")
    return hits


def _cost(
    start_height: int, block_count: int, watch_scripts: int, true_blocks: int,
    scanned_blocks: float, filter_requests: float, filter_bytes_per_block: float,
    block_bytes: float | None, false_positive_block_bytes: float | None,
    *, range_filter_bytes: float = 0, range_wire_bytes: int = 0, proof_bytes: int = 0,
    total_ranges: int = 0, occupied_ranges: int = 0, expected_opened_ranges: float = 0,
) -> FilterCost:
    true_block_size = MAINNET_BLOCK_BYTES if block_bytes is None else block_bytes
    fp_block_size = (
        true_block_size if false_positive_block_bytes is None else false_positive_block_bytes
    )
    input_sizes = (filter_bytes_per_block, true_block_size, fp_block_size)
    if any(not math.isfinite(size) or size < 0 for size in input_sizes):
        raise ValueError("Average payload sizes must be finite and nonnegative")
    fp_blocks = (scanned_blocks - true_blocks) * false_positive_probability(watch_scripts)
    filter_response_header = V1_ENVELOPE + 1 + 32 + _compact_size(round(filter_bytes_per_block))
    authentication_bytes = _cold_metadata_bytes(start_height, block_count) + proof_bytes
    wire_overhead = (
        filter_requests * FILTER_REQUEST_BYTES + scanned_blocks * filter_response_header
        + (true_blocks + fp_blocks) * (BLOCK_REQUEST_BYTES + V1_ENVELOPE)
        + range_wire_bytes
    )
    return FilterCost(
        filter_bytes=scanned_blocks * filter_bytes_per_block,
        true_blocks=true_blocks,
        false_positive_blocks=fp_blocks,
        candidate_block_bytes=true_blocks * true_block_size + fp_blocks * fp_block_size,
        authentication_bytes=authentication_bytes,
        wire_overhead_bytes=wire_overhead,
        expected_scanned_blocks=scanned_blocks,
        range_filter_bytes=range_filter_bytes,
        total_ranges=total_ranges,
        occupied_ranges=occupied_ranges,
        expected_opened_ranges=expected_opened_ranges,
    )


def bip157(
    start_height: int, block_count: int, watch_scripts: int, hit_heights: Iterable[int],
    *, filter_bytes_per_block: float = MAINNET_FILTER_BYTES,
    block_bytes: float | None = None, false_positive_block_bytes: float | None = None,
) -> FilterCost:
    """Model one download of each basic filter and each distinct candidate block."""
    hits = _interval_hits(start_height, block_count, watch_scripts, hit_heights)
    return _cost(
        start_height, block_count, watch_scripts, len(hits), block_count,
        _full_and_partial_requests(block_count, FILTERS_PER_REQUEST),
        filter_bytes_per_block, block_bytes, false_positive_block_bytes,
    )


def range_prefilter(
    start_height: int, block_count: int, watch_scripts: int, hit_heights: Iterable[int],
    *, range_blocks: int, range_size_ratio: float, proof_bytes: int,
    range_inverse_fp_rate: int = BIP158_M, filter_bytes_per_block: float = MAINNET_FILTER_BYTES,
    block_bytes: float | None = None, false_positive_block_bytes: float | None = None,
) -> FilterCost:
    """Model a public union per height-aligned range, then BIP158 inside positives.

    Edge unions cover only their intersection with the requested interval.
    The union-size ratio is relative to the sum of the child filter payloads.
    Proof bytes are a single scenario allowance for authenticating all unions.
    Zero proof bytes gives an optimistic lower bound that assumes independently
    authenticated contents. A proposed union requires original scripts and a
    construction proof or trusted local projection. The model assumes false
    matches in separately keyed range and per-block filters are independent.
    Requests for positive ranges are counted separately and expose their heights.
    """
    if range_blocks <= 0 or proof_bytes < 0:
        raise ValueError("Range width must be positive and proof bytes nonnegative")
    if not math.isfinite(range_size_ratio) or range_size_ratio < 0:
        raise ValueError("Range-to-child payload ratio must be finite and nonnegative")
    hits = _interval_hits(start_height, block_count, watch_scripts, hit_heights)
    occupied = {height // range_blocks for height in hits}
    empty_range_probability = false_positive_probability(watch_scripts, range_inverse_fp_rate)
    stop_height = start_height + block_count
    scanned_blocks = 0.0
    filter_requests = 0.0
    opened = 0.0
    total_ranges = 0
    if block_count:
        first_range = start_height // range_blocks
        last_range = (stop_height - 1) // range_blocks
        total_ranges = last_range - first_range + 1
        for index in range(first_range, last_range + 1):
            left = max(start_height, index * range_blocks)
            right = min(stop_height, (index + 1) * range_blocks)
            blocks = right - left
            opening_probability = 1 if index in occupied else empty_range_probability
            scanned_blocks += blocks * opening_probability
            filter_requests += (
                _full_and_partial_requests(blocks, FILTERS_PER_REQUEST) * opening_probability
            )
            opened += opening_probability
    return _cost(
        start_height, block_count, watch_scripts, len(hits), scanned_blocks,
        filter_requests, filter_bytes_per_block, block_bytes, false_positive_block_bytes,
        range_filter_bytes=block_count * filter_bytes_per_block * range_size_ratio,
        range_wire_bytes=total_ranges * (2 * V1_ENVELOPE + 4 + 32),
        proof_bytes=proof_bytes if block_count else 0,
        total_ranges=total_ranges, occupied_ranges=len(occupied), expected_opened_ranges=opened,
    )


def progressive(
    start_height: int, block_count: int, watch_scripts: int, hit_heights: Iterable[int],
    *, baseline: FilterCost, filter_bytes_per_block: float = MAINNET_FILTER_BYTES,
    elements_per_block: int | None = None,
) -> FilterCost:
    """Model a trusted stage-zero prefix and full reconstruction of every survivor.

    The baseline provides the final fully verified candidate counts and block
    payloads. Staging cannot eliminate a match in the complete basic filter.
    The catalog implementation supports regtest and simnet. The mainnet
    projection assumes deployment and independently pinned trustworthy roots
    for a set of catalog files covering the entire scan. Transport framing for
    catalog HTTP, root delivery, retries, and fallback is outside this model.
    Stage responses and groups of up to 16 use the experimental v1 framing.
    """
    hits = _interval_hits(start_height, block_count, watch_scripts, hit_heights)
    if (
        baseline.true_blocks != len(hits)
        or not 0 <= baseline.false_positive_blocks <= block_count - len(hits)
        or baseline.expected_scanned_blocks != block_count
    ):
        raise ValueError("The progressive baseline must cover the same interval and true hits")
    if not math.isfinite(filter_bytes_per_block) or filter_bytes_per_block < 0:
        raise ValueError("Average filter size must be finite and nonnegative")
    # Uniform mapped values give approximately exponential gaps of mean M.
    # The expected quotient at Rice P=19 is sum(exp(-k * 2**19 / M), k >= 1).
    # Shifting by 12 and coding at P=7 preserves the approximate quotient.
    quotient = 1 / math.expm1((1 << 19) / BIP158_M)
    if elements_per_block is None:
        bits_per_element = 20 + quotient
        bit_count = 8 * filter_bytes_per_block
        provisional = round(bit_count / bits_per_element)
        count_bytes = _compact_size(provisional)
        elements_per_block = max(0, round((bit_count - 8 * count_bytes) / bits_per_element))
    if not 0 <= elements_per_block <= STAGE_MAX_ELEMENTS:
        raise ValueError("Element count exceeds the stage wire limit")
    if elements_per_block == 0 and baseline.candidate_blocks:
        raise ValueError("An empty filter cannot have candidate blocks")

    stage_zero_size = math.ceil(elements_per_block * (8 + quotient) / 8)
    refinement_size = (elements_per_block + 1) // 2
    stage_zero_payload = block_count * stage_zero_size
    no_true_hit = block_count - len(hits)
    exact_false_positive = false_positive_probability(watch_scripts)
    if elements_per_block:
        # Model independent mapped items and watch probes, with a full-size
        # prefix bucket. Only the last bucket may be shorter.
        mapped_interval = elements_per_block * BIP158_M
        coarse_possible = -math.expm1(
            elements_per_block * watch_scripts
            * math.log1p(-(1 << STAGE_DEFERRED_BITS) / mapped_interval)
        )
    else:
        coarse_possible = 0
    coarse_only = 0.0
    if exact_false_positive < 1:
        coarse_only = max(0.0, (coarse_possible - exact_false_positive) / (1 - exact_false_positive))
    # Complete-filter collisions always survive. Unknown FP heights are spread
    # uniformly over the non-hit blocks in the expected request-group model.
    refined = baseline.candidate_blocks + (no_true_hit - baseline.false_positive_blocks) * coarse_only
    refinement_payload = refined * STAGE_REFINEMENTS * refinement_size
    group_count = _full_and_partial_requests(block_count, STAGE_GROUP_SIZE)
    occupied_groups = {(height - start_height) // STAGE_GROUP_SIZE for height in hits}
    absent_survival = (refined - len(hits)) / no_true_hit if no_true_hit else 0
    nonempty_groups = float(len(occupied_groups))
    for group in range(group_count):
        if group not in occupied_groups:
            group_blocks = min(STAGE_GROUP_SIZE, block_count - group * STAGE_GROUP_SIZE)
            nonempty_groups += 1 - (1 - absent_survival) ** group_blocks

    request_envelope = V1_ENVELOPE + 1 + 1  # stage and CompactSize hash count
    response_envelope = V1_ENVELOPE + 32 + 1 + _compact_size(elements_per_block)
    stage_zero_wire = (
        group_count * request_envelope + block_count * 32
        + block_count * (response_envelope + _compact_size(stage_zero_size))
    )
    refinement_wire = STAGE_REFINEMENTS * (
        nonempty_groups * request_envelope + refined * 32
        + refined * (response_envelope + _compact_size(refinement_size))
    )
    block_wire = baseline.candidate_blocks * (BLOCK_REQUEST_BYTES + V1_ENVELOPE)
    catalog_bytes = (
        _full_and_partial_requests(block_count, CATALOG_MAX_RECORDS) * CATALOG_HEADER_BYTES
        + block_count * CATALOG_RECORD_BYTES
    )
    return FilterCost(
        filter_bytes=stage_zero_payload + refinement_payload,
        true_blocks=baseline.true_blocks,
        false_positive_blocks=baseline.false_positive_blocks,
        candidate_block_bytes=baseline.candidate_block_bytes,
        authentication_bytes=_cold_metadata_bytes(start_height, block_count) + catalog_bytes,
        wire_overhead_bytes=stage_zero_wire + refinement_wire + block_wire,
        expected_scanned_blocks=block_count,
        catalog_bytes=catalog_bytes,
        stage_zero_bytes=stage_zero_payload,
        refinement_bytes=refinement_payload,
        expected_refined_blocks=refined,
    )
