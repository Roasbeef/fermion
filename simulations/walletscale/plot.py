"""Render the sampled BIP157-to-XOR transfer crossover from chart.csv."""

import argparse
import csv
import math
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt
from matplotlib.colors import LinearSegmentedColormap, Normalize
from matplotlib.patches import Patch, Rectangle


BACKGROUND = "#FCFBF8"
INK = "#182C3E"
MUTED = "#475C6A"
UNSERVED = {"facecolor": "#ECEAE6", "edgecolor": "#8B9298", "hatch": "///"}


def load_chart(path):
    with path.open(newline="", encoding="utf-8") as source:
        records = list(csv.DictReader(source))
    if not records:
        raise ValueError("Empty chart CSV")
    samples = {}
    for record in records:
        key = (float(record["target_density"]), float(record["age_days"]), int(record["gap"]))
        if key in samples:
            raise ValueError(f"Duplicate chart sample {key}")
        samples[key] = record
    densities, ages, gaps = (sorted(set(values)) for values in zip(*samples))
    if len(densities) != 4 or len(samples) != len(densities) * len(ages) * len(gaps):
        raise ValueError("Expected four density panels on a complete age and gap grid")
    return samples, densities, ages, gaps


def age_label(days):
    if days % 365 == 0:
        return f"{days / 365:g} y"
    return f"{days:g} d"


def draw_panel(ax, samples, density, ages, gaps, scale):
    """Draw equal-width cells for the discrete samples."""
    ypir_wins = 0
    for y, gap in enumerate(gaps):
        for x, age in enumerate(ages):
            record = samples[density, age, gap]
            position = (x - 0.5, y - 0.5)
            bip = float(record["bip157_bytes"] or math.inf)
            ypir = float(record["ypir_public_body_bytes"] or math.inf)
            if record["status"] == "unserved":
                ax.add_patch(Rectangle(position, 1, 1, linewidth=1, **UNSERVED))
                if math.isfinite(bip) and ypir < bip:
                    ypir_wins += 1
                    ax.text(x, y, "◆", color=INK, ha="center", va="center", fontsize=9)
                continue
            if record["status"] != "served":
                raise ValueError(f"Unexpected chart status {record['status']!r}")
            xor = float(record["xor_public_body_bytes"])
            if not math.isfinite(bip) or not math.isfinite(xor) or min(bip, xor) <= 0:
                raise ValueError("Served cells require finite positive BIP157 and XOR totals")
            ratio = bip / xor
            color_value = math.log2(ratio)
            face = scale.to_rgba(color_value)
            ax.add_patch(Rectangle(position, 1, 1, facecolor=face, edgecolor=BACKGROUND, linewidth=2))
            red, green, blue, _ = face
            luminance = 0.2126 * red + 0.7152 * green + 0.0722 * blue
            color = "white" if luminance < 0.48 else INK
            ypir_cheapest = ypir < min(bip, xor)
            ypir_wins += ypir_cheapest
            suffix = " ◆" if ypir_cheapest else ""
            if ratio >= 100:
                ratio_label = f"{ratio:,.0f}"
            else:
                precision = 3 if 0.9 <= ratio <= 1.1 else 2
                ratio_label = f"{ratio:.{precision}g}"
            ax.text(x, y, f"{ratio_label}×{suffix}", color=color, ha="center", va="center",
                    fontsize=9, fontweight="semibold")
    ax.set(xlim=(-0.5, len(ages) - 0.5), ylim=(-0.5, len(gaps) - 0.5))
    ax.set_xticks(range(len(ages)), [age_label(age) for age in ages])
    ax.set_yticks(range(len(gaps)), [
        f"{gap:,} ({int(samples[density, ages[0], gap]['query_scripts']):,})" if gap else "Known (1)"
        for gap in gaps
    ])
    ax.set_title(f"{density:.2%} target hit density", loc="left", color=INK, fontweight="bold", pad=10)
    ax.tick_params(length=0, labelcolor=MUTED, pad=5)
    for spine in ax.spines.values():
        spine.set_visible(False)
    return ypir_wins


def render(input_path, output_path):
    samples, densities, ages, gaps = load_chart(input_path)
    palette = LinearSegmentedColormap.from_list(
        "filter_to_xor", [(0, "#9A421F"), (1 / 12, "#F1C09E"), (2 / 12, "#F4F3EB"),
                          (6 / 12, "#A8DAD2"), (1, "#14675E")],
    )
    scale = plt.cm.ScalarMappable(norm=Normalize(vmin=-2, vmax=10), cmap=palette)
    fig, grid = plt.subplots(2, 2, figsize=(10.8, 7.8))
    fig.patch.set_facecolor(BACKGROUND)
    fig.subplots_adjust(left=0.17, right=0.95, top=0.83, bottom=0.26, wspace=0.41, hspace=0.45)
    ypir_wins = sum(
        draw_panel(ax, samples, density, ages, gaps, scale)
        for ax, density in zip(grid.flat, densities)
    )
    fig.text(0.17, 0.965, "When does XOR use less bandwidth than BIP157?",
             color=INK, fontsize=19, fontweight="bold", va="top")
    fig.text(0.17, 0.913, "Modeled restore with 14-day archive epochs and an 11-page budget per script and epoch",
             color=MUTED, fontsize=11, va="top")
    fig.text(0.035, 0.54, "HD gap per branch (watched scripts)", rotation=90, ha="center", va="center",
             color=INK)
    fig.text(0.56, 0.212, "Wallet age", ha="center", color=INK)

    bar_ax = fig.add_axes((0.17, 0.15, 0.48, 0.019))
    bar = fig.colorbar(scale, cax=bar_ax, orientation="horizontal", extend="both",
                       ticks=[-2, 0, 2, 4, 6, 8, 10])
    bar.ax.set_xticklabels(["1/4×", "1×", "4×", "16×", "64×", "256×", "1,024×"])
    bar.ax.tick_params(length=0, labelsize=9, labelcolor=MUTED, pad=4)
    bar.outline.set_visible(False)
    fig.text(0.17, 0.177, "BIP157 uses fewer bytes", color="#843918", fontsize=9)
    fig.text(0.65, 0.177, "XOR uses fewer bytes", ha="right", color="#10584E", fontsize=9)
    fig.legend(handles=[Patch(label="XOR unserved", **UNSERVED)], loc="lower left",
               bbox_to_anchor=(0.72, 0.132), frameon=False, labelcolor=INK, fontsize=9)
    ypir_label = "◆ YPIR uses the fewest bytes" if ypir_wins else "YPIR never lowest in this grid"
    fig.text(0.72, 0.116, ypir_label, color=INK, fontsize=9)
    fig.text(0.17, 0.086, "Cells show BIP157 ÷ XOR (upload + download). Sample spacing is categorical.",
             color=MUTED, fontsize=8.5)
    fig.text(0.17, 0.061, "Public PIR routing exposes the shard. Clear compact body requests reveal transaction positions.",
             color=MUTED, fontsize=8.5)
    fig.text(0.17, 0.036, "Compact bodies prove stripped inclusion. Witness retrieval and pin acquisition are unpriced.",
             color=MUTED, fontsize=8.5)
    fig.savefig(output_path, dpi=220, facecolor=fig.get_facecolor())
    plt.close(fig)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("chart", type=Path, help="chart.csv from the simulation")
    parser.add_argument("output", type=Path, help="PNG output path")
    args = parser.parse_args()
    render(args.chart, args.output)


if __name__ == "__main__":
    main()
