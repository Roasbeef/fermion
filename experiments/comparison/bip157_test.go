package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

func TestRejectFilterFalseNegative(t *testing.T) {
	rows, err := blocks(14, false)
	if err != nil {
		t.Fatal(err)
	}
	// Put a genuine, encoded filter with zero entries in front of a
	// known payment. The ground truth must reject a silent false negative.
	row := rows[0]
	empty, err := builder.BuildBasicFilter(wire.NewMsgBlock(&row.block.Header), nil)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := empty.NBytes()
	if err != nil {
		t.Fatal(err)
	}
	sample := workload{
		Name: "old-reused-script", Scripts: []string{fmt.Sprintf("%x", script(reusedID))},
	}
	_, err = match(rows[:1], []chainhash.Hash{row.block.BlockHash()}, [][]byte{filter}, sample)
	if err == nil || !strings.Contains(err.Error(), "false negative at height 100") {
		t.Fatalf("got %v, want false negative", err)
	}
}

func TestRejectUnresolvedFixtureSpend(t *testing.T) {
	rows, err := blocks(14, false)
	if err != nil {
		t.Fatal(err)
	}
	row := blockData{block: rows[0].block}
	err = row.extract(startHeight, make(map[wire.OutPoint][]byte))
	if err == nil || !strings.Contains(err.Error(), "unresolved prevout at 100/1/0") {
		t.Fatalf("got %v, want unresolved predecessor spend", err)
	}
}

func BenchmarkFilterMatch(b *testing.B) {
	for _, size := range []int{14, 30} {
		rows, err := blocks(size, false)
		if err != nil {
			b.Fatal(err)
		}
		filters := make([][]byte, len(rows))
		hashes := make([]chainhash.Hash, len(rows))
		for i, row := range rows {
			hashes[i] = row.block.BlockHash()
			filter, err := builder.BuildBasicFilter(row.block, row.prevScripts)
			if err != nil {
				b.Fatal(err)
			}
			filters[i], err = filter.NBytes()
			if err != nil {
				b.Fatal(err)
			}
		}
		for _, bench := range []struct {
			name    string
			watches [][]byte
			want    int
		}{
			{
				name: "empty-discovery",
				watches: [][]byte{
					script(reusedID + 1), script(reusedID + 2),
					script(reusedID + 3), script(reusedID + 4),
					script(reusedID + 5),
				},
			},
			{
				name: "old-reused-script", watches: [][]byte{script(reusedID)},
				want: blockCount,
			},
		} {
			b.Run(fmt.Sprintf("spends=%d/%s", size, bench.name), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					var count int
					for i, data := range filters {
						found, err := matchFilter(data, hashes[i], bench.watches)
						if err != nil {
							b.Fatal(err)
						}
						if found {
							count++
						}
					}
					if count != bench.want {
						b.Fatalf("got %d matches, want %d", count, bench.want)
					}
				}
			})
		}
	}
}
