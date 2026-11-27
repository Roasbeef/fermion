package privatecompare

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// cellBytes is the record width of every published shape. A wider logical
// record is split across columns of this width.
const cellBytes = 64

// ErrNoPublishedShape reports a row domain that no published shape holds.
var ErrNoPublishedShape = errors.New(
	"no published shape can cover this row domain",
)

// Shape is one SkrrtPIR parameter set published for 64-byte records.
type Shape struct {
	// Rows is the number of 64-byte records in the database.
	Rows int64

	// Batch is the number of private indices one batch retrieves.
	Batch int64

	// Up is the upload of one batch in bytes, evaluation keys included.
	Up int64

	// Down is the download of one batch in bytes.
	Down int64

	// ServerSeconds is the published time to answer one batch.
	ServerSeconds float64

	// PrepSeconds is the published time to preprocess the database.
	PrepSeconds int64
}

// PaperShapes returns the four published shapes, reconstructed from Appendix
// C, Tables 5 and 7 of the SkrrtPIR paper. They include the keys, exclude
// transport and short seeds, and match the paper's 0.1 KB precision. Each
// capacity lists its 32-index shape before its 256-index shape.
func PaperShapes() [4]Shape {
	return [4]Shape{
		{
			Rows: 1 << 24, Batch: 32, Up: 304128, Down: 61440,
			ServerSeconds: 27.0, PrepSeconds: 41,
		},
		{
			Rows: 1 << 24, Batch: 256, Up: 595456, Down: 258048,
			ServerSeconds: 57.6, PrepSeconds: 33,
		},
		{
			Rows: 1 << 27, Batch: 32, Up: 308736, Down: 61440,
			ServerSeconds: 165.8, PrepSeconds: 323,
		},
		{
			Rows: 1 << 27, Batch: 256, Up: 628736, Down: 282624,
			ServerSeconds: 158.4, PrepSeconds: 263,
		},
	}
}

// StagePlan is the batch schedule one stripe runs for one stage. The byte
// and time figures cover a single repetition in a single epoch.
type StagePlan struct {
	// Stage is the name of the priced stage.
	Stage string `json:"stage"`

	// Repetitions is the number of times the stage runs in each epoch.
	Repetitions int64 `json:"repetitions"`

	// Targets is the number of 64-byte cells one repetition retrieves.
	Targets int64 `json:"targets"`

	// Batches32 is the number of 32-index batches per repetition.
	Batches32 int64 `json:"batches32"`

	// Batches256 is the number of 256-index batches per repetition.
	Batches256 int64 `json:"batches256"`

	// Up is the upload of one repetition in bytes.
	Up int64 `json:"up"`

	// Down is the download of one repetition in bytes.
	Down int64 `json:"down"`

	// PaperAnswerSeconds sums the published answer times of the batches.
	PaperAnswerSeconds float64 `json:"paper_answer_seconds"`
}

// Stripe is one published database holding adjacent 64-byte columns of
// every logical row of a table.
type Stripe struct {
	// Columns is the number of 64-byte columns stored in the stripe.
	Columns int64 `json:"columns"`

	// PaperRows is the capacity of the published shape that holds it.
	PaperRows int64 `json:"paper_rows"`

	// Stages lists the batch schedule of every stage of the table.
	Stages []StagePlan `json:"stages"`
}

// SkrrtResult is the SkrrtPIR price of a restore over all epochs.
type SkrrtResult struct {
	// Upload is the client upload in bytes.
	Upload int64 `json:"upload"`

	// Download is the client download in bytes.
	Download int64 `json:"download"`

	// Batches is the number of batches the server answers.
	Batches int64 `json:"batches"`

	// TablePlans maps each table label to its stripe layout.
	TablePlans map[string][]Stripe `json:"table_plans"`

	// PaperAnswerSecondsSum sums the published answer time of every
	// batch, rounded to one decimal.
	PaperAnswerSecondsSum float64 `json:"paper_answer_seconds_sum"`

	// PaperServerPreprocessSecondsSum sums the published preprocessing
	// time of every shape in use.
	PaperServerPreprocessSecondsSum int64 `json:"paper_server_preprocess_seconds_sum"`

	// RawStripedDatabaseBytes is the padded size of all published
	// databases before encoding.
	RawStripedDatabaseBytes int64 `json:"raw_striped_database_bytes"`
}

// ceilDiv returns a/b rounded up, for a non-negative a and a positive b.
func ceilDiv(a, b int64) int64 {
	return (a + b - 1) / b
}

// roundTenth rounds to one decimal the way Python's round(x, 1) does: the
// exact binary value is rounded correctly, with ties going to the even
// digit, and the decimal result is read back as the nearest float64.
func roundTenth(x float64) float64 {
	// The formatted value always parses, so the error is always nil.
	rounded, _ := strconv.ParseFloat(
		strconv.FormatFloat(x, 'f', 1, 64), 64,
	)

	return rounded
}

// capacities returns the distinct published database sizes in ascending
// order.
func capacities() []int64 {
	var rows []int64
	for _, shape := range PaperShapes() {
		rows = append(rows, shape.Rows)
	}
	slices.Sort(rows)

	return slices.Compact(rows)
}

// shapesFor returns the 32-index and the 256-index shape published for a
// database of the given capacity.
func shapesFor(capacity int64) (Shape, Shape, error) {
	var pair []Shape
	for _, shape := range PaperShapes() {
		if shape.Rows == capacity {
			pair = append(pair, shape)
		}
	}
	if len(pair) != 2 {
		return Shape{}, Shape{}, fmt.Errorf("%w: no shape pair "+
			"holds %d rows", ErrNoPublishedShape, capacity)
	}

	return pair[0], pair[1], nil
}

// batchCost is one mix of published batches that covers a target count. The
// field order is the order in which two mixes are compared.
type batchCost struct {
	bytes   int64
	seconds float64
	up      int64
	down    int64
	small   int64
	large   int64
}

// compare orders batch mixes by total bytes, then answer time, then the
// remaining fields, as Python orders the equivalent tuples.
func (c batchCost) compare(other batchCost) int {
	return cmp.Or(
		cmp.Compare(c.bytes, other.bytes),
		cmp.Compare(c.seconds, other.seconds),
		cmp.Compare(c.up, other.up),
		cmp.Compare(c.down, other.down),
		cmp.Compare(c.small, other.small),
		cmp.Compare(c.large, other.large),
	)
}

// batchPlan returns the cheapest mix of 32- and 256-index batches that
// retrieves the targets from a database of the given capacity. It tries
// every count of large batches and tops up with small ones.
func batchPlan(targets, capacity int64) (batchCost, error) {
	if targets < 0 {
		return batchCost{}, fmt.Errorf("%w: negative target count",
			ErrInvalidInput)
	}
	small, large, err := shapesFor(capacity)
	if err != nil {
		return batchCost{}, err
	}

	var (
		best     batchCost
		maxLarge = ceilDiv(targets, large.Batch)
	)
	for nLarge := int64(0); nLarge <= maxLarge; nLarge++ {
		rest := max(0, targets-nLarge*large.Batch)
		nSmall := ceilDiv(rest, small.Batch)
		up := nSmall*small.Up + nLarge*large.Up
		down := nSmall*small.Down + nLarge*large.Down

		// Each product is converted explicitly so that it is rounded
		// to float64 before the addition. That forbids a fused
		// multiply-add and keeps the sum bit-identical to Python on
		// every architecture.
		seconds := float64(float64(nSmall)*small.ServerSeconds) +
			float64(float64(nLarge)*large.ServerSeconds)

		plan := batchCost{
			bytes: up + down, seconds: seconds, up: up, down: down,
			small: nSmall, large: nLarge,
		}
		if nLarge == 0 || plan.compare(best) < 0 {
			best = plan
		}
	}

	return best, nil
}

// priceStripe schedules every stage of the table on one stripe of the given
// width and capacity. It also returns the stripe's transfer in bytes for
// one epoch.
func priceStripe(table Table, width, capacity int64) (Stripe, int64, error) {
	stripe := Stripe{
		Columns:   width,
		PaperRows: capacity,
		Stages:    make([]StagePlan, 0, len(table.Stages)),
	}

	var total int64
	for _, stage := range table.Stages {
		targets := width * stage.RowsPerBatch
		plan, err := batchPlan(targets, capacity)
		if err != nil {
			return Stripe{}, 0, err
		}

		total += plan.bytes * stage.Repetitions
		stripe.Stages = append(stripe.Stages, StagePlan{
			Stage:              stage.Name,
			Repetitions:        stage.Repetitions,
			Targets:            targets,
			Batches32:          plan.small,
			Batches256:         plan.large,
			Up:                 plan.up,
			Down:               plan.down,
			PaperAnswerSeconds: plan.seconds,
		})
	}

	return stripe, total, nil
}

// stripeTable stores a stripe of 64-byte columns for all rows of the table
// in each published database and returns the stripes in column order.
//
// Every query touches every stripe, including misses and dummies. N rows
// times c columns use N*c physical 64-byte entries. The layout stays fixed
// over all phases. The dynamic program minimizes transferred bytes within
// this family of published shapes and prefers fewer stripes on a tie. Among
// layouts that still tie it keeps the first one found when the width of the
// last stripe and then the capacity are tried in ascending order.
func stripeTable(table Table) ([]Stripe, error) {
	if err := table.validate(); err != nil {
		return nil, err
	}
	sizes := capacities()
	columns := ceilDiv(table.RecordBytes, cellBytes)

	// best[n] is the cheapest layout of the first n columns. It keeps
	// only its last stripe, whose width leads back to the layout of the
	// columns before it.
	type layout struct {
		found   bool
		bytes   int64
		stripes int
		last    Stripe
	}
	best := make([]layout, columns+1)
	best[0].found = true

	for count := int64(1); count <= columns; count++ {
		for width := int64(1); width <= count; width++ {
			prev := best[count-width]
			if !prev.found {
				continue
			}

			for _, capacity := range sizes {
				// The stripe needs rows*width cells.
				if width > capacity/table.Rows {
					continue
				}

				stripe, bytes, err := priceStripe(
					table, width, capacity,
				)
				if err != nil {
					return nil, err
				}

				// A strict comparison keeps the first minimum.
				next := layout{
					found:   true,
					bytes:   prev.bytes + bytes,
					stripes: prev.stripes + 1,
					last:    stripe,
				}
				cur := best[count]
				if !cur.found || next.bytes < cur.bytes ||
					(next.bytes == cur.bytes &&
						next.stripes < cur.stripes) {

					best[count] = next
				}
			}
		}
	}
	if !best[columns].found {
		return nil, ErrNoPublishedShape
	}

	stripes := make([]Stripe, best[columns].stripes)
	for i, count := len(stripes)-1, columns; i >= 0; i-- {
		stripes[i] = best[count].last
		count -= stripes[i].Columns
	}

	return stripes, nil
}

// PriceSkrrt lays out every table with the cheapest published stripes and
// prices the schedule over the given number of epochs. Table labels must be
// unique.
func PriceSkrrt(tables []Table, epochs int64) (SkrrtResult, error) {
	if err := validateModel(tables, epochs); err != nil {
		return SkrrtResult{}, err
	}

	result := SkrrtResult{
		TablePlans: make(map[string][]Stripe, len(tables)),
	}
	var seconds float64
	for _, table := range tables {
		stripes, err := stripeTable(table)
		if err != nil {
			return SkrrtResult{}, fmt.Errorf("table %q: %w",
				table.Label, err)
		}
		result.TablePlans[table.Label] = stripes

		for _, stripe := range stripes {
			small, large, err := shapesFor(stripe.PaperRows)
			if err != nil {
				return SkrrtResult{}, err
			}
			result.RawStripedDatabaseBytes += stripe.PaperRows *
				cellBytes * epochs

			var used32, used256 bool
			for _, stage := range stripe.Stages {
				repeat := stage.Repetitions * epochs
				batches := stage.Batches32 + stage.Batches256
				result.Upload += stage.Up * repeat
				result.Download += stage.Down * repeat
				result.Batches += batches * repeat

				// The conversion forbids a fused multiply-add.
				seconds += float64(stage.PaperAnswerSeconds *
					float64(repeat))

				used32 = used32 || stage.Batches32 > 0
				used256 = used256 || stage.Batches256 > 0
			}

			// A database is preprocessed once per epoch for each
			// batch size that queries it.
			prep := &result.PaperServerPreprocessSecondsSum
			if used32 {
				*prep += epochs * small.PrepSeconds
			}
			if used256 {
				*prep += epochs * large.PrepSeconds
			}
		}
	}
	result.PaperAnswerSecondsSum = roundTenth(seconds)

	return result, nil
}

// PhysicalIndices maps one logical row to its private 64-byte cells within
// a column stripe. Cell c of the row is stored at index c*logicalRows +
// logicalIndex.
func PhysicalIndices(logicalIndex, logicalRows,
	stripeColumns int64) ([]int64, error) {

	if logicalIndex < 0 || logicalIndex >= logicalRows ||
		stripeColumns < 1 {

		return nil, fmt.Errorf("%w: stripe coordinate",
			ErrInvalidInput)
	}

	cells := make([]int64, stripeColumns)
	for column := range cells {
		cells[column] = int64(column)*logicalRows + logicalIndex
	}

	return cells, nil
}
