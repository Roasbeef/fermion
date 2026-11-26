"""Clear-row reference checks for ordinary and routed private locator schedules."""

import argparse
from collections import Counter, defaultdict
from dataclasses import dataclass
from hashlib import sha256
import json
from pathlib import Path
from struct import Struct, pack

from .body_fixture import (
    BLOCK_TX_COUNT, EPOCH_BLOCKS, WATCHED_SCRIPTS, Locator, build_fixture, verify_row, watched_script,
)
from simulations.walletscale.run import generate


SEED = (365, 1, 0.001, "dispersed", 7)
DIRECTORY_COUNT = 1601
ROW_COUNT = 4096
DUMMY_INDEX = ROW_COUNT - 1
PROBES = DIRECTORY_COUNT.bit_length()
PAGE_SLOTS = 11
EVENTS_PER_PAGE = 6
PAYLOAD_BYTES = 512
BRANCH_BYTES = 12 * 32
KEY_BYTES = 32
DIRECTORY_HEADER = Struct(">B32sHHH")
PAGE_HEADER = Struct(">B32sHH")
EVENT = Struct(">IIH32s")
EMPTY = bytes(PAYLOAD_BYTES)
PINNED_ROOTS = Path(__file__).with_name("directory-roots.json")


def script_key(script):
    return sha256(watched_script(script)).digest()


def encode_row(payload):
    if len(payload) > PAYLOAD_BYTES:
        raise ValueError("row exceeds payload capacity")
    return payload.ljust(PAYLOAD_BYTES, b"\0")


def verify_padding(payload, used):
    if used > len(payload) or any(payload[used:]):
        raise ValueError("invalid row padding")


def leaf(domain, index, payload):
    return sha256(domain + b"L" + pack(">H", index) + payload).digest()


def parent(domain, left, right):
    return sha256(domain + b"N" + left + right).digest()


class Tree:
    def __init__(self, domain, payloads):
        self.payloads = tuple(payloads) + (EMPTY,) * (ROW_COUNT - len(payloads))
        if len(self.payloads) != ROW_COUNT or self.payloads[DUMMY_INDEX] != EMPTY:
            raise ValueError("missing reserved dummy row")
        self.levels = [tuple(leaf(domain, i, row) for i, row in enumerate(self.payloads))]
        while len(self.levels[-1]) > 1:
            level = self.levels[-1]
            self.levels.append(tuple(parent(domain, level[i], level[i + 1]) for i in range(0, len(level), 2)))

    @property
    def root(self):
        return self.levels[-1][0]

    def read(self, index):
        return self.payloads[index] + b"".join(
            level[(index >> depth) ^ 1] for depth, level in enumerate(self.levels[:-1])
        )


def authenticate(domain, root, index, row):
    if not 0 <= index < ROW_COUNT or len(row) != PAYLOAD_BYTES + BRANCH_BYTES:
        raise ValueError("invalid authenticated row dimensions")
    payload = row[:PAYLOAD_BYTES]
    node = leaf(domain, index, payload)
    for offset in range(PAYLOAD_BYTES, len(row), 32):
        sibling = row[offset:offset + 32]
        node = parent(domain, sibling, node) if index & 1 else parent(domain, node, sibling)
        index >>= 1
    if node != root:
        raise ValueError("wrong indexed Merkle proof")
    return payload


@dataclass(frozen=True)
class Entry:
    key: bytes
    start: int
    pages: int
    events: int

    def payload(self):
        return encode_row(DIRECTORY_HEADER.pack(1, self.key, self.start, self.pages, self.events))

    @classmethod
    def decode(cls, payload, index):
        if index == DUMMY_INDEX:
            if payload != EMPTY:
                raise ValueError("invalid directory dummy")
            return None
        tag, key, start, pages, events = DIRECTORY_HEADER.unpack_from(payload)
        verify_padding(payload, DIRECTORY_HEADER.size)
        if tag != 1 or not 0 <= index < DIRECTORY_COUNT:
            raise ValueError("authenticated row is not a live directory entry")
        expected_pages = (events + EVENTS_PER_PAGE - 1) // EVENTS_PER_PAGE
        if pages != expected_pages or pages > PAGE_SLOTS:
            raise ValueError("invalid directory extent size")
        if (pages and not DIRECTORY_COUNT <= start <= DUMMY_INDEX - pages) or (not pages and start != 0):
            raise ValueError("invalid directory extent address")
        return cls(key, start, pages, events)


def encode_page(key, ordinal, events):
    return encode_row(PAGE_HEADER.pack(2, key, ordinal, len(events)) + b"".join(
        EVENT.pack(locator.height, locator.position, event_index, locator.txid)
        for locator, event_index in events
    ))


def decode_page(payload, entry, ordinal, epoch):
    tag, key, actual_ordinal, count = PAGE_HEADER.unpack_from(payload)
    expected_count = min(EVENTS_PER_PAGE, entry.events - ordinal * EVENTS_PER_PAGE)
    if (tag, key, actual_ordinal, count) != (2, entry.key, ordinal, expected_count):
        raise ValueError("page does not match the authenticated extent")
    verify_padding(payload, PAGE_HEADER.size + count * EVENT.size)
    events = []
    for offset in range(PAGE_HEADER.size, PAGE_HEADER.size + count * EVENT.size, EVENT.size):
        height, position, event_index, txid = EVENT.unpack_from(payload, offset)
        if height // EPOCH_BLOCKS != epoch or position >= BLOCK_TX_COUNT:
            raise ValueError("event locator is outside its epoch or transaction table")
        events.append((Locator(height, position, txid), event_index))
    return tuple(events)


@dataclass(frozen=True)
class Manifest:
    epoch: int
    root: bytes

    @property
    def domain(self):
        return b"fermion-directory-study-v1/" + pack(">I", self.epoch)


class Shard:
    """Transparent table reader that lets tests substitute wire responses."""
    def __init__(self, epoch, histories):
        fillers = (sha256(b"fixture filler" + pack(">I", i)).digest() for i in range(DIRECTORY_COUNT * 2))
        reserved = {script_key(script) for script in range(WATCHED_SCRIPTS)}
        keys = set(histories)
        for filler in fillers:
            if len(keys) == DIRECTORY_COUNT:
                break
            if filler not in reserved:
                keys.add(filler)
        if len(keys) != DIRECTORY_COUNT:
            raise ValueError("wrong number of live directory keys")

        leaves, pages = [], []
        for key in sorted(keys):
            events = histories.get(key, ())
            start = DIRECTORY_COUNT + len(pages) if events else 0
            extent = [events[i:i + EVENTS_PER_PAGE] for i in range(0, len(events), EVENTS_PER_PAGE)]
            if len(extent) > PAGE_SLOTS:
                raise ValueError("fixture history exceeds the public budget")
            leaves.append(Entry(key, start, len(extent), len(events)).payload())
            pages.extend(encode_page(key, i, group) for i, group in enumerate(extent))

        self.tree = Tree(Manifest(epoch, b"").domain, leaves + pages)
        self.manifest = Manifest(epoch, self.tree.root)

    def read(self, kind, index):
        if kind == "hint":
            return self.tree.payloads[index][1:1 + KEY_BYTES]
        if kind in ("directory", "page"):
            return self.tree.read(index)
        raise ValueError("unknown row kind")


@dataclass(frozen=True)
class Lookup:
    status: str
    events: tuple
    schedule: tuple[str, ...]
    page_slots_used: int


def verify_pair(key, match, neighbors, records):
    """Prove presence or absence under the manifest's strictly sorted live prefix."""
    if match is not None:
        entry = records[match]
        if entry.key != key:
            raise ValueError("routing claim does not match the authenticated key")
        return entry

    low, high = neighbors
    if high != low + 1 or not -1 <= low < high <= DIRECTORY_COUNT:
        raise ValueError("absence requires adjacent live indices")
    if low >= 0 and records[low].key >= key:
        raise ValueError("authenticated predecessor does not precede the query")
    if high < DIRECTORY_COUNT and records[high].key <= key:
        raise ValueError("authenticated successor does not follow the query")
    return None


def lookup(manifest, key, read, routed=False, page_slots=PAGE_SLOTS):
    schedule, records = [], {}
    error = None

    def request(kind, index):
        schedule.append(kind)
        return read(kind, index)

    def directory(index):
        payload = authenticate(manifest.domain, manifest.root, index, request("directory", index))
        return Entry.decode(payload, index)

    low, high, match = -1, DIRECTORY_COUNT, None
    for _ in range(PROBES):
        index = (low + high) // 2 if error is None and match is None and high - low > 1 else DUMMY_INDEX
        try:
            if routed:
                found = request("hint", index)
                if len(found) != KEY_BYTES or (index == DUMMY_INDEX and any(found)):
                    raise ValueError("invalid routing record")
            else:
                entry = directory(index)
                if entry is not None:
                    records[index] = entry
                found = entry.key if entry else None
            if index != DUMMY_INDEX:
                if found < key:
                    low = index
                elif found > key:
                    high = index
                else:
                    match = index
        except (OSError, ValueError) as exc:
            error = error or exc

    if routed:
        if error is not None:
            final_indices = (DUMMY_INDEX, DUMMY_INDEX)
        elif match is not None:
            final_indices = (match, DUMMY_INDEX)
        else:
            final_indices = (DUMMY_INDEX if low == -1 else low, DUMMY_INDEX if high == DIRECTORY_COUNT else high)
        for index in final_indices:
            try:
                entry = directory(index)
                if entry is not None:
                    records[index] = entry
            except (OSError, ValueError) as exc:
                error = error or exc

    entry = None
    if error is None:
        try:
            entry = verify_pair(key, match, (low, high), records)
            if entry is not None and entry.pages > page_slots:
                raise ValueError("extent exceeds scheduled page slots")
        except (OSError, ValueError) as exc:
            error = exc

    events = []
    page_slots_used = 0
    for ordinal in range(page_slots):
        real_page = error is None and entry is not None and ordinal < entry.pages
        index = entry.start + ordinal if real_page else DUMMY_INDEX
        try:
            payload = authenticate(manifest.domain, manifest.root, index, request("page", index))
            if real_page:
                page_slots_used += 1
                events.extend(decode_page(payload, entry, ordinal, manifest.epoch))
            elif payload != EMPTY:
                raise ValueError("invalid page dummy")
        except (OSError, ValueError) as exc:
            error = error or exc

    coordinates = [(loc.height, loc.position, event_index) for loc, event_index in events]
    if entry is not None and (len(events) != entry.events or coordinates != sorted(set(coordinates))):
        error = error or ValueError("extent is incomplete or out of order")
    if error is not None:
        return Lookup("rejected", (), tuple(schedule), page_slots_used)
    return Lookup("present" if entry is not None else "absent", tuple(events), tuple(schedule), page_slots_used)


def workload_histories(fixture):
    wallet = generate(*SEED)
    entries = iter(fixture.entries)
    histories = defaultdict(lambda: defaultdict(list))
    for transaction in wallet.transactions:
        entry = next(entries)
        if transaction.height != entry.locator.height:
            raise ValueError("wallet and body fixture disagree on transaction ordering")
        for script, count in transaction.script_events:
            histories[entry.locator.epoch][script_key(script)].extend(
                (entry.locator, i) for i in range(count)
            )
    if next(entries, None) is not None:
        raise ValueError("body fixture contains extra transactions")
    return histories


def run(pinned):
    fixture = build_fixture()
    histories = workload_histories(fixture)
    roots = {}
    body_entries = {entry.locator: entry for entry in fixture.entries}
    results = {slots: {"ordinary": Counter(), "routed": Counter()} for slots in (PAGE_SLOTS, 2)}
    for epoch in fixture.epochs:
        shard = Shard(epoch, histories[epoch])
        roots[str(epoch)] = shard.manifest.root.hex()
        if pinned is not None:
            if roots[str(epoch)] != pinned[str(epoch)]:
                raise ValueError(f"shard root disagrees with pinned epoch {epoch}")
            manifest = Manifest(epoch, bytes.fromhex(pinned[str(epoch)]))
        else:
            manifest = shard.manifest
        for slots, modes in results.items():
            for routed, label in ((False, "ordinary"), (True, "routed")):
                counts = modes[label]
                recovered = set()
                for script in range(WATCHED_SCRIPTS):
                    key = script_key(script)
                    result = lookup(manifest, key, shard.read, routed, slots)
                    expected = tuple(histories[epoch].get(key, ()))
                    if result.status != ("present" if expected else "absent") or result.events != expected:
                        raise ValueError("lookup disagrees with the wallet-history oracle")
                    expected_schedule = (
                        ("hint",) * PROBES + ("directory",) * 2 if routed else ("directory",) * PROBES
                    ) + ("page",) * slots
                    if result.schedule != expected_schedule:
                        raise ValueError("lookup breaks the public schedule")
                    counts.update(result.schedule)
                    counts[result.status] += 1
                    counts["real_page_replies"] += result.page_slots_used
                    counts["recovered_events"] += len(result.events)
                    recovered.update(locator for locator, _ in result.events)
                if recovered != {loc for loc in body_entries if loc.epoch == epoch}:
                    raise ValueError("decoded unique locators disagree with the body oracle")
                for locator in recovered:
                    entry = body_entries[locator]
                    if verify_row(entry.row(), locator, fixture.roots) != entry.body:
                        raise ValueError("decoded locator disagrees with verified body")
                counts["unique_body_locators"] += len(recovered)
    if pinned is not None and roots != pinned:
        raise ValueError("pinned epoch set disagrees with the workload")
    receipt = {
        "walletscale_input": SEED,
        "scripts": WATCHED_SCRIPTS,
        "epochs": len(fixture.epochs),
        "directory_live_keys": DIRECTORY_COUNT,
        "rows_per_shard": ROW_COUNT,
        "hint_bytes": KEY_BYTES,
        "authenticated_reply_bytes": PAYLOAD_BYTES + BRANCH_BYTES,
        "events_per_page": EVENTS_PER_PAGE,
    }
    for slots, modes in results.items():
        target = receipt if slots == PAGE_SLOTS else receipt.setdefault("fixed_2_page_tier", {})
        target["page_slots_per_lookup"] = slots
        for label, counts in modes.items():
            counts["page_dummy_replies"] = counts["page"] - counts["real_page_replies"]
            counts["row_payload_and_proof_bytes"] = (
                counts["hint"] * KEY_BYTES + (counts["directory"] + counts["page"]) * (PAYLOAD_BYTES + BRANCH_BYTES)
            )
            target[label] = dict(counts)
    return roots, receipt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--print-unpinned-roots", action="store_true")
    args = parser.parse_args()
    pinned = None if args.print_unpinned_roots else json.loads(PINNED_ROOTS.read_text())
    roots, receipt = run(pinned)
    print(json.dumps(roots if args.print_unpinned_roots else receipt, indent=2))


if __name__ == "__main__":
    main()
