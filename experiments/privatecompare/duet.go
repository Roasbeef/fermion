package privatecompare

import (
	"errors"
	"fmt"
	"math/big"
)

const (
	// maxTreeHeight bounds the tree height so that node counts and
	// capacities stay far inside int64.
	maxTreeHeight = 32

	// wideTreeRows is the logical row count above which a table needs
	// the wide tree.
	wideTreeRows = 10_000_000
)

// ErrCapacityExceeded reports a table with more rows than its tree holds.
var ErrCapacityExceeded = errors.New("ORAM capacity exceeded")

// Tree is a DuetORAM tree parameter set from the pinned artifact.
type Tree struct {
	// Height is the artifact's tree height parameter.
	Height int64 `json:"height"`

	// EvictionInterval is the number of accesses between evictions.
	EvictionInterval int64 `json:"eviction_interval"`

	// BucketRows is the number of blocks one bucket holds.
	BucketRows int64 `json:"bucket_rows"`
}

// narrowTree returns the parameters that fit the routing and body spaces.
func narrowTree() Tree {
	return Tree{Height: 16, EvictionInterval: 253, BucketRows: 340}
}

// wideTree returns the parameters that fit the full locator space.
func wideTree() Tree {
	return Tree{Height: 17, EvictionInterval: 315, BucketRows: 390}
}

// validate rejects parameters outside the domain of the cost formulas.
func (t Tree) validate() error {
	if t.Height < 1 || t.Height > maxTreeHeight ||
		t.EvictionInterval < 1 || t.BucketRows < 1 {

		return fmt.Errorf("%w: tree %+v", ErrInvalidInput, t)
	}

	return nil
}

// Capacity returns the number of logical rows the tree can hold. A tree
// with invalid parameters, such as the zero value, holds no rows.
func (t Tree) Capacity() int64 {
	if t.validate() != nil {
		return 0
	}

	return t.EvictionInterval<<(t.Height-1) - 1
}

// TreePlan is the DuetORAM cost of serving one table from one tree per
// epoch. Unless a field says otherwise it covers all epochs.
type TreePlan struct {
	// Tree is the parameter set of the tree.
	Tree Tree `json:"tree"`

	// Capacity is the number of logical rows the tree can hold.
	Capacity int64 `json:"capacity"`

	// LogicalRows is the number of rows of the table.
	LogicalRows int64 `json:"logical_rows"`

	// BlockBytesWithID is the size of a stored block: the record and its
	// 8-byte ID, padded to whole AES blocks.
	BlockBytesWithID int64 `json:"block_bytes_with_id"`

	// AccessCount is the number of logical accesses.
	AccessCount int64 `json:"access_count"`

	// ReadWriteBytes is the client traffic of all reads and write-backs
	// on both replicas.
	ReadWriteBytes int64 `json:"read_write_bytes"`

	// EvictionsCleanStart counts evictions when every epoch starts from
	// pristine counters.
	EvictionsCleanStart int64 `json:"evictions_clean_start"`

	// EvictionsAmortized is the exact long-run eviction count, written
	// as a fraction in lowest terms or as an integer.
	EvictionsAmortized string `json:"evictions_amortized"`

	// PureClientBytesPerEviction is the client traffic of one eviction
	// in the pure-online protocol.
	PureClientBytesPerEviction int64 `json:"pure_client_bytes_per_eviction"`

	// SplitOnlineClientBytesPerEviction is the online client traffic of
	// one eviction in the split protocol.
	SplitOnlineClientBytesPerEviction int64 `json:"split_online_client_bytes_per_eviction"`

	// SplitOfflineClientBytesPerEviction is the client preprocessing
	// traffic of one eviction in the split protocol.
	SplitOfflineClientBytesPerEviction int64 `json:"split_offline_client_bytes_per_eviction"`

	// PeerBytesPerEviction is the server-to-server traffic of one
	// eviction.
	PeerBytesPerEviction int64 `json:"peer_bytes_per_eviction"`

	// SetupUploadAllTrees is the client upload that initializes both
	// replicas of every epoch's tree.
	SetupUploadAllTrees int64 `json:"setup_upload_all_trees"`

	// PositionMapPerEpoch is the size in bytes of the client's local
	// position map for one epoch.
	PositionMapPerEpoch int64 `json:"position_map_per_epoch"`

	// ClientMetadataPerEpoch is the size in bytes of the client's
	// bucket metadata for one epoch.
	ClientMetadataPerEpoch int64 `json:"client_metadata_per_epoch"`
}

// amortizedEvictions returns the exact long-run eviction count of the plan.
func (p TreePlan) amortizedEvictions() *big.Rat {
	return big.NewRat(p.AccessCount, p.Tree.EvictionInterval)
}

// Transfer splits DuetORAM traffic in bytes by protocol variant and party.
type Transfer struct {
	// Pure is the client traffic of the pure-online protocol.
	Pure int64 `json:"pure"`

	// SplitOnline is the online client traffic of the split protocol.
	SplitOnline int64 `json:"split_online"`

	// SplitOffline is the client preprocessing of the split protocol.
	SplitOffline int64 `json:"split_offline"`

	// Peer is the traffic between the two servers.
	Peer int64 `json:"peer"`
}

// TransferTotals holds the transfer under both eviction counting rules.
type TransferTotals struct {
	// Clean charges the evictions of trees with pristine counters.
	Clean Transfer `json:"clean"`

	// Amortized charges the long-run fractional eviction rate, rounded
	// half to even to whole bytes.
	Amortized Transfer `json:"amortized"`
}

// DuetResult is the DuetORAM price of a restore over all epochs.
type DuetResult struct {
	// TreePlans maps each table label to the cost of its tree.
	TreePlans map[string]TreePlan `json:"tree_plans"`

	// Transfer is the application payload moved during the restore.
	Transfer TransferTotals `json:"transfer"`

	// SetupUpload is the client upload that initializes every tree.
	SetupUpload int64 `json:"setup_upload"`

	// PositionMapBytesAllEpochs is the size of the client's local
	// position maps for all epochs.
	PositionMapBytesAllEpochs int64 `json:"position_map_bytes_all_epochs"`
}

// tableCost prices the accesses of one table against one tree per epoch.
func tableCost(table Table, tree Tree, epochs int64) (TreePlan, error) {
	if err := table.validate(); err != nil {
		return TreePlan{}, err
	}
	if err := tree.validate(); err != nil {
		return TreePlan{}, err
	}
	if epochs < 1 {
		return TreePlan{}, fmt.Errorf("%w: epochs must be positive",
			ErrInvalidInput)
	}
	if table.Rows > tree.Capacity() {
		return TreePlan{}, ErrCapacityExceeded
	}
	h, a, z := tree.Height, tree.EvictionInterval, tree.BucketRows

	// Upstream embeds an 8-byte ID in every block. Round to whole AES
	// blocks.
	block := 16 * ((table.RecordBytes + 8 + 15) / 16)
	slots := z * (h + 2)
	nodes := int64(1)<<(h+1) - 1

	var accesses int64
	for _, stage := range table.Stages {
		accesses += stage.RowsPerBatch * stage.Repetitions
	}

	// Aggregate both replicas before control and transport overhead.
	// Even a logical read returns a block and writes it back to a new
	// physical slot.
	readWrite := 2*(8+z*(h+1)+block) + 2*(block+24)

	plan := TreePlan{
		Tree:                tree,
		Capacity:            tree.Capacity(),
		LogicalRows:         table.Rows,
		BlockBytesWithID:    block,
		AccessCount:         epochs * accesses,
		ReadWriteBytes:      epochs * accesses * readWrite,
		EvictionsCleanStart: epochs * (accesses / a),

		SetupUploadAllTrees:    epochs * 2 * (nodes*z*(block+16) + 16),
		PositionMapPerEpoch:    (tree.Capacity() + 1) * 48,
		ClientMetadataPerEpoch: nodes * z * 8,
	}
	plan.EvictionsAmortized = plan.amortizedEvictions().RatString()

	plan.PureClientBytesPerEviction = 2 * (24 + (8+3*block)*slots)
	plan.SplitOnlineClientBytesPerEviction = 2 * (24 + 24*slots)
	plan.SplitOfflineClientBytesPerEviction = 32 * (slots*slots + 1)
	plan.PeerBytesPerEviction = 4 * block * slots

	return plan, nil
}

// transferSum accumulates exact transfer totals before the final rounding.
// The zero value is an empty sum.
type transferSum struct {
	pure         big.Rat
	splitOnline  big.Rat
	splitOffline big.Rat
	peer         big.Rat
}

// add charges the plan's accesses and the given number of its evictions.
func (s *transferSum) add(plan TreePlan, evictions *big.Rat) {
	charge := func(total *big.Rat, fixed, perEviction int64) {
		cost := new(big.Rat).SetInt64(perEviction)
		cost.Mul(cost, evictions)
		cost.Add(cost, new(big.Rat).SetInt64(fixed))
		total.Add(total, cost)
	}

	charge(
		&s.pure, plan.ReadWriteBytes, plan.PureClientBytesPerEviction,
	)
	charge(
		&s.splitOnline, plan.ReadWriteBytes,
		plan.SplitOnlineClientBytesPerEviction,
	)
	charge(&s.splitOffline, 0, plan.SplitOfflineClientBytesPerEviction)
	charge(&s.peer, 0, plan.PeerBytesPerEviction)
}

// round converts the totals to whole bytes, rounding half to even.
func (s *transferSum) round() (Transfer, error) {
	var err error
	bytes := func(total *big.Rat) int64 {
		rounded := roundHalfEven(total)
		if !rounded.IsInt64() {
			err = fmt.Errorf("%w: transfer exceeds int64",
				ErrInvalidInput)
		}

		return rounded.Int64()
	}

	transfer := Transfer{
		Pure:         bytes(&s.pure),
		SplitOnline:  bytes(&s.splitOnline),
		SplitOffline: bytes(&s.splitOffline),
		Peer:         bytes(&s.peer),
	}
	if err != nil {
		return Transfer{}, err
	}

	return transfer, nil
}

// roundHalfEven rounds to the nearest integer and sends an exact half to
// the even neighbor, as Python's round does for a Fraction.
func roundHalfEven(r *big.Rat) *big.Int {
	// The denominator is positive, so Euclidean division yields the
	// floor and a remainder in [0, denominator).
	floor, rem := new(big.Int).DivMod(r.Num(), r.Denom(), new(big.Int))

	half := rem.Lsh(rem, 1).Cmp(r.Denom())
	if half > 0 || (half == 0 && floor.Bit(0) == 1) {
		floor.Add(floor, big.NewInt(1))
	}

	return floor
}

// PriceDuet assigns every table the smallest pinned tree meant for its row
// count and prices the schedule over the given number of epochs. Table
// labels must be unique.
func PriceDuet(tables []Table, epochs int64) (DuetResult, error) {
	if err := validateModel(tables, epochs); err != nil {
		return DuetResult{}, err
	}

	result := DuetResult{
		TreePlans: make(map[string]TreePlan, len(tables)),
	}
	var clean, amortized transferSum
	for _, table := range tables {
		tree := narrowTree()
		if table.Rows > wideTreeRows {
			tree = wideTree()
		}

		plan, err := tableCost(table, tree, epochs)
		if err != nil {
			return DuetResult{}, fmt.Errorf("table %q: %w",
				table.Label, err)
		}
		result.TreePlans[table.Label] = plan
		result.SetupUpload += plan.SetupUploadAllTrees
		result.PositionMapBytesAllEpochs += plan.PositionMapPerEpoch *
			epochs

		clean.add(plan, new(big.Rat).SetInt64(plan.EvictionsCleanStart))
		amortized.add(plan, plan.amortizedEvictions())
	}

	var err error
	result.Transfer.Clean, err = clean.round()
	if err != nil {
		return DuetResult{}, err
	}
	result.Transfer.Amortized, err = amortized.round()
	if err != nil {
		return DuetResult{}, err
	}

	return result, nil
}
