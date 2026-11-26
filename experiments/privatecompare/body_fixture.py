"""Deterministic stripped transaction and Merkle inclusion oracle for a bounded study."""

import argparse
from collections import Counter, defaultdict
from dataclasses import dataclass
from functools import cache
from hashlib import sha256
import json
from pathlib import Path
from struct import Struct, pack

from simulations.walletscale.run import generate


EPOCH_BLOCKS = 2016
WATCHED_SCRIPTS = 41
BASE_BODY_SLOTS_PER_EPOCH = 8
BODY_SLOT_SENSITIVITY = 16
TREE_DEPTH = 12
BLOCK_TX_COUNT = 1 << TREE_DEPTH
ROW_BYTES = 1024
ROW_HEADER = Struct(">IHH")
BRANCH_BYTES = 32 * TREE_DEPTH
BODY_CAPACITY = ROW_BYTES - ROW_HEADER.size - BRANCH_BYTES
DUMMY = bytes(ROW_BYTES)
# The addressable table reserves its final index for the all-zero dummy.
DUMMY_OFFSET = EPOCH_BLOCKS * BLOCK_TX_COUNT
ROOTS_PATH = Path(__file__).with_name("body-roots.json")


def hash256(payload):
    return sha256(sha256(payload).digest()).digest()


@dataclass(frozen=True)
class Locator:
    height: int
    position: int
    txid: bytes

    @property
    def epoch(self):
        return self.height // EPOCH_BLOCKS

    @property
    def offset(self):
        return self.height % EPOCH_BLOCKS * BLOCK_TX_COUNT + self.position


@dataclass(frozen=True)
class Entry:
    locator: Locator
    body: bytes
    branch: tuple[bytes, ...]

    def row(self):
        if not 0 < len(self.body) <= BODY_CAPACITY:
            raise ValueError("body exceeds compact row capacity")
        if len(self.branch) != TREE_DEPTH or any(len(sibling) != 32 for sibling in self.branch):
            raise ValueError("invalid branch size")
        header = ROW_HEADER.pack(self.locator.height, self.locator.position, len(self.body))
        return (header + self.body + b"".join(self.branch)).ljust(ROW_BYTES, b"\0")


@cache
def watched_script(script):
    program = sha256(b"fermion-watch" + pack("<I", script)).digest()[:20]
    return bytes((0, len(program))) + program


def transaction_body(height, position, script_events):
    """Serialize one stripped-format input and one P2WPKH output per fixture event."""
    prevout = hash256(b"fermion-prevout" + pack("<II", height, position))
    scripts = [watched_script(script) for script, count in script_events for _ in range(count)]
    if not 0 < len(scripts) < 253:
        raise ValueError("fixture needs a single-byte CompactSize output count")
    vin = b"\x01" + prevout + pack("<IBI", 0, 0, 0xffffffff)
    vout = bytes((len(scripts),)) + b"".join(pack("<QB", 1000, len(script)) + script for script in scripts)
    return pack("<I", 2) + vin + vout + pack("<I", 0)


@cache
def base_tree():
    # Unique deterministic filler digests are Merkle placeholders, not transaction bodies.
    leaves = tuple(hash256(b"fermion-filler" + pack("<I", i)) for i in range(BLOCK_TX_COUNT))
    levels = [leaves]
    for _ in range(TREE_DEPTH):
        level = levels[-1]
        levels.append(tuple(hash256(level[i] + level[i + 1]) for i in range(0, len(level), 2)))
    return tuple(levels)


def block_tree(bodies):
    """Recompute branches with the watched transactions overlaid on the filler tree."""
    baseline = base_tree()
    overlays = [{position: hash256(body) for position, body in bodies.items()}]
    for depth in range(TREE_DEPTH):
        child = overlays[-1]
        overlays.append({
            parent: hash256(
                child.get(2 * parent, baseline[depth][2 * parent])
                + child.get(2 * parent + 1, baseline[depth][2 * parent + 1])
            )
            for parent in {position // 2 for position in child}
        })
    branches = {
        position: tuple(
            overlays[depth].get((position >> depth) ^ 1, baseline[depth][(position >> depth) ^ 1])
            for depth in range(TREE_DEPTH)
        )
        for position in bodies
    }
    return overlays[-1][0], branches


def verify_row(row, expected, roots):
    """Recover one expected body against a pre-pinned synthetic root and locator."""
    if len(row) != ROW_BYTES:
        raise ValueError("wrong row width")
    if expected is None:
        if row != DUMMY:
            raise ValueError("nonzero dummy row")
        return None

    height, position, size = ROW_HEADER.unpack_from(row)
    if (height, position) != (expected.height, expected.position):
        raise ValueError("wrong locator")
    if not 0 <= position < BLOCK_TX_COUNT or not 0 < size <= BODY_CAPACITY:
        raise ValueError("out of range row fields")
    body_end = ROW_HEADER.size + size
    branch_end = body_end + BRANCH_BYTES
    if any(row[branch_end:]):
        raise ValueError("nonzero padding")
    body = row[ROW_HEADER.size:body_end]
    node = hash256(body)
    if node != expected.txid:
        raise ValueError("wrong stripped txid")
    for start in range(body_end, branch_end, 32):
        sibling = row[start:start + 32]
        if sibling == node:
            raise ValueError("equal real siblings")
        node = hash256(sibling + node if position & 1 else node + sibling)
        position >>= 1
    if node != roots.get(height):
        raise ValueError("wrong Merkle root")
    return body


def epoch_schedule(entries, epochs, slots_per_epoch):
    by_epoch = defaultdict(list)
    for entry in entries:
        by_epoch[entry.locator.epoch].append(entry.locator)
    for epoch in epochs:
        locators = tuple(by_epoch[epoch])
        if len(locators) > slots_per_epoch:
            raise ValueError("epoch body capacity exceeded")
        yield epoch, locators + (None,) * (slots_per_epoch - len(locators))


@dataclass(frozen=True)
class Fixture:
    start_height: int
    end_height: int
    roots: dict[int, bytes]
    entries: tuple[Entry, ...]

    @property
    def epochs(self):
        return range(self.start_height // EPOCH_BLOCKS, self.end_height // EPOCH_BLOCKS + 1)

    def recover(self, slots_per_epoch):
        rows = {(entry.locator.epoch, entry.locator.offset): entry.row() for entry in self.entries}
        recovered = []
        for epoch, locators in epoch_schedule(self.entries, self.epochs, slots_per_epoch):
            for locator in locators:
                offset = DUMMY_OFFSET if locator is None else locator.offset
                row = rows.get((epoch, offset), DUMMY)
                body = verify_row(row, locator, self.roots)
                if body is not None:
                    recovered.append(body)
        return tuple(recovered)


def build_fixture(root_path=ROOTS_PATH):
    wallet = generate(365, 1, 0.001, "dispersed", 7)
    histories = defaultdict(list)
    for transaction in wallet.transactions:
        histories[transaction.height].append(transaction.script_events)

    roots, entries = {}, []
    for height, transactions in sorted(histories.items()):
        # Start at position 1. Position 0 is reserved for a coinbase placeholder.
        bodies = {
            position: transaction_body(height, position, events)
            for position, events in enumerate(transactions, 1)
        }
        root, branches = block_tree(bodies)
        roots[height] = root
        for position, body in bodies.items():
            entries.append(Entry(Locator(height, position, hash256(body)), body, branches[position]))

    if root_path is not None:
        pinned_roots = {int(height): bytes.fromhex(root) for height, root in json.loads(root_path.read_text()).items()}
        if pinned_roots != roots:
            raise ValueError("constructed roots disagree with pinned fixture roots")
        roots = pinned_roots
    return Fixture(wallet.start_height, wallet.start_height + wallet.blocks - 1, roots, tuple(entries))


def result_dict(fixture):
    recovered = fixture.recover(BODY_SLOT_SENSITIVITY)
    if recovered != tuple(entry.body for entry in fixture.entries):
        raise ValueError("recovered bodies disagree with the fixture")
    counts = Counter(entry.locator.epoch for entry in fixture.entries)
    body_sizes = Counter(len(body) for body in recovered)
    overflows = {epoch: count for epoch, count in sorted(counts.items())
                 if count > BASE_BODY_SLOTS_PER_EPOCH}
    logical_reads = BODY_SLOT_SENSITIVITY * len(fixture.epochs)
    return {
        "walletscale_input": [365, 1, 0.001, "dispersed", 7],
        "watched_scripts": WATCHED_SCRIPTS,
        "start_height": fixture.start_height,
        "end_height": fixture.end_height,
        "synthetic_matched_block_roots": len(fixture.roots),
        "unique_bodies_verified": len(recovered),
        "real_bodies_by_epoch": {epoch: counts[epoch] for epoch in fixture.epochs},
        "peak_real_bodies_per_epoch": max(counts.values()),
        "base_schedule": {
            "body_slots_per_epoch": BASE_BODY_SLOTS_PER_EPOCH,
            "capacity": BASE_BODY_SLOTS_PER_EPOCH * len(fixture.epochs),
            "status": "unserved" if overflows else "served",
            "overflow_epochs": overflows,
        },
        "padded_sensitivity": {
            "body_slots_per_epoch": BODY_SLOT_SENSITIVITY,
            "logical_body_reads": logical_reads,
            "dummy_reads": logical_reads - len(recovered),
        },
        "branch_depth": TREE_DEPTH,
        "branch_bytes": BRANCH_BYTES,
        "stripped_tx_bytes_histogram": dict(sorted(body_sizes.items())),
        "clear_direct_request_bytes_unframed": 36 * len(recovered),
        "clear_direct_reply_bytes_unframed": sum(4 + len(body) + BRANCH_BYTES for body in recovered),
        "row_bytes": ROW_BYTES,
        "row_header_bytes": ROW_HEADER.size,
        "stripped_body_capacity_bytes": BODY_CAPACITY,
        "epochs": len(fixture.epochs),
        "blocks_per_epoch": EPOCH_BLOCKS,
        "leaves_per_block": BLOCK_TX_COUNT,
        "row_address_space_per_epoch_with_dummy": DUMMY_OFFSET + 1,
        "public_dummy_offset": DUMMY_OFFSET,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--print-unpinned-roots", action="store_true",
                        help="regenerate root vectors for independent comparison")
    args = parser.parse_args()
    if args.print_unpinned_roots:
        fixture = build_fixture(root_path=None)
        data = {height: root.hex() for height, root in fixture.roots.items()}
    else:
        data = result_dict(build_fixture())
    print(json.dumps(data, indent=2))


if __name__ == "__main__":
    main()
