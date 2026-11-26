"""Crossover sensitivity to historical filter and block sizes.

Run with python -m simulations.walletscale.era_thresholds at the repository root.
Archive geometry stays fixed to isolate changes in Bitcoin traffic.
"""

import argparse
from bisect import bisect_left, bisect_right
import json
from pathlib import Path

from . import history, run, wallet


def study():
    layout = run.Layout()
    weights = history.project(json.loads(history.CALIBRATION.read_text()))
    rows = []
    for total in (r for r in weights if r.row == "total"):
        eras = [r for r in weights if r.age == total.age and r.row == "era"]
        for density in (0.0001, 0.001, 0.01):
            w = wallet.generate(
                blocks=total.blocks, start_height=total.start_height, active_scripts=1,
                hit_density=density, mode="targeted", targeted_queries=1,
                distribution="dispersed", seed=7,
            )
            true_payload = 0.0
            for era in eras:
                hits = (bisect_right(w.matched_heights, era.stop_height)
                        - bisect_left(w.matched_heights, era.start_height))
                true_payload += hits * era.full_block_bytes / era.blocks
            true_mean = true_payload / w.matched_blocks
            false_mean = (total.full_block_bytes - true_payload) / (w.blocks - w.matched_blocks)
            for bound in ("lower", "upper"):
                filter_total = getattr(total, f"filter_payload_{bound}_bytes")
                result = run.lookup_thresholds(w, layout, filter_total / w.blocks, true_mean, false_mean)
                rows.append(dict(
                    age=total.age, start_height=w.start_height, end_height=total.stop_height,
                    density=density, matched_blocks=w.matched_blocks, filter_payload_case=bound,
                    filter_payload_bytes=filter_total, mean_true_block_bytes=round(true_mean),
                    mean_nonhit_block_bytes=round(false_mean), **result,
                ))
    return rows


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=run.HERE/"era_thresholds.csv")
    run.write_csv(parser.parse_args().output, study())
