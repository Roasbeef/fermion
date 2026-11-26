import json
import unittest

from .directory_fixture import (
    DIRECTORY_COUNT, DUMMY_INDEX, PAGE_SLOTS, PAYLOAD_BYTES, PINNED_ROOTS, PROBES,
    Entry, Locator, Manifest, Shard, Tree, lookup, run, script_key,
)


class DirectoryTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.key = script_key(0)
        cls.event = (Locator(1, 1, bytes(range(32))), 0)
        cls.shard = Shard(0, {cls.key: [cls.event]})

    def check(self, key, status, routed, read=None, shard=None, page_slots=PAGE_SLOTS):
        shard = shard or self.shard
        calls = []

        def record(kind, index):
            calls.append((kind, index))
            return (read or shard.read)(kind, index)

        result = lookup(shard.manifest, key, record, routed, page_slots)
        schedule = ("hint",) * PROBES + ("directory",) * 2 if routed else ("directory",) * PROBES
        self.assertEqual(result.schedule, schedule + ("page",) * page_slots)
        self.assertEqual(result.schedule, tuple(kind for kind, _ in calls))
        self.assertEqual(result.status, status)
        return result, calls

    def test_pinned_workload(self):
        _, receipt = run(json.loads(PINNED_ROOTS.read_text()))
        for label in ("ordinary", "routed"):
            self.assertEqual(receipt[label]["present"], 18)
            self.assertEqual(receipt[label]["absent"], 1089)
            self.assertEqual(receipt[label]["unique_body_locators"], 64)
            self.assertEqual(receipt["fixed_2_page_tier"][label]["unique_body_locators"], 64)

    def test_inclusion_and_boundary_absence(self):
        for routed in (False, True):
            result, calls = self.check(self.key, "present", routed)
            self.assertEqual(result.events, (self.event,))
            if routed:
                self.assertEqual(calls[PROBES + 1], ("directory", DUMMY_INDEX))

            for key, expected in ((bytes(32), (DUMMY_INDEX, 0)),
                                  (b"\xff" * 32, (DIRECTORY_COUNT - 1, DUMMY_INDEX))):
                with self.subTest(routed=routed, key=key.hex()):
                    _, calls = self.check(key, "absent", routed)
                    if routed:
                        self.assertEqual(tuple(index for _, index in calls[PROBES:PROBES+2]), expected)
                    self.assertTrue(all(index == DUMMY_INDEX for _, index in calls[-PAGE_SLOTS:]))

    def test_first_and_last_key_inclusion(self):
        for index in (0, DIRECTORY_COUNT - 1):
            key = self.shard.read("hint", index)
            for routed in (False, True):
                self.check(key, "present", routed)

    def test_malicious_hints_cannot_hide_a_present_key(self):
        def lie(kind, index):
            if kind == "hint" and index != DUMMY_INDEX:
                return b"\xff" * 32
            return self.shard.read(kind, index)

        result, calls = self.check(self.key, "rejected", True, lie)
        self.assertEqual(calls[PROBES:PROBES+2], [("directory", DUMMY_INDEX), ("directory", 0)])
        self.assertEqual(result.events, ())
        self.assertTrue(all(index == DUMMY_INDEX for _, index in calls[-PAGE_SLOTS:]))

    def test_malicious_hint_cannot_claim_false_inclusion(self):
        missing = bytes(32)

        def lie(kind, index):
            return missing if kind == "hint" else self.shard.read(kind, index)

        result, calls = self.check(missing, "rejected", True, lie)
        self.assertEqual(calls[PROBES + 1], ("directory", DUMMY_INDEX))
        self.assertEqual(result.events, ())

    def test_wrong_adjacent_interior_bracket_is_rejected(self):
        def lie(kind, index):
            if kind == "hint" and index != DUMMY_INDEX:
                return bytes(32) if index < 24 else b"\xff" * 32
            return self.shard.read(kind, index)

        result, calls = self.check(self.key, "rejected", True, lie)
        self.assertEqual(calls[PROBES:PROBES+2], [("directory", 23), ("directory", 24)])
        self.assertEqual(result.events, ())

    def test_authentication_detects_proof_mutation(self):
        for target in ("directory", "page"):
            for routed in (False, True):
                with self.subTest(target=target, routed=routed):
                    def mutate(kind, index):
                        row = self.shard.read(kind, index)
                        if kind == target:
                            return row[:PAYLOAD_BYTES] + bytes((row[PAYLOAD_BYTES] ^ 1,)) + row[PAYLOAD_BYTES+1:]
                        return row

                    result, _ = self.check(self.key, "rejected", routed, mutate)
                    self.assertEqual(result.events, ())

    def test_valid_proof_for_wrong_index_is_rejected(self):
        def substitute(kind, index):
            return self.shard.read(kind, 23 if kind == "directory" else index)

        for routed in (False, True):
            self.check(self.key, "rejected", routed, substitute)

    def test_missing_and_mutated_page_keep_full_schedule(self):
        for routed in (False, True):
            for omission in (False, True):
                with self.subTest(routed=routed, omission=omission):
                    def read(kind, index):
                        if kind == "page" and index != DUMMY_INDEX:
                            if omission:
                                raise OSError("simulated missing reply")
                            return self.shard.read(kind, DUMMY_INDEX)
                        return self.shard.read(kind, index)

                    result, calls = self.check(self.key, "rejected", routed, read)
                    self.assertEqual(result.events, ())
                    self.assertTrue(all(index == DUMMY_INDEX for _, index in calls[-PAGE_SLOTS+1:]))

    def test_insufficient_tier_keeps_fixed_schedule(self):
        shard = Shard(0, {self.key: [(self.event[0], i) for i in range(7)]})
        for routed in (False, True):
            result, calls = self.check(self.key, "rejected", routed, shard=shard, page_slots=1)
            self.assertEqual(calls[-1], ("page", DUMMY_INDEX))
            self.assertEqual(result.events, ())
            result, _ = self.check(self.key, "present", routed, shard=shard, page_slots=2)
            self.assertEqual(len(result.events), 7)

    def test_foreign_epoch_root_is_rejected(self):
        foreign = Shard(1, {})
        for routed in (False, True):
            self.check(self.key, "rejected", routed, foreign.read)

    def test_authenticated_malformed_extent_is_rejected(self):
        for extent in (Entry(self.key, DUMMY_INDEX, 1, 1), Entry(self.key, DIRECTORY_COUNT, 2, 1)):
            with self.subTest(extent=extent):
                malformed = Shard(0, {self.key: [self.event]})
                payloads = list(malformed.tree.payloads)
                index = next(i for i in range(DIRECTORY_COUNT) if malformed.read("hint", i) == self.key)
                payloads[index] = extent.payload()
                malformed.tree = Tree(malformed.manifest.domain, payloads)
                malformed.manifest = Manifest(0, malformed.tree.root)
                for routed in (False, True):
                    self.check(self.key, "rejected", routed, shard=malformed)


if __name__ == "__main__":
    unittest.main()
