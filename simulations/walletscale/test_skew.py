import unittest

if __package__:
    from . import skew
else:
    import skew


class SkewControlsTest(unittest.TestCase):
    def test_reuse_preserves_transactions_and_total_events(self):
        base = skew.baseline(365, 0.01, "clustered")
        focused = skew.assign_scripts(base, 0.90)

        def shape(wallet):
            return [(tx.height, sum(n for _, n in tx.script_events)) for tx in wallet.transactions]

        self.assertEqual(shape(base), shape(focused))
        self.assertEqual(base.matched_heights, focused.matched_heights)
        events = sum(count for tx in focused.transactions for script, count in tx.script_events
                     if script == skew.FOCUSED_SCRIPT)
        self.assertLessEqual(abs(events - 0.9 * base.event_count), 0.5)

    def test_relocating_recent_activity_preserves_per_epoch_peak(self):
        base = skew.assign_scripts(skew.baseline(365, 0.01, "clustered"), 0.90)
        short = skew.lifetime(base, 30, 30)
        old = skew.lifetime(base, 3650, 30)
        self.assertNotEqual(short.start_height, old.start_height)
        self.assertEqual(short.matched_heights, old.matched_heights)
        self.assertEqual(short.transactions, old.transactions)
        self.assertEqual(short.max_epoch_events(2016), old.max_epoch_events(2016))
