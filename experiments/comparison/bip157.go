package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"slices"

	"github.com/btcsuite/btcd/btcutil/v2/gcs"
	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/archive"
)

type transfer struct {
	Upload   int `json:"upload_bytes"`
	Download int `json:"download_bytes"`
}

type baseline struct {
	Blocks             int      `json:"interval_blocks"`
	StartHeight        int      `json:"start_height"`
	StopHeight         int      `json:"stop_height"`
	FilterCheckpoint   transfer `json:"filter_checkpoint"`
	FilterHeaders      transfer `json:"filter_headers"`
	Filters            transfer `json:"filters"`
	FilterPayloadBytes int      `json:"filter_payload_bytes"`
	Cases              []scan   `json:"cases"`
}

type scan struct {
	Name                         string   `json:"name"`
	WatchCount                   int      `json:"watch_count"`
	TruePositiveBlocks           int      `json:"true_positive_blocks"`
	FalsePositiveBlocks          int      `json:"false_positive_blocks"`
	Events                       int      `json:"events"`
	BlockTransfers               transfer `json:"block_transfers"`
	BlockPayloadBytes            int      `json:"block_payload_bytes"`
	Cold                         transfer `json:"cold_total"`
	Warm                         transfer `json:"warm_total"`
	BodyTransactions             int      `json:"body_transactions"`
	BodyTxBytes                  int      `json:"body_transaction_bytes"`
	BodyInclusionHashBytes       int      `json:"body_inclusion_hash_bytes"`
	ClearBodyRequestLocatorBytes int      `json:"clear_body_request_locator_bytes"`
}

func frame(msg wire.Message) (int, error) {
	return wire.WriteMessageWithEncodingN(io.Discard, msg,
		wire.ProtocolVersion, wire.SimNet, wire.WitnessEncoding)
}

func (cost *transfer) response(msg wire.Message) error {
	n, err := frame(msg)
	cost.Download += n
	return err
}

func (cost *transfer) request(msg wire.Message) error {
	n, err := frame(msg)
	cost.Upload += n
	return err
}

func (t transfer) plus(u transfer) transfer {
	return transfer{Upload: t.Upload + u.Upload, Download: t.Download + u.Download}
}

func compare(blocks []blockData, cases []workload) (baseline, error) {
	report := baseline{
		Blocks: len(blocks), StartHeight: startHeight, StopHeight: startHeight + len(blocks) - 1,
	}
	filterBytes := make([][]byte, len(blocks))
	hashes := make([]chainhash.Hash, len(blocks))
	stop := blocks[len(blocks)-1].block.BlockHash()
	kind := wire.GCSFilterRegular
	headers := wire.NewMsgCFHeaders()
	headers.FilterType = kind
	headers.StopHash = stop
	headers.PrevFilterHeader = chainhash.DoubleHashH([]byte("comparison predecessor filter header"))
	if err := report.FilterCheckpoint.request(wire.NewMsgGetCFCheckpt(kind, &stop)); err != nil {
		return baseline{}, err
	}
	// The interval ends below BIP157's first 1,000-block checkpoint.
	if err := report.FilterCheckpoint.response(wire.NewMsgCFCheckpt(kind, &stop, 0)); err != nil {
		return baseline{}, err
	}
	if err := report.FilterHeaders.request(wire.NewMsgGetCFHeaders(kind, startHeight, &stop)); err != nil {
		return baseline{}, err
	}
	if err := report.Filters.request(wire.NewMsgGetCFilters(kind, startHeight, &stop)); err != nil {
		return baseline{}, err
	}
	sourceHeader := headers.PrevFilterHeader
	for i, block := range blocks {
		hashes[i] = block.block.BlockHash()
		filter, err := builder.BuildBasicFilter(block.block, block.prevScripts)
		if err != nil {
			return baseline{}, err
		}
		data, err := filter.NBytes()
		if err != nil {
			return baseline{}, err
		}
		filterBytes[i] = data
		report.FilterPayloadBytes += len(data)
		digest, err := builder.GetFilterHash(filter)
		if err != nil {
			return baseline{}, err
		}
		if err := headers.AddCFHash(&digest); err != nil {
			return baseline{}, err
		}
		sourceHeader, err = builder.MakeHeaderForFilter(filter, sourceHeader)
		if err != nil {
			return baseline{}, err
		}
		if err := report.Filters.response(wire.NewMsgCFilter(kind, &hashes[i], data)); err != nil {
			return baseline{}, err
		}
	}
	if err := report.FilterHeaders.response(headers); err != nil {
		return baseline{}, err
	}
	verifiedHeader := headers.PrevFilterHeader
	for i, data := range filterBytes {
		digest := chainhash.DoubleHashH(data)
		if digest != *headers.FilterHashes[i] {
			return baseline{}, fmt.Errorf("filter hash mismatch at height %d", startHeight+i)
		}
		verifiedHeader = hashPair(digest, verifiedHeader)
	}
	if verifiedHeader != sourceHeader {
		return baseline{}, fmt.Errorf("filter header chain mismatch")
	}
	for _, sample := range cases {
		result, err := match(blocks, hashes, filterBytes, sample)
		if err != nil {
			return baseline{}, err
		}
		result.Warm = report.Filters.plus(result.BlockTransfers)
		result.Cold = report.FilterCheckpoint.plus(report.FilterHeaders).plus(result.Warm)
		report.Cases = append(report.Cases, result)
	}
	return report, nil
}

func match(blocks []blockData, hashes []chainhash.Hash,
	filterBytes [][]byte, sample workload) (scan, error) {

	report := scan{Name: sample.Name, WatchCount: len(sample.Scripts)}
	watches := make([][]byte, len(sample.Scripts))
	observed := make([][]archive.Event, len(sample.Scripts))
	for i, script := range sample.Scripts {
		decoded, err := hex.DecodeString(script)
		if err != nil {
			return scan{}, err
		}
		watches[i] = decoded
	}
	for i, block := range blocks {
		match, err := matchFilter(filterBytes[i], hashes[i], watches)
		if err != nil {
			return scan{}, err
		}
		matchedTransactions := make(map[uint32]bool)
		for _, record := range block.records {
			for index, watch := range watches {
				if bytes.Equal(record.Script, watch) {
					observed[index] = append(observed[index], record.Event)
					matchedTransactions[record.Event.Locator.TxPosition()] = true
					report.Events++
				}
			}
		}
		switch {
		case match && len(matchedTransactions) > 0:
			report.TruePositiveBlocks++
		case match:
			report.FalsePositiveBlocks++
		case len(matchedTransactions) > 0:
			return scan{}, fmt.Errorf("%s: false negative at height %d", sample.Name, startHeight+i)
		}
		if !match {
			continue
		}
		getData := wire.NewMsgGetDataSizeHint(1)
		if err := getData.AddInvVect(wire.NewInvVect(wire.InvTypeWitnessBlock, &hashes[i])); err != nil {
			return scan{}, err
		}
		if err := report.BlockTransfers.request(getData); err != nil {
			return scan{}, err
		}
		if err := report.BlockTransfers.response(block.block); err != nil {
			return scan{}, err
		}
		report.BlockPayloadBytes += block.block.SerializeSize()
		for position := range matchedTransactions {
			report.BodyTransactions++
			tx := block.block.Transactions[position]
			report.BodyTxBytes += tx.SerializeSize()
			_, branch := merkle(block.block.Transactions, int(position))
			root := tx.TxHash()
			for level, sibling := range branch {
				if position>>level&1 == 0 {
					root = hashPair(root, sibling)
				} else {
					root = hashPair(sibling, root)
				}
			}
			if root != block.block.Header.MerkleRoot {
				return scan{}, fmt.Errorf("bad transaction proof at %d/%d", startHeight+i, position)
			}
			report.BodyInclusionHashBytes += len(branch) * chainhash.HashSize
			report.ClearBodyRequestLocatorBytes += 8
		}
	}
	for i, events := range observed {
		if !slices.Equal(events, sample.Events[i]) {
			return scan{}, fmt.Errorf("%s: history mismatch for script %d", sample.Name, i)
		}
	}
	return report, nil
}

func matchFilter(data []byte, hash chainhash.Hash, watches [][]byte) (bool, error) {
	filter, err := gcs.FromNBytes(builder.DefaultP, builder.DefaultM, data)
	if err != nil {
		return false, err
	}
	return filter.MatchAny(builder.DeriveKey(&hash), watches)
}
