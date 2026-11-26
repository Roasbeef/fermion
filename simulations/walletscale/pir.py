"""Authenticated locator-read accounting for the bounded Fermion archive.

A modeled shard is a reference archive table. Shard placement and catalog
completeness are scenario assumptions. Byte formulas exclude admission, retries,
body retrieval, construction proofs and transport outside the recorded frames.
"""

import json
from pathlib import Path


ROW_BYTES = 512
HASH_BYTES = 32
EVENTS_PER_PAGE = 6
MAX_ROWS = 4096
FRAME_BYTES = 89
YPIR_ROW_BYTES = 3584
# Native online payloads from the matched workload receipt, including the
# packing key. Do not extrapolate those costs to unmeasured geometries.
YPIR_NATIVE = {2048: (487424, 12288), 4096: (501760, 12288)}
RECEIPT = Path(__file__).resolve().parents[2] / "experiments/ypir/wallet-receipt.json"


def ceil_div(n, d):
    return (n + d - 1) // d


def _transfer(reads, upload, download, scan_bytes=0, **shape):
    return {
        "upload_bytes": reads * upload,
        "download_bytes": reads * download,
        "total_bytes": reads * (upload + download),
        "upload_bytes_per_read": upload,
        "download_bytes_per_read": download,
        "server_scan_bytes": reads * scan_bytes,
        "offline_client_upload_bytes": 0,
        "offline_client_download_bytes": 0,
        **shape,
    }


def table_costs(directory_rows, logical_rows, reads):
    """Cost for one reference table. Reads include all real and dummy slots."""
    if not 1 <= directory_rows <= logical_rows // 2 or logical_rows > MAX_ROWS:
        raise ValueError("table row counts outside the reference profile")
    if reads < 0:
        raise ValueError("negative reads")
    width = ROW_BYTES + HASH_BYTES * (logical_rows - 1).bit_length()
    image = logical_rows * width
    xor = _transfer(
        reads, 2 * (FRAME_BYTES + ceil_div(logical_rows, 8)),
        2 * (FRAME_BYTES + width), 2 * image,
        resident_replica_image_bytes=2 * image,
    )
    native_rows = next(rows for rows in YPIR_NATIVE if logical_rows <= rows)
    encoded_bytes = native_rows * YPIR_ROW_BYTES
    # The 14-bit coefficients are stored in 16-bit words in the upstream driver.
    coefficients = encoded_bytes * 16 // 14
    upload, download = YPIR_NATIVE[native_rows]
    ypir = _transfer(
        reads, upload, download, coefficients,
        native_rows=native_rows, native_row_bytes=YPIR_ROW_BYTES,
        encoded_database_bytes=encoded_bytes,
        padding_bytes=encoded_bytes - image,
        filler_bytes=(native_rows - logical_rows) * YPIR_ROW_BYTES,
        row_tail_padding_bytes=logical_rows * (YPIR_ROW_BYTES - width),
        resident_coefficient_bytes=coefficients,
        payload_basis="measured native YPIR+SP shape, multiplied by modeled reads",
    )
    return {"logical_row_bytes": width, "logical_image_bytes": image, "xor": xor, "ypir": ypir}


def _minimum_balanced_shards(dirs, pages, cap):
    """First shard count whose independent ceiling counts fit one table."""
    lo, hi = 1, dirs
    if ceil_div(pages, hi) + 1 > cap:
        return None
    while lo < hi:
        mid = (lo + hi) // 2
        if ceil_div(dirs, mid) + ceil_div(pages, mid) > cap:
            lo = mid + 1
        else:
            hi = mid
    return lo


def model_wallet(
    *, first_height, last_height, epoch_blocks, scripts, directory_rows,
    archive_events, page_budget, max_rows_per_shard=MAX_ROWS,
    shard_policy="public", max_wallet_events_per_epoch=None, event_pages=None,
    logical_rows=None, epoch_alignment_height=0,
):
    """Account for every script against each overlapping full pinned epoch.

    Epochs align to height 0 by default. The same archive geometry applies in every epoch.
    Independent ceiling counts give one upper-cost shard geometry within a
    balanced placement scenario. Real occupancy and whole script extents can
    force more shards or raise the worst-case size. Exact row counts can be
    supplied for known shapes. Otherwise page occupancy uses an upper bound
    over the possible allocations of aggregate events to scripts.
    """
    if not 0 <= first_height <= last_height <= 2**32 - 1 or epoch_blocks <= 0:
        raise ValueError("invalid height range or epoch length")
    if not 0 <= epoch_alignment_height <= 2**32 - 1:
        raise ValueError("invalid epoch alignment height")
    if min(scripts, directory_rows, archive_events, page_budget) < 0:
        raise ValueError("negative wallet or archive count")
    if shard_policy not in ("public", "all"):
        raise ValueError("shard policy must be public or all")
    if max_rows_per_shard < 2:
        raise ValueError("a nonempty shard must hold a directory row and an event page")
    if max_wallet_events_per_epoch is not None and max_wallet_events_per_epoch < 0:
        raise ValueError("negative wallet event count")
    if logical_rows is not None:
        if event_pages is not None and event_pages != logical_rows - directory_rows:
            raise ValueError("conflicting row and page counts")
        event_pages = logical_rows - directory_rows

    first_epoch = (first_height - epoch_alignment_height) // epoch_blocks
    last_epoch = (last_height - epoch_alignment_height) // epoch_blocks
    epochs = last_epoch - first_epoch + 1
    result = {
        "status": "projected",
        "complete": None,
        "first_epoch": first_epoch, "last_epoch": last_epoch, "epochs": epochs,
        "epoch_blocks": epoch_blocks, "epoch_alignment_height": epoch_alignment_height,
        "scripts": scripts, "shard_policy": shard_policy,
        "max_rows_per_shard": max_rows_per_shard,
        "page_budget": page_budget,
        "archive_directory_rows_per_epoch": directory_rows,
        "archive_events_per_epoch": archive_events,
        "xor": None, "ypir": None,
    }
    if max_rows_per_shard > MAX_ROWS:
        return dict(result, status="impossible", complete=False,
                    reason="declared shard limit exceeds the 4096-row reference ceiling")
    if archive_events < directory_rows or (archive_events > 0 and directory_rows == 0):
        return dict(result, status="impossible", complete=False,
                    reason="every archive script must have at least one event")
    min_pages = max(directory_rows, ceil_div(archive_events, EVENTS_PER_PAGE))
    max_pages = directory_rows + (archive_events - directory_rows) // EVENTS_PER_PAGE
    pages = max_pages if event_pages is None else event_pages
    result.update(
        archive_pages_per_epoch=pages, archive_logical_rows_per_epoch=directory_rows + pages,
        archive_logical_rows_all_epochs=(directory_rows + pages) * epochs,
        archive_pages_min_per_epoch=min_pages, archive_pages_max_per_epoch=max_pages,
        event_page_basis="aggregate upper bound" if event_pages is None else "supplied count",
    )
    if not min_pages <= pages <= max_pages:
        return dict(result, status="impossible", complete=False,
                    reason="page count is incompatible with the directory and event counts")
    required_pages = (
        ceil_div(max_wallet_events_per_epoch, EVENTS_PER_PAGE)
        if max_wallet_events_per_epoch is not None else None
    )
    result["max_wallet_pages_per_script_epoch"] = required_pages
    if required_pages is not None and required_pages > min(max_rows_per_shard - 1, pages):
        return dict(result, status="impossible", complete=False,
                    reason="a wallet script extent cannot fit inside one reference shard")
    if max_wallet_events_per_epoch and max_wallet_events_per_epoch > archive_events - directory_rows + 1:
        return dict(result, status="impossible", complete=False,
                    reason="one wallet script requires more events than this archive can contain")
    if max_wallet_events_per_epoch:
        other_events = archive_events - max_wallet_events_per_epoch
        min_other_pages = max(directory_rows - 1, ceil_div(other_events, EVENTS_PER_PAGE))
        if required_pages + min_other_pages > pages:
            return dict(result, status="impossible", complete=False,
                        reason="wallet extent and other archive histories exceed the declared pages")

    result["script_epoch_lookups"] = scripts * epochs
    if not directory_rows:
        return dict(
            result, status="empty", complete=True, shards_per_epoch=0, shards_read_per_lookup=0,
            table_lookups=0, directory_reads=0, page_reads=0, reads=0,
            xor=_transfer(0, 0, 0), ypir=_transfer(0, 0, 0),
        )

    shards = _minimum_balanced_shards(directory_rows, pages, max_rows_per_shard)
    if shards is None:
        return dict(result, status="impossible", complete=False,
                    reason="mean pages per script exceed one reference shard")
    # Estimate each visited shard at the two independent ceilings. In a
    # smaller shard, proof depth, directory slots and native YPIR tier may drop.
    shard_dirs = ceil_div(directory_rows, shards)
    shard_pages = ceil_div(pages, shards)
    if required_pages is not None and required_pages > shard_pages:
        # A skewed placement may fit the reference cap. The balanced byte
        # projection cannot price it without actual per-shard occupancy.
        return dict(
            result, status="unsupported_occupancy", complete=False,
            shards_per_epoch=shards,
            reason="a wallet script extent exceeds the projected balanced shard's page count",
        )
    shard_rows = shard_dirs + shard_pages
    fanout = shards if shard_policy == "all" else 1
    table_lookups = result["script_epoch_lookups"] * fanout
    directory_reads = table_lookups * shard_dirs.bit_length()
    page_reads = table_lookups * page_budget
    reads = directory_reads + page_reads
    costs = table_costs(shard_dirs, shard_rows, reads)
    result.update(
        shards_per_epoch=shards, shards_read_per_lookup=fanout,
        archive_tables_all_epochs=epochs * shards,
        shard_shape_basis="exact aggregate in one shard" if shards == 1 and event_pages is not None
        else "balanced ceiling projection with whole histories assumed to fit",
        directory_rows_per_costed_shard=shard_dirs, page_rows_per_costed_shard=shard_pages,
        logical_rows_per_costed_shard=shard_rows,
        table_lookups=table_lookups, directory_reads=directory_reads, page_reads=page_reads, reads=reads,
        directory_slots_per_table_lookup=shard_dirs.bit_length(),
        visibility=(
            "names the routed shard and reveals its bucket"
            if shard_policy == "public" else
            "full fanout removes target-dependent shard selection under fixed rounds"
        ),
        coverage_basis=(
            "assumes authenticated deterministic routing and complete coverage of the routed bucket"
            if shard_policy == "public" else "assumes a complete authenticated shard catalog"
        ),
        **costs,
    )
    if required_pages is not None:
        result["complete"] = not scripts or required_pages <= page_budget
        if not result["complete"]:
            result["status"] = "page_budget_exceeded"
    return result


def calibrate(path=RECEIPT):
    """Replay exact recorded workloads and reject any row or byte mismatch."""
    receipt = json.loads(path.read_text())
    output = []
    for native in YPIR_NATIVE:
        fixture = receipt["Fixtures"][str(native)]
        for backend in ("xor", "ypir"):
            table = fixture[backend]
            for run in table["Workloads"]:
                scripts = run["Scripts"]
                dirs = table["DirectoryCount"]
                rows = table["LogicalRows"]
                directory_reads = dirs.bit_length() * scripts
                page_reads = table["PageRounds"] * scripts
                reads = directory_reads + page_reads
                costs = table_costs(dirs, rows, reads)
                cost = costs[backend]
                expected = (
                    run["DirectoryRounds"], run["PageRounds"], run["Reads"],
                    table["LogicalRowBytes"], table["LogicalImageBytes"],
                    run["UploadBytes"], run["DownloadBytes"], run["ServerScanBytes"],
                    run["PaddingUploadBytes"], run["PaddingDownloadBytes"],
                )
                actual = (
                    directory_reads, page_reads, reads,
                    costs["logical_row_bytes"], costs["logical_image_bytes"],
                    cost["upload_bytes"], cost["download_bytes"], cost["server_scan_bytes"],
                    run["Padding"] * cost["upload_bytes_per_read"],
                    run["Padding"] * cost["download_bytes_per_read"],
                )
                if actual != expected:
                    raise ValueError(f"{native} {backend} {run['Name']} receipt mismatch")
                if backend == "ypir" and (
                    cost["native_rows"] != native
                    or cost["padding_bytes"] != table["EncodedPaddingBytes"]
                    or cost["encoded_database_bytes"] != table["EncodedDatabaseBytes"]
                ):
                    raise ValueError(f"{native} YPIR geometry mismatch")
                output.append(dict(
                    native_rows=native, backend=backend, workload=run["Name"],
                    directory_rows=dirs, logical_rows=rows,
                    logical_row_bytes=costs["logical_row_bytes"],
                    reads=reads, directory_reads=directory_reads, page_reads=page_reads, **{
                        key: cost[key] for key in ("upload_bytes", "download_bytes", "total_bytes")
                    },
                ))
    return output
