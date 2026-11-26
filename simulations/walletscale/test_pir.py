import unittest

try:
    from .pir import calibrate, model_wallet, table_costs
except ImportError:
    from pir import calibrate, model_wallet, table_costs


def scenario(**overrides):
    base = dict(
        first_height=63, last_height=128, epoch_blocks=64, scripts=5,
        directory_rows=3000, archive_events=6000, page_budget=11,
    )
    return model_wallet(**(base | overrides))


class PIRTest(unittest.TestCase):
    def test_matches_checked_in_receipt(self):
        rows = calibrate()
        self.assertEqual(len(rows), 8)
        for native, dirs, events, logical, width in (
            (2048, 930, 1856, 1870, 864), (4096, 1954, 3904, 3918, 896),
        ):
            exact = scenario(
                first_height=100, last_height=163, epoch_alignment_height=100,
                directory_rows=dirs, archive_events=events, logical_rows=logical,
            )
            self.assertEqual(exact["logical_rows_per_costed_shard"], logical)
            self.assertEqual(exact["logical_row_bytes"], width)
            for backend in ("xor", "ypir"):
                baseline = next(
                    r for r in rows if r["native_rows"] == native and r["backend"] == backend
                    and r["workload"] == "empty-discovery"
                )
                self.assertEqual(exact[backend]["upload_bytes"], baseline["upload_bytes"])
                self.assertEqual(exact[backend]["download_bytes"], baseline["download_bytes"])

    def test_pinned_epoch_boundaries_and_shard_fanout(self):
        routed = scenario()
        full = scenario(shard_policy="all")
        self.assertEqual(routed["epochs"], 3)
        self.assertEqual(routed["script_epoch_lookups"], 15)
        self.assertEqual(routed["shards_per_epoch"], 2)
        self.assertEqual(routed["table_lookups"], 15)
        self.assertEqual(full["table_lookups"], 30)
        self.assertEqual(routed["directory_reads"], 15 * 11)
        self.assertEqual(routed["page_reads"], 15 * 11)
        for backend in ("xor", "ypir"):
            self.assertEqual(full[backend]["total_bytes"], 2 * routed[backend]["total_bytes"])

    def test_page_budget_overflow_pays_padded_schedule(self):
        fits = scenario(max_wallet_events_per_epoch=66)
        truncated = scenario(max_wallet_events_per_epoch=67)
        self.assertTrue(fits["complete"])
        self.assertFalse(truncated["complete"])
        self.assertEqual(truncated["status"], "page_budget_exceeded")
        self.assertEqual(truncated["xor"]["total_bytes"], fits["xor"]["total_bytes"])

    def test_out_of_profile_and_impossible_layouts(self):
        for case in (
            scenario(max_rows_per_shard=8192),
            scenario(directory_rows=1, archive_events=4095 * 6 + 1),
            scenario(max_wallet_events_per_epoch=4095 * 6 + 1),
            scenario(directory_rows=4, archive_events=24, event_pages=4,
                     max_wallet_events_per_epoch=18),
        ):
            self.assertEqual(case["status"], "impossible")
            self.assertIsNone(case["ypir"])
        with self.assertRaises(ValueError):
            table_costs(2000, 4097, 1)

    def test_empty_manifest_and_ypir_padding(self):
        empty = scenario(directory_rows=0, archive_events=0)
        self.assertEqual(empty["reads"], 0)
        self.assertEqual(empty["xor"]["total_bytes"], 0)
        exact = table_costs(930, 1870, 1)
        ypir = exact["ypir"]
        self.assertEqual(ypir["native_rows"], 2048)
        self.assertEqual(ypir["filler_bytes"] + ypir["row_tail_padding_bytes"],
                         ypir["padding_bytes"])
        self.assertEqual(ypir["padding_bytes"], 5724352)


if __name__ == "__main__":
    unittest.main()
