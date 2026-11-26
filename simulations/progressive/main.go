// Command progressive computes a deterministic transfer budget for a synthetic
// progressive basic-filter workload.
package main

import (
	"fmt"
	"slices"
	"sort"
)

const (
	blockCount    = 1024
	itemCount     = 2048
	groupSize     = 16
	deferredBits  = 12
	refinements   = 3
	basicRice     = 19
	coarseRice    = 7
	nibbleBytes   = (itemCount + 1) / 2
	messageHeader = 24
	basicRequest  = messageHeader + 1 + 4 + 32
	catalogBytes  = 12 + 96*blockCount
	querySeed     = 0x9e3779b9

	mappedRange = uint32(itemCount * 784931)
	drawLimit   = ((uint64(1) << 32) / uint64(mappedRange)) * uint64(mappedRange)
)

type scenario struct {
	queries     int
	injectEvery int
}

var scenarios = [...]scenario{
	{queries: 1},
	{queries: 24},
	{queries: 128},
	{queries: 512},
	{queries: 1, injectEvery: 4},
}

type result struct {
	survivors   int
	stagedBytes int
}

type rng32 uint32

func (rng *rng32) mapped() uint32 {
	for {
		state := uint32(*rng)
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		*rng = rng32(state)
		if uint64(state) < drawLimit {
			return state % mappedRange
		}
	}
}

func compactSizeWidth(value int) int {
	switch {
	case value < 253:
		return 1
	case value <= 65535:
		return 3
	case uint64(value) <= 4294967295:
		return 5
	default:
		return 9
	}
}

func riceBytes(values []uint32, parameter, shift uint) int {
	var previous uint32
	var bits uint64
	for _, value := range values {
		value >>= shift
		delta := value - previous
		bits += uint64(parameter) + 1 + uint64(delta>>parameter)
		previous = value
	}
	return int((bits + 7) / 8)
}

func basicResponse(payload int) int {
	return messageHeader + 1 + 32 + compactSizeWidth(payload) + payload
}

func stageResponse(payload int) int {
	return messageHeader + 32 + 1 + compactSizeWidth(itemCount) +
		compactSizeWidth(payload) + payload
}

func stageRequest(blocks int) int {
	return messageHeader + 1 + 1 + 32*blocks
}

func coarseMatch(values []uint32, height int, workload scenario) bool {
	queries := rng32(querySeed ^ uint32(height))
	for i := 0; i < workload.queries; i++ {
		query := queries.mapped()
		if i == 0 && workload.injectEvery > 0 && height%workload.injectEvery == 0 {
			query = values[0]
		}
		prefix := query >> deferredBits
		index := sort.Search(len(values), func(i int) bool {
			return values[i]>>deferredBits >= prefix
		})
		if index < len(values) && values[index]>>deferredBits == prefix {
			return true
		}
	}
	return false
}

func simulate() (int, [len(scenarios)]result) {
	var results [len(scenarios)]result
	values := make([]uint32, itemCount)
	blocks := rng32(42)
	basicBytes := 2 * basicRequest

	for start := 0; start < blockCount; start += groupSize {
		var groupSurvivors [len(scenarios)]int
		coarseBytes := stageRequest(groupSize)
		for height := start; height < start+groupSize; height++ {
			for i := range values {
				values[i] = blocks.mapped()
			}
			slices.Sort(values)
			basicPayload := compactSizeWidth(itemCount) + riceBytes(values, basicRice, 0)
			basicBytes += basicResponse(basicPayload)
			coarseBytes += stageResponse(riceBytes(values, coarseRice, deferredBits))

			for i, workload := range scenarios {
				if coarseMatch(values, height, workload) {
					groupSurvivors[i]++
				}
			}
		}
		for i, survivors := range groupSurvivors {
			results[i].survivors += survivors
			results[i].stagedBytes += coarseBytes
			if survivors > 0 {
				results[i].stagedBytes += refinements *
					(stageRequest(survivors) + survivors*stageResponse(nibbleBytes))
			}
		}
	}
	return basicBytes, results
}

func main() {
	basicBytes, results := simulate()
	fmt.Println("queries,injected_every,coarse_survivors,basic_v1_bytes,staged_v1_bytes,staged_v1_cold_bytes")
	for i, result := range results {
		workload := scenarios[i]
		fmt.Printf("%d,%d,%d,%d,%d,%d\n", workload.queries, workload.injectEvery,
			result.survivors, basicBytes, result.stagedBytes, result.stagedBytes+catalogBytes)
	}
}
