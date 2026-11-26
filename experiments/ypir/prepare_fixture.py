#!/usr/bin/env python3
"""Create a bounded, fixed-width YPIR fixture and adapt the upstream driver."""

import argparse
import hashlib
import json
import stat
from pathlib import Path


RECORDS = 2048
RECORD_BYTES = 3584
FIXTURE_DOMAIN = b"fermion/ypir/opaque-row/v1\x00"


def opaque_row(index, width):
    seed = FIXTURE_DOMAIN + index.to_bytes(4, "little")
    return hashlib.shake_256(seed).digest(width)


def fixture_rows(path, width):
    if path is None:
        return [opaque_row(index, width) for index in range(36)]
    info = path.stat()
    if not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= RECORDS * width:
        raise ValueError("expected a nonempty regular file with at most 2,048 rows")
    if info.st_size % width:
        raise ValueError("input length is not a multiple of the logical row width")
    with path.open("rb") as stream:
        data = stream.read(info.st_size + 1)
    if len(data) != info.st_size:
        raise ValueError("input length changed during the read")
    return [data[start:start + width] for start in range(0, len(data), width)]


def prepare_fixture(args):
    if not 0 < args.row_bytes <= RECORD_BYTES:
        raise ValueError("logical row width must be between one byte and 3,584 bytes")
    rows = fixture_rows(args.rows, args.row_bytes)
    if not 0 <= args.target < len(rows):
        raise ValueError("target must select a populated logical row")

    with (args.scratch / "rows.bin").open("wb") as output:
        for index in range(RECORDS):
            if index < len(rows):
                row = rows[index].ljust(RECORD_BYTES, b"\x00")
            else:
                row = opaque_row(index, RECORD_BYTES)
            output.write(row)

    target = rows[args.target]
    expected = target.ljust(RECORD_BYTES, b"\x00")
    (args.scratch / "expected.bin").write_bytes(expected)
    (args.scratch / "logical.bin").write_bytes(target)
    return {
        "input": "synthetic-shake256-v1" if args.rows is None else "opaque-row-file",
        "logicalRows": len(rows),
        "logicalRowBytes": args.row_bytes,
        "logicalImageSha256": hashlib.sha256(b"".join(rows)).hexdigest(),
        "physicalRows": RECORDS,
        "physicalRowBytes": RECORD_BYTES,
        "physicalDatabaseBytes": RECORDS * RECORD_BYTES,
        "physicalPaddingPerLogicalRowBytes": RECORD_BYTES - args.row_bytes,
        "targetIndex": args.target,
        "expectedPhysicalRowSha256": hashlib.sha256(expected).hexdigest(),
        "expectedLogicalRowSha256": hashlib.sha256(target).hexdigest(),
    }


def replace_once(text, old, new):
    if text.count(old) != 1:
        raise ValueError("the pinned SinglePass driver does not match the fixture adapter")
    return text.replace(old, new, 1)


def adapt_driver(path):
    # Only change the database source, selected row and correctness oracle.
    # The release build, parameters, query, server and decode are upstream.
    source = path.read_text()
    start = source.index("pub fn run_simple_ypir_on_params")
    end = source.index("pub fn run_ypir_on_params", start)
    driver = source[start:end]
    driver = replace_once(driver, "    let mut rng = thread_rng();\n", "")
    driver = replace_once(
        driver,
        "    let pt_iter = std::iter::repeat_with(|| (T::sample() as u64 % params.pt_modulus) as T);",
        """    let fixture = std::fs::read(std::env::var("FERMION_YPIR_ROWS").unwrap()).unwrap();
    let row_bytes = db_cols * 14 / 8;
    assert_eq!(row_bytes, 3584);
    assert_eq!(params.pt_modulus, 1 << 14);
    assert_eq!(fixture.len(), db_rows * row_bytes);
    let target: usize = std::env::var("FERMION_YPIR_TARGET").unwrap().parse().unwrap();
    assert!(target < db_rows);
    let pt_iter = (0..db_rows * db_cols).map(|i| read_bits(&fixture, i * 14, 14) as T);""",
    )
    driver = replace_once(
        driver,
        "            let target_idx: usize = rng.gen::<usize>() % (db_rows * db_cols);",
        "            let target_idx = target * db_cols;",
    )
    driver = replace_once(
        driver,
        "            assert_eq!(final_result, corr_result);",
        """            assert_eq!(final_result, corr_result);
            let recovered = u64s_to_contiguous_bytes(final_result, 14);
            let expected = &fixture[target * row_bytes..(target + 1) * row_bytes];
            assert_eq!(recovered.as_slice(), expected);
            let output = std::env::var("FERMION_YPIR_RECOVERED").unwrap();
            std::fs::write(output, &recovered).unwrap();""",
    )
    path.write_text(source[:start] + driver + source[end:])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("upstream", type=Path)
    parser.add_argument("scratch", type=Path)
    parser.add_argument("rows", type=Path, nargs="?")
    parser.add_argument("row_bytes", type=int, nargs="?", default=704)
    parser.add_argument("target", type=int, nargs="?", default=11)
    args = parser.parse_args()
    metadata = prepare_fixture(args)
    adapt_driver(args.upstream / "src/scheme.rs")
    print(json.dumps(metadata, indent=2))


if __name__ == "__main__":
    main()
