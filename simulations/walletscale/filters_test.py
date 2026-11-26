import unittest

from simulations.walletscale.filters import (
    BIP158_M,
    FIXTURE_BLOCKS,
    FIXTURE_START,
    MAINNET_BLOCK_BYTES,
    MAINNET_FILTER_BYTES,
    MIB,
    bip157,
    false_positive_probability,
    load_fixtures,
    progressive,
    range_prefilter,
)


class FilterModelTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.fixtures = load_fixtures()

    def test_fixture_reproduces_observed_totals(self):
        ordinary = self.fixtures["simple_user"]
        observed = ordinary.observed_cost()
        self.assertEqual(ordinary.hit_heights[0], 889_364)
        self.assertEqual(ordinary.hit_heights[-1], 939_286)
        self.assertEqual((observed.true_blocks, observed.false_positive_blocks), (1034, 3))
        self.assertEqual(observed.candidate_blocks, 1037)
        self.assertAlmostEqual(observed.filter_bytes / MIB, 972.147)
        self.assertAlmostEqual(observed.candidate_block_bytes / MIB, 1572.11)
        self.assertAlmostEqual(observed.total_bytes / MIB, 2544.257)
        self.assertAlmostEqual(observed.filter_bytes / FIXTURE_BLOCKS, MAINNET_FILTER_BYTES)
        self.assertAlmostEqual(
            self.fixtures["lightning_operator"].mean_candidate_block_bytes, MAINNET_BLOCK_BYTES,
        )

    def test_distinct_hits_and_absent_blocks(self):
        model = bip157(
            100, 10, 1, [100, 100, 109],
            filter_bytes_per_block=100, block_bytes=1000, false_positive_block_bytes=2000,
        )
        self.assertEqual(model.filter_bytes, 1000)
        self.assertEqual(model.true_blocks, 2)
        self.assertAlmostEqual(model.false_positive_blocks, 8 / BIP158_M)
        self.assertAlmostEqual(model.candidate_block_bytes, 2000 + 16_000 / BIP158_M)
        self.assertEqual(model.authentication_bytes, (57 + 58) + (61 + 90 + 320))
        self.assertAlmostEqual(
            model.wire_overhead_bytes, 61 + 10 * 58 + model.candidate_blocks * 85,
        )
        self.assertAlmostEqual(
            model.total_bytes,
            model.filter_bytes + model.candidate_block_bytes
            + model.authentication_bytes + model.wire_overhead_bytes,
        )

    def test_full_and_partial_filter_requests_and_checkpoints(self):
        model = bip157(1000, 2001, 1, (), filter_bytes_per_block=253)
        self.assertAlmostEqual(
            model.wire_overhead_bytes, 3 * 61 + 2001 * 60 + model.candidate_blocks * 85,
        )
        self.assertEqual(model.authentication_bytes, 115 + 3 * 32 + 153 + 151 + 2001 * 32)

    def test_range_counts_observed_fixture_occupancy(self):
        for name, expected in (("simple_user", (760, 184)), ("taproot_power_user", (2267, 197))):
            fixture = self.fixtures[name]
            for width, ranges, occupied in zip((16, 256), (3126, 197), expected):
                with self.subTest(name=name, width=width):
                    model = range_prefilter(
                        FIXTURE_START, FIXTURE_BLOCKS, fixture.watch_scripts, fixture.hit_heights,
                        range_blocks=width, range_size_ratio=0.5, proof_bytes=223_455,
                        block_bytes=fixture.mean_candidate_block_bytes,
                    )
                    self.assertEqual(model.total_ranges, ranges)
                    self.assertEqual(model.occupied_ranges, occupied)
                    self.assertEqual(model.true_blocks, len(fixture.hit_heights))
                    self.assertAlmostEqual(
                        model.expected_opened_ranges,
                        occupied + (ranges - occupied) * false_positive_probability(
                            fixture.watch_scripts,
                        ),
                    )
                    if occupied == ranges:
                        self.assertEqual(model.expected_scanned_blocks, FIXTURE_BLOCKS)

    def test_clustered_hits_scan_fewer_children_than_dispersed_hits(self):
        settings = dict(range_blocks=4, range_size_ratio=0.5, proof_bytes=123)
        clustered = range_prefilter(2, 10, 1, [4, 5, 6], **settings)
        dispersed = range_prefilter(2, 10, 1, [2, 6, 10], **settings)
        classic = bip157(2, 10, 1, [4, 5, 6])
        self.assertEqual((clustered.total_ranges, clustered.occupied_ranges), (3, 1))
        self.assertEqual(dispersed.occupied_ranges, 3)
        self.assertAlmostEqual(clustered.expected_scanned_blocks, 4 + 6 / BIP158_M)
        self.assertAlmostEqual(clustered.false_positive_blocks, (1 + 6 / BIP158_M) / BIP158_M)
        self.assertEqual(dispersed.expected_scanned_blocks, 10)
        self.assertEqual(clustered.true_blocks, dispersed.true_blocks)
        self.assertLess(clustered.filter_bytes, dispersed.filter_bytes)
        self.assertEqual(clustered.range_filter_bytes, classic.filter_bytes / 2)
        self.assertEqual(clustered.authentication_bytes, classic.authentication_bytes + 123)

    def test_empty_and_invalid_inputs(self):
        self.assertEqual(bip157(50, 0, 24, ()).total_bytes, 0)
        self.assertEqual(
            range_prefilter(
                50, 0, 24, (), range_blocks=16, range_size_ratio=0.5, proof_bytes=1,
            ).total_bytes, 0,
        )
        self.assertEqual(bip157(100, 10, 0, ()).candidate_blocks, 0)
        with self.assertRaisesRegex(ValueError, "inside the scanned interval"):
            bip157(100, 10, 1, [110])
        with self.assertRaisesRegex(ValueError, "at least one watched script"):
            bip157(100, 10, 0, [109])

    def test_progressive_keeps_observed_candidates_and_payloads(self):
        fixture = self.fixtures["simple_user"]
        observed = fixture.observed_cost()
        model = progressive(
            FIXTURE_START, FIXTURE_BLOCKS, fixture.watch_scripts, fixture.hit_heights,
            baseline=observed,
        )
        self.assertEqual(model.candidate_blocks, 1037)
        self.assertEqual(model.false_positive_blocks, 3)
        self.assertEqual(model.candidate_block_bytes, observed.candidate_block_bytes)
        self.assertEqual(model.catalog_bytes, 50_000 * 96 + 13 * 12)
        self.assertGreater(model.expected_refined_blocks, model.candidate_blocks)
        self.assertLess(model.expected_refined_blocks, FIXTURE_BLOCKS)
        self.assertEqual(model.filter_bytes, model.stage_zero_bytes + model.refinement_bytes)

    def test_progressive_framing_charges_every_refinement(self):
        baseline = bip157(70, 2, 1, [70, 71], filter_bytes_per_block=10, block_bytes=200)
        model = progressive(70, 2, 1, [70, 71], baseline=baseline, elements_per_block=3)
        # Three items require 4 coarse bytes and 2 bytes at each refinement.
        self.assertEqual(model.stage_zero_bytes, 2 * 4)
        self.assertEqual(model.refinement_bytes, 2 * 3 * 2)
        self.assertEqual(model.expected_refined_blocks, 2)
        # Each of the four stages has one grouped request and two responses.
        self.assertEqual(model.wire_overhead_bytes, 4 * (26 + 2 * 32 + 2 * 59) + 2 * 85)
        self.assertEqual(model.authentication_bytes, baseline.authentication_bytes + 12 + 2 * 96)

    def test_progressive_catalog_file_boundary_and_quiet_zero_watch(self):
        baseline = bip157(0, 4097, 0, ())
        model = progressive(0, 4097, 0, (), baseline=baseline)
        self.assertEqual(model.catalog_bytes, 2 * 12 + 4097 * 96)
        self.assertEqual(model.expected_refined_blocks, 0)
        self.assertEqual(model.refinement_bytes, 0)
        self.assertGreater(model.stage_zero_bytes, 0)
        with self.assertRaisesRegex(ValueError, "same interval and true hits"):
            progressive(0, 4096, 0, (), baseline=baseline)


if __name__ == "__main__":
    unittest.main()
