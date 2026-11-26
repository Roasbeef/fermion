import unittest

from simulations.walletscale import era_thresholds


class HistoricalCrossoversTest(unittest.TestCase):
    def test_observed_cohorts_and_unmeasured_payloads(self):
        rows = era_thresholds.study()
        pairs = {(r["age"], r["density"], r["filter_payload_case"]): r for r in rows}
        self.assertEqual(len(pairs), 24)
        for horizon in ("1_month", "1_year", "5_years", "10_years"):
            for density in (0.0001, 0.001, 0.01):
                lower, upper = (pairs[horizon, density, case] for case in ("lower", "upper"))
                with self.subTest(horizon=horizon, density=density):
                    self.assertTrue(lower["served"] and upper["served"])
                    self.assertEqual(lower["matched_blocks"], upper["matched_blocks"])
                    for key in ("filter_payload_bytes", "xor_max_scripts", "ypir_max_scripts"):
                        self.assertLessEqual(lower[key], upper[key])
                        if horizon in ("1_month", "1_year"):
                            self.assertEqual(lower[key], upper[key])
                    if horizon in ("5_years", "10_years"):
                        self.assertLess(lower["filter_payload_bytes"], upper["filter_payload_bytes"])
