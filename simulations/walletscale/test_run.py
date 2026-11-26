import unittest

if __package__:
    from . import run
else:
    import run


class ThresholdTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.thresholds = {
            (row["age_days"], row["target_density"], row["distribution"]): row
            for row in run.thresholds()
        }
        cls.layout = run.Layout()

    def test_public_body_thresholds_bracket_direct_measurements(self):
        cases = (
            (30, 0.0, "dispersed"),
            (365, 0.01, "dispersed"),
            (1825, 0.001, "clustered"),
        )
        for days, density, arrangement in cases:
            row = self.thresholds[days, density, arrangement]
            workload = run.generate(days, int(density > 0), density, arrangement, 7)
            peak = workload.max_epoch_events(self.layout.epoch)
            self.assertTrue(row["served"])
            for backend in ("xor", "ypir"):
                with self.subTest(days=days, density=density, arrangement=arrangement, backend=backend):
                    maximum = row[f"{backend}_max_scripts"]
                    self.assertGreater(maximum, 0)
                    last_win = run.measure(workload, maximum, "", "test", 7, peak, self.layout)
                    first_loss = run.measure(workload, maximum + 1, "", "test", 7, peak, self.layout)
                    field = f"{backend}_public_body_bytes"
                    self.assertLess(last_win[field], last_win["bip157_bytes"])
                    self.assertGreaterEqual(first_loss[field], first_loss["bip157_bytes"])

    def test_page_budget_failure_has_no_break_even(self):
        days, density, arrangement = 365, 0.01, "clustered"
        row = self.thresholds[days, density, arrangement]
        workload = run.generate(days, 1, density, arrangement, 7)
        peak = workload.max_epoch_events(self.layout.epoch)
        measured = run.measure(workload, 1, "", "test", 7, peak, self.layout)
        self.assertFalse(row["served"])
        self.assertEqual(measured["status"], "unserved")
        for backend in ("xor", "ypir"):
            self.assertIsNone(row[f"{backend}_max_scripts"])
            self.assertIsNone(measured[f"{backend}_public_body_bytes"])

    def test_public_cold_bytes_include_descriptors_and_bodies_once(self):
        workload = run.generate(30, 1, 0.001, "dispersed", 7)
        peak = workload.max_epoch_events(self.layout.epoch)
        scripts = 41
        row = run.measure(workload, scripts, "", "test", 7, peak, self.layout)
        shards = row["shards_per_epoch"]
        descriptor = 32 + self.layout.manifest_bytes + 32 * (shards - 1).bit_length()
        public_descriptors = row["epochs"] * min(shards, scripts) * descriptor
        self.assertEqual(row["manifest_allowance"], public_descriptors)
        for backend in ("xor", "ypir"):
            locator = row[f"{backend}_locator_up"] + row[f"{backend}_locator_down"]
            self.assertEqual(
                row[f"{backend}_public_body_bytes"],
                locator + public_descriptors + row["clear_body_bytes"],
            )
            self.assertEqual(
                row[f"{backend}_public_blocks_bytes"],
                locator + public_descriptors + row["full_body_bytes"],
            )
            self.assertEqual(
                row[f"{backend}_allshards_body_bytes"],
                locator * shards + row["epochs"] * shards * descriptor + row["clear_body_bytes"],
            )


if __name__ == "__main__":
    unittest.main()
