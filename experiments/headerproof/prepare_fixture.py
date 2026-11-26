#!/usr/bin/env python3
"""Extract the fixture and derive its public journal from the Neutrino header cache."""

import argparse
import bz2
import hashlib
import struct
from pathlib import Path


CACHE_SHA256 = "a9fc4058c2928fde5c4527dc17ac0b7b2d99fa25eebcf7ad295a749b2a0b5bfe"
ANCHOR = 32_255
END = 32_271
PERIOD = 2_016
TIMESPAN = 14 * 24 * 60 * 60


def digest(header):
    return hashlib.sha256(hashlib.sha256(header).digest()).digest()


def fields(header):
    return struct.unpack_from("<II", header, 68)


def target(bits):
    return (bits & 0x7fffff) << (8 * ((bits >> 24) - 3))


def compact(value):
    length = (value.bit_length() + 7) // 8
    mantissa = value >> (8 * (length - 3))
    if mantissa & 0x800000:
        length += 1
        mantissa >>= 8
    return length << 24 | mantissa


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("neutrino_cache_bz2", type=Path)
    parser.add_argument("fixture_output", type=Path)
    args = parser.parse_args()
    compressed = args.neutrino_cache_bz2.read_bytes()
    if hashlib.sha256(compressed).hexdigest() != CACHE_SHA256:
        raise ValueError("unexpected Neutrino cache digest")
    raw = bz2.decompress(compressed)
    # Neutrino's cache has a ten-byte file tag and includes genesis at index 0.
    if len(raw) != 10 + 100_000 * 80:
        raise ValueError("unexpected Neutrino cache length")
    headers = [raw[offset:offset+80] for offset in range(10, 10 + (END+1)*80, 80)]
    hashes = [digest(header) for header in headers]
    if hashes[0][::-1].hex() != "000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f":
        raise ValueError("unexpected genesis")
    if any(hashes[i-1] != headers[i][4:36] for i in range(1, END+1)):
        raise ValueError("broken predecessor link")
    last_time, old_bits = fields(headers[ANCHOR])
    epoch_time, _ = fields(headers[ANCHOR+1-PERIOD])
    cutoff, _ = fields(headers[END])
    cutoff += 1
    elapsed = min(max(last_time - epoch_time, TIMESPAN // 4), TIMESPAN * 4)
    bits = compact(min(target(old_bits) * elapsed // TIMESPAN, (1 << 224) - 1))
    chainwork = 0
    for height, (header, block_hash) in enumerate(zip(headers, hashes)):
        time, header_bits = fields(header)
        expected_bits = old_bits if height <= ANCHOR else bits
        if header_bits != expected_bits or int.from_bytes(block_hash, "little") > target(header_bits):
            raise ValueError(f"unexpected target or work at height {height}")
        chainwork += (1 << 256) // (target(header_bits) + 1)
        if height == ANCHOR:
            start_work = chainwork
        if height > ANCHOR:
            timestamps = [fields(h)[0] for h in headers[height-11:height]]
            if time <= sorted(timestamps)[5] or time > cutoff:
                raise ValueError(f"invalid timestamp at height {height}")
    ordered = b"".join(headers[ANCHOR+1:])
    journal = b"".join((
        b"BTCMAIN1", struct.pack("<II", ANCHOR, END), hashes[ANCHOR],
        struct.pack("<IIQ", epoch_time, cutoff, start_work), hashes[END],
        struct.pack("<QI", chainwork, bits), hashlib.sha256(ordered).digest(),
    ))
    args.fixture_output.write_text("".join(h.hex() + "\n" for h in headers[ANCHOR-10:]))
    print(journal.hex())


if __name__ == "__main__":
    main()
