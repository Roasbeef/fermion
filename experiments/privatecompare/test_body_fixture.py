from collections import Counter
from dataclasses import replace
import unittest

from .body_fixture import (
    BASE_BODY_SLOTS_PER_EPOCH,
    BLOCK_TX_COUNT,
    BODY_CAPACITY,
    BODY_SLOT_SENSITIVITY,
    DUMMY,
    DUMMY_OFFSET,
    ROW_HEADER,
    TREE_DEPTH,
    base_tree,
    build_fixture,
    epoch_schedule,
    hash256,
    result_dict,
    verify_row,
)


class BodyFixtureTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.fixture = build_fixture()

    def test_bounded_replay(self):
        fixture = self.fixture
        receipt = result_dict(fixture)
        self.assertEqual(len(fixture.roots), 53)
        self.assertEqual(receipt["unique_bodies_verified"], 64)
        self.assertEqual(receipt["epochs"], 27)
        self.assertEqual(receipt["peak_real_bodies_per_epoch"], 10)
        self.assertEqual(receipt["base_schedule"]["overflow_epochs"], {441: 9, 458: 10})
        with self.assertRaisesRegex(ValueError, "capacity exceeded"):
            fixture.recover(BASE_BODY_SLOTS_PER_EPOCH)
        scheduled_offsets = [
            locator.offset if locator is not None else DUMMY_OFFSET
            for _, locators in epoch_schedule(fixture.entries, fixture.epochs, BODY_SLOT_SENSITIVITY)
            for locator in locators
        ]
        self.assertEqual(len(scheduled_offsets), 432)
        self.assertEqual(Counter(scheduled_offsets)[DUMMY_OFFSET], 368)
        self.assertEqual(receipt["stripped_tx_bytes_histogram"], {82: 48, 113: 16})

    def test_roots_recompute_from_full_trees(self):
        # Independently rebuild each complete fixture tree without the sparse overlay.
        leaves = base_tree()[0]
        for height, root in self.fixture.roots.items():
            level = list(leaves)
            self.assertEqual(len(level), BLOCK_TX_COUNT)
            for entry in self.fixture.entries:
                if entry.locator.height == height:
                    level[entry.locator.position] = hash256(entry.body)
            for _ in range(TREE_DEPTH):
                level = [hash256(left + right) for left, right in zip(level[::2], level[1::2])]
            self.assertEqual(level, [root])

    def test_tampered_rows_fail(self):
        fixture = self.fixture
        entry = fixture.entries[0]
        row = entry.row()
        for byte_offset, reason in (
            (3, "wrong locator"),
            (5, "wrong locator"),
            (6, "out of range row fields"),
            (ROW_HEADER.size, "wrong stripped txid"),
            (ROW_HEADER.size + len(entry.body), "wrong Merkle root"),
            (len(row) - 1, "nonzero padding"),
        ):
            with self.subTest(byte_offset=byte_offset):
                tampered = bytearray(row)
                tampered[byte_offset] ^= 0xff
                with self.assertRaisesRegex(ValueError, reason):
                    verify_row(bytes(tampered), entry.locator, fixture.roots)

        with self.assertRaisesRegex(ValueError, "wrong row width"):
            verify_row(row[:-1], entry.locator, fixture.roots)
        with self.assertRaisesRegex(ValueError, "wrong Merkle root"):
            verify_row(row, entry.locator, {entry.locator.height: bytes(32)})
        with self.assertRaisesRegex(ValueError, "nonzero dummy row"):
            verify_row(row, None, fixture.roots)
        with self.assertRaisesRegex(ValueError, "wrong locator"):
            verify_row(DUMMY, entry.locator, fixture.roots)
        self.assertIsNone(verify_row(DUMMY, None, fixture.roots))

    def test_body_cutoff(self):
        entry = self.fixture.entries[0]
        self.assertEqual(len(replace(entry, body=bytes(BODY_CAPACITY)).row()), len(DUMMY))
        with self.assertRaisesRegex(ValueError, "compact row capacity"):
            replace(entry, body=bytes(BODY_CAPACITY + 1)).row()


if __name__ == "__main__":
    unittest.main()
