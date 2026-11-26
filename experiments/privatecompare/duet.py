"""Application-payload accounting from the pinned DuetORAM artifact."""
from dataclasses import asdict, dataclass
from fractions import Fraction


@dataclass(frozen=True)
class Tree:
    height: int
    eviction_interval: int
    bucket_rows: int

    @property
    def capacity(self):
        return self.eviction_interval * 2**(self.height - 1) - 1


def table_cost(table, tree, epochs):
    h, a, z = tree.height, tree.eviction_interval, tree.bucket_rows
    if table.rows > tree.capacity:
        raise ValueError("ORAM capacity exceeded")
    # Upstream embeds an 8-byte ID in every block. Round to whole AES blocks.
    b = 16 * ((table.record_bytes + 8 + 15) // 16)
    slots = z * (h + 2)
    nodes = 2**(h+1) - 1
    accesses = sum(s.rows_per_batch * s.repetitions for s in table.stages)
    # Aggregate both replicas before control and transport overhead. Even a
    # logical read returns a block and writes it back to a new physical slot.
    read_write = 2 * (8 + z * (h + 1) + b) + 2 * (b + 24)
    return dict(tree=asdict(tree), capacity=tree.capacity, logical_rows=table.rows,
                block_bytes_with_id=b, access_count=epochs*accesses,
                read_write_bytes=epochs*accesses*read_write,
                evictions_clean_start=epochs*(accesses//a),
                evictions_amortized=str(Fraction(epochs*accesses, a)),
                pure_client_bytes_per_eviction=2*(24 + (8+3*b)*slots),
                split_online_client_bytes_per_eviction=2*(24+24*slots),
                split_offline_client_bytes_per_eviction=32*(slots*slots+1),
                peer_bytes_per_eviction=4*b*slots,
                setup_upload_all_trees=epochs*2*(nodes*z*(b+16)+16),
                position_map_per_epoch=(tree.capacity+1)*48,
                client_metadata_per_epoch=nodes*z*8)


def price(tables, epochs):
    details = {}
    for table in tables:
        tree = Tree(17, 315, 390) if table.rows > 10_000_000 else Tree(16, 253, 340)
        details[table.label] = table_cost(table, tree, epochs)
    totals = {}
    for label, count_key in (("clean", "evictions_clean_start"),
                             ("amortized", "evictions_amortized")):
        total = dict(pure=0, split_online=0, split_offline=0, peer=0)
        for d in details.values():
            evictions = Fraction(d[count_key])
            total["pure"] += d["read_write_bytes"] + evictions * d["pure_client_bytes_per_eviction"]
            total["split_online"] += d["read_write_bytes"] + evictions * d["split_online_client_bytes_per_eviction"]
            total["split_offline"] += evictions * d["split_offline_client_bytes_per_eviction"]
            total["peer"] += evictions * d["peer_bytes_per_eviction"]
        totals[label] = {key: round(value) for key, value in total.items()}
    return dict(tree_plans=details, transfer=totals,
                setup_upload=sum(d["setup_upload_all_trees"] for d in details.values()),
                position_map_bytes_all_epochs=sum(d["position_map_per_epoch"] for d in details.values())*epochs)
