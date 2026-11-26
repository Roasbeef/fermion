import math
import unittest

from simulations.walletscale.wallet import Counts, FIXTURE_BLOCKS, FIXTURE_START, generate, replay_fixtures


class WalletTest(unittest.TestCase):
    def test_targeted_and_hd_queries(self):
        args = dict(blocks=100, active_scripts=8, hit_density=0.025, seed=19)
        hd = generate(**args, receive_gap=6, change_gap=5)
        targeted = generate(**args, mode="targeted", targeted_queries=10)
        self.assertEqual((hd.receive_active, hd.change_active), (6, 2))
        self.assertEqual((hd.receive_queries, hd.change_queries, hd.query_scripts), (12, 7, 19))
        self.assertEqual(targeted.query_scripts, 10)
        self.assertEqual((targeted.receive_queries, targeted.change_queries), (0, 0))
        self.assertEqual(hd.matched_heights, targeted.matched_heights)
        self.assertEqual(hd.matched_blocks, 3)
        self.assertEqual(hd.target_hit_density, 0.025)
        self.assertEqual(hd.realized_hit_density, 0.03)
        self.assertEqual({script for script, _ in hd.epoch_counts(100)}, {*range(6), 12, 13})
        self.assertEqual({script for script, _ in targeted.epoch_counts(100)}, set(range(8)))

    def test_distinct_events_transactions_and_blocks(self):
        wallet = generate(blocks=1, active_scripts=24, hit_density=0.001, seed=9)
        self.assertEqual(wallet.matched_heights, (0,))
        self.assertGreater(wallet.event_count, wallet.transaction_count)
        self.assertGreater(wallet.transaction_count, wallet.matched_blocks)
        counts = wallet.epoch_counts(1)
        self.assertEqual(len(counts), 24)
        self.assertTrue(all(count.matched_blocks == 1 for count in counts.values()))
        self.assertEqual(sum(count.events for count in counts.values()), wallet.event_count)
        self.assertGreater(sum(count.transactions for count in counts.values()), wallet.transaction_count)
        self.assertTrue(any(len(tx.script_events) > 1 for tx in wallet.transactions))

    def test_epoch_alignment_and_peak(self):
        wallet = generate(blocks=8, active_scripts=1, hit_density=1, seed=2, start_height=46)
        counts = wallet.epoch_counts(10)
        self.assertEqual({(0, 4), (0, 5)}, set(counts))
        for epoch in (4, 5):
            transactions = [tx for tx in wallet.transactions if tx.height // 10 == epoch]
            events = sum(tx.script_events[0][1] for tx in transactions)
            self.assertEqual(counts[0, epoch], Counts(events, len(transactions), 4))
        self.assertEqual(wallet.max_epoch_events(10), max(count.events for count in counts.values()))
        explicit_origin = wallet.epoch_counts(10, origin=46)
        self.assertEqual(explicit_origin[0, 0], Counts(wallet.event_count, wallet.transaction_count, 8))
        self.assertEqual(wallet.max_epoch_events(10, origin=46), wallet.event_count)
        with self.assertRaises(ValueError):
            wallet.epoch_counts(0)

    def test_empty_wallet_and_input_constraints(self):
        wallet = generate(blocks=50, active_scripts=0, hit_density=0, seed=4)
        self.assertEqual(wallet.query_scripts, 40)
        self.assertEqual((wallet.event_count, wallet.transaction_count, wallet.matched_blocks), (0, 0, 0))
        self.assertEqual(wallet.max_epoch_events(1), 0)
        for active_scripts, hit_density in ((0, 0.001), (1, 0), (1, math.nan), (1, 1.1)):
            with self.subTest(active_scripts=active_scripts, hit_density=hit_density):
                with self.assertRaises(ValueError):
                    generate(blocks=50, active_scripts=active_scripts, hit_density=hit_density, seed=4)

    def test_clustered_workload(self):
        args = dict(blocks=525_960, active_scripts=200, hit_density=0.01, seed=12)
        dispersed = generate(**args)
        clustered = generate(**args, distribution="clustered")
        self.assertEqual(clustered, generate(**args, distribution="clustered"))
        self.assertNotEqual(dispersed.matched_heights, clustered.matched_heights)
        self.assertEqual(dispersed.matched_blocks, clustered.matched_blocks)
        dispersed_epochs = {height // 100 for height in dispersed.matched_heights}
        clustered_epochs = {height // 100 for height in clustered.matched_heights}
        self.assertLess(len(clustered_epochs), len(dispersed_epochs) / 2)

    def test_replay_preserves_measured_counts_and_heights(self):
        fixtures = replay_fixtures()
        self.assertEqual(len(fixtures), 6)
        expected = {
            "simple_user": 1_034,
            "cold_storage_vault": 761,
            "taproot_power_user": 7_124,
            "coinjoin_privacy_user": 8_131,
            "lightning_operator": 4_044,
            "custody_wallet": 11_216,
        }
        for name, wallet in fixtures.items():
            with self.subTest(name=name):
                self.assertEqual(wallet.matched_blocks, expected[name])
                self.assertEqual(wallet.transaction_count, expected[name])
                self.assertEqual(wallet.matched_blocks, wallet.reported_candidate_blocks - wallet.reported_false_positive_blocks)
                self.assertEqual(wallet.matched_heights, tuple(tx.height for tx in wallet.transactions))
                self.assertGreaterEqual(wallet.matched_heights[0], FIXTURE_START)
                self.assertLess(wallet.matched_heights[-1], FIXTURE_START + FIXTURE_BLOCKS)
                counts = wallet.epoch_counts(FIXTURE_BLOCKS, origin=FIXTURE_START)
                self.assertEqual(
                    tuple(counts[script, 0].matched_blocks for script in range(wallet.active_scripts)),
                    wallet.reported_script_hits,
                )
                self.assertEqual(wallet.event_count, sum(wallet.reported_script_hits))
        simple = fixtures["simple_user"]
        self.assertEqual(simple.matched_heights[0], 889_364)
        self.assertEqual(simple.example_heights, (920_419, 920_503, 920_578, 920_643))
        script = simple.reported_script_hits.index(len(simple.example_heights))
        self.assertEqual(
            tuple(tx.height for tx in simple.transactions if (script, 1) in tx.script_events),
            simple.example_heights,
        )
        alternate = replay_fixtures(seed=19)["simple_user"]
        self.assertEqual(simple.matched_heights, alternate.matched_heights)
        self.assertNotEqual(simple.transactions, alternate.transactions)


if __name__ == "__main__":
    unittest.main()
