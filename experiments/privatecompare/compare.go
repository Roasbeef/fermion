package privatecompare

import (
	"errors"
	"fmt"
	"math/bits"
)

const (
	// Watched is the number of scripts the pinned restore queries.
	Watched = 41

	// shardRows is the number of locator rows one shard holds.
	shardRows = 4096

	// locatorBytes is the width of an authenticated locator record.
	locatorBytes = 896

	// routingBytes is the width of a narrow routing key.
	routingBytes = 64

	// bodyRows is the number of body rows in one epoch: 4,096
	// transaction positions in each of 2,016 blocks and one dummy.
	bodyRows = 2016*4096 + 1

	// bodyBytes is the width of a transaction body and its proof.
	bodyBytes = 1024

	// rootBytes is the width of one broadcast shard root.
	rootBytes = 32

	// maxRecordBytes bounds the width of a logical row. The search for
	// a stripe layout is quadratic in the number of 64-byte columns.
	maxRecordBytes = 1 << 16
)

// ErrInvalidInput reports an argument outside the domain of the model.
var ErrInvalidInput = errors.New("invalid input")

// Stage is one phase of a restore that reads a table. In every epoch it
// runs Repetitions rounds of RowsPerBatch private row reads.
type Stage struct {
	// Name identifies the stage in the priced plans.
	Name string

	// RowsPerBatch is the number of rows read in one round.
	RowsPerBatch int64

	// Repetitions is the number of rounds in one epoch.
	Repetitions int64
}

// Table is one private database of an epoch with its query schedule.
type Table struct {
	// Label identifies the table in the priced plans.
	Label string

	// Rows is the number of logical rows.
	Rows int64

	// RecordBytes is the width of one logical row.
	RecordBytes int64

	// Stages lists the phases that read the table, in schedule order.
	Stages []Stage
}

// validate rejects tables the cost formulas are not defined for.
func (t Table) validate() error {
	if t.Rows < 1 || t.RecordBytes < 1 || t.RecordBytes > maxRecordBytes {
		return fmt.Errorf("%w: table %q needs positive rows and "+
			"between 1 and %d record bytes", ErrInvalidInput,
			t.Label, maxRecordBytes)
	}
	for _, stage := range t.Stages {
		if stage.RowsPerBatch < 0 || stage.Repetitions < 0 {
			return fmt.Errorf("%w: stage %q has a negative "+
				"schedule", ErrInvalidInput, stage.Name)
		}
	}

	return nil
}

// validateModel rejects schedules that the pricers cannot report. Plans are
// keyed by table label, so the labels must be unique.
func validateModel(tables []Table, epochs int64) error {
	if epochs < 1 {
		return fmt.Errorf("%w: epochs must be positive",
			ErrInvalidInput)
	}

	seen := make(map[string]struct{}, len(tables))
	for _, table := range tables {
		if _, ok := seen[table.Label]; ok {
			return fmt.Errorf("%w: duplicate table label %q",
				ErrInvalidInput, table.Label)
		}
		seen[table.Label] = struct{}{}
	}

	return nil
}

// Tables builds the databases and the query schedule of one epoch for the
// pinned watch-set size. The full directory search reads an authenticated
// locator row at every binary-search step. The compact search instead reads
// narrow routing keys and then two authenticated boundary rows per script.
func Tables(shards, dirs, pageSlots int, compact bool,
	bodySlots int) ([]Table, error) {

	return tables(Watched, shards, dirs, pageSlots, compact, bodySlots)
}

// tables builds the schedule of one epoch for any watch-set size.
func tables(watched, shards, dirs, pageSlots int, compact bool,
	bodySlots int) ([]Table, error) {

	if min(watched, shards, dirs, pageSlots, bodySlots) < 1 {
		return nil, fmt.Errorf("%w: schedule sizes must be positive",
			ErrInvalidInput)
	}

	var (
		result  []Table
		scripts = int64(watched)
		levels  = int64(bits.Len(uint(dirs)))
	)
	directory := Stage{"authenticated directory", scripts, levels}
	if compact {
		result = append(result, Table{
			Label:       "routing keys",
			Rows:        int64(shards) * int64(dirs),
			RecordBytes: routingBytes,
			Stages:      []Stage{{"routing", scripts, levels}},
		})
		directory = Stage{"authenticated boundaries", 2 * scripts, 1}
	}

	pages := Stage{"pages", scripts * int64(pageSlots), 1}
	result = append(result, Table{
		Label:       "authenticated locator records",
		Rows:        int64(shards) * shardRows,
		RecordBytes: locatorBytes,
		Stages:      []Stage{directory, pages},
	}, Table{
		Label:       "transaction bodies and Bitcoin proofs",
		Rows:        bodyRows,
		RecordBytes: bodyBytes,
		Stages:      []Stage{{"bodies", int64(bodySlots), 1}},
	})

	return result, nil
}

// Geometry is the restore schedule that the Python wallet simulation and
// the body fixture produce. The Go port takes it as an input.
type Geometry struct {
	// Epochs is the number of height-aligned epochs scanned.
	Epochs int `json:"epochs"`

	// Watched is the number of scripts queried in every epoch.
	Watched int `json:"watched"`

	// Shards is the number of fixed shards in every epoch.
	Shards int `json:"shards"`

	// DirectorySlots is the size of the sorted directory of one shard.
	DirectorySlots int `json:"directory_slots"`

	// BodySlots is the number of private body reads in every epoch.
	BodySlots int `json:"body_slots"`
}

// PinnedGeometry returns the geometry recorded in comparison.json for the
// 365-day, 41-script restore.
func PinnedGeometry() Geometry {
	return Geometry{
		Epochs:         27,
		Watched:        Watched,
		Shards:         5037,
		DirectorySlots: 1601,
		BodySlots:      16,
	}
}

// Case is the price of one directory search and page tier in both schemes.
type Case struct {
	// Directory is "full" when every probe is verified and "boundaries"
	// when only the final boundary rows are.
	Directory string `json:"directory"`

	// PageSlots is the number of pages reserved per script per epoch.
	PageSlots int `json:"page_slots"`

	// Skrrt is the SkrrtPIR price of the schedule.
	Skrrt SkrrtResult `json:"skrrt"`

	// Duet is the DuetORAM price of the schedule.
	Duet DuetResult `json:"duet"`

	// SkrrtClientBytes is the SkrrtPIR upload and download plus the
	// broadcast shard roots.
	SkrrtClientBytes int64 `json:"skrrt_client_bytes"`

	// DuetPureAmortizedClientBytes is the amortized pure-online DuetORAM
	// client traffic plus the broadcast shard roots.
	DuetPureAmortizedClientBytes int64 `json:"duet_pure_amortized_client_bytes"`
}

// Comparison prices one geometry under every directory search and page
// tier. It holds the fields of comparison.json that follow from the
// geometry alone.
type Comparison struct {
	Geometry

	// RootsBroadcastBytes is the size of the public vector of shard
	// roots for all epochs.
	RootsBroadcastBytes int64 `json:"roots_broadcast_bytes"`

	// DirectoryRounds is the number of binary-search steps in a shard
	// directory.
	DirectoryRounds int `json:"directory_rounds"`

	// Cases lists the full directory search before the compact one, and
	// within each the 2-page tier before the 11-page tier.
	Cases []Case `json:"cases"`
}

// Compare prices both schemes on the same bounded private restore schedule
// for each directory search and page tier.
func Compare(g Geometry) (Comparison, error) {
	if min(g.Epochs, g.Watched, g.Shards, g.DirectorySlots,
		g.BodySlots) < 1 {

		return Comparison{}, fmt.Errorf("%w: geometry %+v must be "+
			"positive", ErrInvalidInput, g)
	}
	epochs := int64(g.Epochs)

	// Everyone receives the same full vector of shard roots. Root pins
	// and a fixed authenticated routing layout are part of the client
	// inputs.
	manifest := epochs * int64(g.Shards) * rootBytes

	result := Comparison{
		Geometry:            g,
		RootsBroadcastBytes: manifest,
		DirectoryRounds:     bits.Len(uint(g.DirectorySlots)),
	}
	for _, compact := range []bool{false, true} {
		directory := "full"
		if compact {
			directory = "boundaries"
		}

		for _, pageSlots := range []int{2, 11} {
			model, err := tables(
				g.Watched, g.Shards, g.DirectorySlots,
				pageSlots, compact, g.BodySlots,
			)
			if err != nil {
				return Comparison{}, err
			}
			skrrt, err := PriceSkrrt(model, epochs)
			if err != nil {
				return Comparison{}, err
			}
			duet, err := PriceDuet(model, epochs)
			if err != nil {
				return Comparison{}, err
			}

			pure := duet.Transfer.Amortized.Pure
			result.Cases = append(result.Cases, Case{
				Directory: directory,
				PageSlots: pageSlots,
				Skrrt:     skrrt,
				Duet:      duet,
				SkrrtClientBytes: manifest + skrrt.Upload +
					skrrt.Download,
				DuetPureAmortizedClientBytes: manifest + pure,
			})
		}
	}

	return result, nil
}
