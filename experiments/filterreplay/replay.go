package main

import (
	"bytes"
	"compress/flate"
	"fmt"
	"slices"

	"github.com/btcsuite/btcd/btcutil/v2/gcs/builder"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/progressive"
	"github.com/roasbeef/fermion/rangefilter"
)

type group struct {
	start    int
	object   []byte
	verified rangefilter.VerifiedRange
}

func compare(blocks []block, prior chainhash.Hash) ([]row, error) {
	metadata := coldMetadata(blocks, prior)
	classic, classicReq := classicFilters(blocks)
	var groups []group
	for i := 0; i < len(blocks); i += rangefilter.MaxBlocks {
		projection := make([]rangefilter.Block, rangefilter.MaxBlocks)
		for j := range projection {
			projection[j] = blocks[i+j].projection
		}
		raw, err := rangefilter.Build(uint32(wire.MainNet), projection)
		if err != nil {
			return nil, err
		}
		verified, err := rangefilter.Verify(raw, uint32(wire.MainNet), projection)
		if err != nil {
			return nil, err
		}
		groups = append(groups, group{i, raw, verified})
	}
	var compressed bytes.Buffer
	zipper, err := flate.NewWriter(&compressed, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	inputBytes := 0
	for _, b := range blocks {
		inputBytes += wire.VarIntSerializeSize(uint64(len(b.basic))) + len(b.basic)
		if err := wire.WriteVarBytes(zipper, wire.ProtocolVersion, b.basic); err != nil {
			return nil, err
		}
	}
	if err := zipper.Close(); err != nil {
		return nil, err
	}

	var result []row
	for _, count := range []int{1, 16, 128} {
		plantings := []int{0, 1}
		if count >= 8 {
			plantings = append(plantings, 8)
		}
		if count >= 64 && len(blocks) >= 128 {
			plantings = append(plantings, 64)
		}
		for _, include := range plantings {
			watches := watchSet(blocks, count, include)
			stats := row{Horizon: len(blocks), Watches: count, Planted: include,
				ColdMetadata: metadata, Classic: classic, ClassicRounds: classicReq,
				DeflateInputBytes: inputBytes, DeflateBasicBytes: compressed.Len()}
			truth := make([]bool, len(blocks))
			bodyCosts := make([]Transfer, len(blocks))
			stageCandidates := [progressive.StageCount][]int{}
			for i, b := range blocks {
				for j, set := range [][][]byte{b.projection.Outputs, b.projection.SpentPrevOutputs} {
					for _, script := range set {
						if len(script) > 0 && (j > 0 || script[0] != 0x6a) &&
							slices.ContainsFunc(watches, func(watch []byte) bool { return bytes.Equal(script, watch) }) {
							truth[i] = true
						}
					}
				}
				stage := candidacies(b, watches)
				classicMatch, err := b.filter.MatchAny(builder.DeriveKey(&b.hash), watches)
				if err != nil || stage[3] != classicMatch || truth[i] && !classicMatch {
					return nil, fmt.Errorf("matcher oracle divergence at %d: %v", b.projection.Height, err)
				}
				stageCandidates[0] = append(stageCandidates[0], i)
				for s, survives := range stage {
					if survives {
						stats.StageSurvivors[s]++
						if s+1 < progressive.StageCount {
							stageCandidates[s+1] = append(stageCandidates[s+1], i)
						}
					}
				}
				if truth[i] {
					stats.TrueBlocks++
				}
				if classicMatch {
					if !truth[i] {
						stats.ClassicFalsePositives++
					}
					req := wire.NewMsgGetDataSizeHint(1)
					if err := req.AddInvVect(wire.NewInvVect(wire.InvTypeWitnessBlock, &b.hash)); err != nil {
						return nil, err
					}
					bodyCosts[i] = Transfer{Upload: frame(req), Download: b.bodyBytes}
					stats.BlockBytes = stats.BlockBytes.add(bodyCosts[i])
				}
			}
			for stage, indices := range stageCandidates {
				single, grouped := stageTransfer(blocks, uint8(stage), indices)
				stats.Singleton = stats.Singleton.add(single)
				stats.Grouped = stats.Grouped.add(grouped)
				stats.SingletonRounds += len(indices)
				stats.GroupedRounds += (len(indices) + wire.MaxGetCFStagesHashes - 1) / wire.MaxGetCFStagesHashes
				_, all := stageTransfer(blocks, uint8(stage), stageCandidates[0])
				stats.GroupedAll = stats.GroupedAll.add(all)
			}
			for _, group := range groups {
				hit, err := group.verified.MatchAny(watches)
				if err != nil {
					return nil, err
				}
				// Modeled range request: v1 24-byte P2P envelope and
				// 4-byte start height plus 32-byte stop hash.
				stats.Range.Upload += 60
				stats.Range.Download += 24 + len(group.object)
				stats.RangeRounds++
				end := group.start + rangefilter.MaxBlocks
				within := blocks[group.start:end]
				real := slices.Contains(truth[group.start:end], true)
				if real && !hit {
					return nil, fmt.Errorf("range false negative at %d", within[0].projection.Height)
				}
				if hit {
					stats.RangePositives++
					stats.RangeRefineFilters += len(within)
					for j := range within {
						i := group.start + j
						stats.RangeBlockBytes = stats.RangeBlockBytes.add(bodyCosts[i])
						if bodyCosts[i].Upload != 0 && !truth[i] {
							stats.RangeBlockFalsePositives++
						}
					}
					if !real {
						stats.RangeFalsePositives++
					}
					refinement, reqs := classicFilters(within)
					stats.Range = stats.Range.add(refinement)
					stats.RangeRounds += reqs
				}
			}
			result = append(result, stats)
		}
	}
	return result, nil
}

func classicFilters(blocks []block) (Transfer, int) {
	var total Transfer
	requests := 0
	for start := 0; start < len(blocks); start += wire.MaxGetCFiltersReqRange {
		last := min(start+wire.MaxGetCFiltersReqRange-1, len(blocks)-1)
		total.Upload += frame(wire.NewMsgGetCFilters(wire.GCSFilterRegular,
			blocks[start].projection.Height, &blocks[last].hash))
		requests++
	}
	for _, b := range blocks {
		total.Download += frame(wire.NewMsgCFilter(wire.GCSFilterRegular, &b.hash, b.basic))
	}
	return total, requests
}

func coldMetadata(blocks []block, prior chainhash.Hash) Transfer {
	kind := wire.GCSFilterRegular
	stop := blocks[len(blocks)-1]
	var total Transfer
	total.Upload += frame(wire.NewMsgGetCFCheckpt(kind, &stop.hash))
	// Checkpoint requests refer to the entire branch through stop, so this
	// count includes checkpoints earlier than the experiment's start.
	checkpoint := wire.NewMsgCFCheckpt(kind, &stop.hash, int(stop.projection.Height/wire.CFCheckptInterval))
	for range stop.projection.Height / wire.CFCheckptInterval {
		zero := chainhash.Hash{}
		checkpoint.FilterHeaders = append(checkpoint.FilterHeaders, &zero)
	}
	total.Download += frame(checkpoint)
	for start := 0; start < len(blocks); start += wire.MaxCFHeadersPerMsg {
		end := min(start+wire.MaxCFHeadersPerMsg, len(blocks))
		last := blocks[end-1]
		total.Upload += frame(wire.NewMsgGetCFHeaders(kind, blocks[start].projection.Height, &last.hash))
		reply := wire.NewMsgCFHeaders()
		reply.FilterType, reply.StopHash, reply.PrevFilterHeader = kind, last.hash, prior
		for _, b := range blocks[start:end] {
			h := chainhash.DoubleHashH(b.basic)
			if err := reply.AddCFHash(&h); err != nil {
				panic(err)
			}
		}
		total.Download += frame(reply)
		prior = last.chainFilterHeader
	}
	return total
}

func stageTransfer(blocks []block, stage uint8, indices []int) (Transfer, Transfer) {
	var single, grouped Transfer
	hashes := make([]chainhash.Hash, 0, min(len(indices), wire.MaxGetCFStagesHashes))
	for i, index := range indices {
		b := blocks[index]
		single.Upload += frame(wire.NewMsgGetCFStage(&b.hash, stage))
		single.Download += frame(&wire.MsgCFStage{BlockHash: b.hash, Stage: stage, N: b.n, Data: b.stages[stage]})
		hashes = append(hashes, b.hash)
		if len(hashes) == wire.MaxGetCFStagesHashes || i == len(indices)-1 {
			grouped.Upload += frame(wire.NewMsgGetCFStages(hashes, stage))
			hashes = hashes[:0]
		}
	}
	grouped.Download = single.Download
	return single, grouped
}
