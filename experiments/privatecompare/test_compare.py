from pathlib import Path
import json
import unittest

from . import compare, duet, skrrt


class TransferTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.receipt = compare.compare()

    def test_reproduces_checked_in_tables(self):
        here = Path(__file__).resolve().parent
        self.assertEqual(self.receipt, json.loads((here/"comparison.json").read_text()))
        self.assertEqual(self.receipt["controls"]["progressive_bytes"], 679426601)

    def test_paper_payloads_match_all_four_rounded_totals(self):
        measured_kb = [365.6, 853.5, 370.2, 911.4]
        for p, kb in zip(skrrt.PAPER, measured_kb, strict=True):
            self.assertEqual(round((p.up + p.down)/1000, 1), kb)

    def test_stripes_cover_all_rows_and_read_every_column(self):
        for case in self.receipt["cases"]:
            compact = case["directory"] == "boundaries"
            tables = compare.tables(5037, 1601, case["page_slots"], compact, 16)
            for table in tables:
                stripes = case["skrrt"]["table_plans"][table.label]
                self.assertEqual(sum(s["columns"] for s in stripes),
                                 skrrt.ceildiv(table.record_bytes, 64))
                for s in stripes:
                    for row in (0, table.rows - 1):
                        cells = skrrt.physical_indices(row, table.rows, s["columns"])
                        self.assertEqual(len(set(cells)), s["columns"])
                        self.assertTrue(all(c % table.rows == row for c in cells))
                        self.assertLess(max(cells), s["paper_rows"])
                    for stage in s["stages"]:
                        self.assertGreaterEqual(stage["batches32"]*32 + stage["batches256"]*256,
                                                stage["targets"])

    def test_duet_eviction_accounting_and_capacity(self):
        table = compare.Table("sample", 79, 120, (compare.Stage("read", 10, 1),))
        calc = duet.table_cost(table, duet.Tree(4, 10, 40), 2)
        self.assertEqual(calc["block_bytes_with_id"], 128)
        self.assertEqual(calc["evictions_clean_start"], 2)
        self.assertEqual(calc["split_offline_client_bytes_per_eviction"], 32 * (240**2 + 1))
        too_big = compare.Table("sample", 80, 120, table.stages)
        with self.assertRaises(ValueError):
            duet.table_cost(too_big, duet.Tree(4, 10, 40), 2)
