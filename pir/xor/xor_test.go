package xor

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
)

func testDomain(rows, rowSize uint32) Domain {
	return Domain{
		SnapshotID: [32]byte{1},
		TableID:    [32]byte{2},
		Shape:      Shape{RowCount: rows, RowSize: rowSize},
	}
}

func testImage(domain Domain) []byte {
	image := make([]byte, domain.Shape.RowCount*domain.Shape.RowSize)
	for i := range image {
		image[i] = byte(41*i) ^ byte(i/13)
	}

	return image
}

func testDatabase(t testing.TB, domain Domain, image []byte) *Database {
	t.Helper()
	database, err := NewDatabase(domain, image)
	if err != nil {
		t.Fatal(err)
	}

	return database
}

func queryReplicas(replicas [2]*Database, queries [2]Query) ([2]Answer, error) {
	var answers [2]Answer
	for i, replica := range replicas {
		answer, err := replica.Answer(queries[i])
		if err != nil {
			return [2]Answer{}, err
		}
		answers[i] = answer
	}

	return answers, nil
}

// TestExhaustivePrivacyAndRecovery enumerates all raw one-byte masks,
// including padding bits. For each row and replica, it checks the selector
// is uniform and the reconstructed bytes equal the original image row.
func TestExhaustivePrivacyAndRecovery(t *testing.T) {
	t.Parallel()

	for rowCount := uint32(1); rowCount <= 8; rowCount++ {
		t.Run(fmt.Sprintf("%d_rows", rowCount), func(t *testing.T) {
			const rowSize = 3
			domain := testDomain(rowCount, rowSize)
			image := testImage(domain)
			replicas := [2]*Database{
				testDatabase(t, domain, image),
				testDatabase(t, domain, image),
			}
			tokens := [2][16]byte{{2}, {3}}
			request := Request{domain: domain, tokens: tokens}

			for index := uint32(0); index < rowCount; index++ {
				var frequencies [2][256]int
				for raw := range 256 {
					shares := shareSelectors([]byte{byte(raw)},
						rowCount, index)
					var queries [2]Query
					for replica, share := range shares {
						frequencies[replica][share[0]]++
						queries[replica] = Query{
							Domain:   domain,
							Token:    tokens[replica],
							Selector: share,
						}
					}

					answers, err := queryReplicas(replicas, queries)
					if err != nil {
						t.Fatal(err)
					}
					recovered, err := request.Combine(answers)
					if err != nil {
						t.Fatal(err)
					}
					want := image[index*rowSize : (index+1)*rowSize]
					if !bytes.Equal(recovered, want) {
						t.Fatalf("row %d mask %02x got %x, want %x",
							index, raw, recovered, want)
					}
				}

				for replica, counts := range frequencies {
					for selector, count := range counts {
						want := 0
						if selector < 1<<rowCount {
							want = 256 / (1 << rowCount)
						}
						if count != want {
							t.Fatalf("replica %d row %d selector %02x "+
								"frequency %d, want %d",
								replica, index, selector, count, want)
						}
					}
				}
			}
		})
	}
}

func TestFreshQueriesAcrossByteBoundaries(t *testing.T) {
	t.Parallel()

	for _, rowCount := range []uint32{1, 7, 8, 9, 16, 17, 63, 64, 65} {
		t.Run(fmt.Sprintf("%d_rows", rowCount), func(t *testing.T) {
			const rowSize = 7
			domain := testDomain(rowCount, rowSize)
			image := testImage(domain)
			replicas := [2]*Database{
				testDatabase(t, domain, image),
				testDatabase(t, domain, image),
			}

			for index := uint32(0); index < rowCount; index++ {
				queries, request, err := NewQueries(domain, index)
				if err != nil {
					t.Fatal(err)
				}
				if queries[0].Token == queries[1].Token {
					t.Fatal("replica tokens coincide")
				}
				for i, left := range queries[0].Selector {
					var want byte
					if uint32(i) == index/8 {
						want = 1 << (index % 8)
					}
					if got := left ^ queries[1].Selector[i]; got != want {
						t.Fatalf("row %d selector byte %d XOR %x, want %x",
							index, i, got, want)
					}
				}

				answers, err := queryReplicas(replicas, queries)
				if err != nil {
					t.Fatal(err)
				}
				recovered, err := request.Combine(answers)
				if err != nil {
					t.Fatal(err)
				}
				want := image[index*rowSize : (index+1)*rowSize]
				if !bytes.Equal(recovered, want) {
					t.Fatalf("row %d got %x, want %x", index,
						recovered, want)
				}
			}
		})
	}
}

func TestShapeLimits(t *testing.T) {
	t.Parallel()

	for _, shape := range []Shape{
		{},
		{1, 0},
		{0, 1},
		{MaxRows + 1, 1},
		{1, MaxRowSize + 1},
		{MaxImageSize/MaxRowSize + 1, MaxRowSize},
		{math.MaxUint32, math.MaxUint32},
	} {
		if _, err := shape.SelectorSize(); !errors.Is(err, ErrShape) {
			t.Errorf("shape %+v returned %v, want ErrShape", shape, err)
		}
	}

	for _, test := range []struct {
		shape Shape
		bytes int
	}{
		{Shape{1, MaxRowSize}, 1},
		{Shape{MaxRows, 1}, MaxRows / 8},
		{Shape{MaxImageSize / MaxRowSize, MaxRowSize}, 512},
	} {
		got, err := test.shape.SelectorSize()
		if err != nil || got != test.bytes {
			t.Errorf("shape %+v returned (%d, %v), want (%d, nil)",
				test.shape, got, err, test.bytes)
		}
	}
}

func TestDomainAndIndexValidation(t *testing.T) {
	t.Parallel()

	domain := testDomain(3, 2)
	for _, invalid := range []Domain{
		{SnapshotID: domain.SnapshotID, Shape: domain.Shape},
		{TableID: domain.TableID, Shape: domain.Shape},
	} {
		if _, _, err := NewQueries(invalid, 0); !errors.Is(err, ErrDomain) {
			t.Errorf("invalid domain returned %v, want ErrDomain", err)
		}
	}
	if _, _, err := NewQueries(domain, 3); !errors.Is(err, ErrIndex) {
		t.Errorf("out-of-bounds row returned %v, want ErrIndex", err)
	}

	for _, size := range []int{0, 5, 7} {
		_, err := NewDatabase(domain, make([]byte, size))
		if !errors.Is(err, ErrImage) {
			t.Errorf("image size %d returned %v, want ErrImage", size, err)
		}
	}
}

func TestServerRejectsMalformedQueries(t *testing.T) {
	t.Parallel()

	domain := testDomain(9, 3)
	database := testDatabase(t, domain, testImage(domain))
	other := domain
	other.SnapshotID[0]++
	for _, test := range []struct {
		name  string
		query Query
		err   error
	}{
		{"short", Query{Domain: domain, Selector: []byte{0}}, ErrSelector},
		{"long", Query{Domain: domain, Selector: []byte{0, 0, 0}}, ErrSelector},
		{"padding", Query{Domain: domain, Selector: []byte{0, 2}}, ErrSelector},
		{"snapshot", Query{Domain: other, Selector: []byte{0, 0}}, ErrDomain},
	} {
		t.Run(test.name, func(t *testing.T) {
			answer, err := database.Answer(test.query)
			if !errors.Is(err, test.err) || answer.Data != nil {
				t.Fatalf("answer (%+v, %v), want empty share and %v",
					answer, err, test.err)
			}
		})
	}

	// An all-zero mask is a valid selector and returns a full-size share.
	answer, err := database.Answer(Query{
		Domain:   domain,
		Selector: []byte{0, 0},
	})
	if err != nil || !bytes.Equal(answer.Data, []byte{0, 0, 0}) {
		t.Fatalf("zero selector got (%x, %v), want 000000", answer.Data, err)
	}
}

func TestCombineBindsAnswersToDomainAndRequest(t *testing.T) {
	t.Parallel()

	domain := testDomain(9, 3)
	database := testDatabase(t, domain, testImage(domain))
	queries, request, err := NewQueries(domain, 4)
	if err != nil {
		t.Fatal(err)
	}
	answers, err := queryReplicas([2]*Database{database, database}, queries)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name   string
		mutate func(*[2]Answer)
		err    error
	}{
		{"snapshot", func(a *[2]Answer) { a[1].Domain.SnapshotID[0]++ }, ErrDomain},
		{"table", func(a *[2]Answer) { a[1].Domain.TableID[0]++ }, ErrDomain},
		{"shape", func(a *[2]Answer) { a[1].Domain.Shape.RowCount++ }, ErrDomain},
		{"token", func(a *[2]Answer) { a[1].Token[1]++ }, ErrToken},
		{"swap", func(a *[2]Answer) { a[0], a[1] = a[1], a[0] }, ErrToken},
		{"duplicate", func(a *[2]Answer) { a[1] = a[0] }, ErrToken},
		{"short", func(a *[2]Answer) { a[1].Data = a[1].Data[:2] }, ErrAnswer},
		{"long", func(a *[2]Answer) { a[1].Data = make([]byte, 4) }, ErrAnswer},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := answers
			test.mutate(&changed)
			row, err := request.Combine(changed)
			if !errors.Is(err, test.err) || row != nil {
				t.Fatalf("combined (%x, %v), want empty row and %v",
					row, err, test.err)
			}
		})
	}
}

func TestImageAndSharesHaveIndependentStorage(t *testing.T) {
	t.Parallel()

	domain := testDomain(9, 5)
	image := testImage(domain)
	want := bytes.Clone(image[40:45])
	replicas := [2]*Database{
		testDatabase(t, domain, image),
		testDatabase(t, domain, image),
	}
	clear(image)

	queries, request, err := NewQueries(domain, 8)
	if err != nil {
		t.Fatal(err)
	}
	rightSelector := bytes.Clone(queries[1].Selector)
	queries[0].Selector[0] ^= 1
	if !bytes.Equal(queries[1].Selector, rightSelector) {
		t.Fatal("query selectors share storage")
	}
	queries[0].Selector[0] ^= 1

	shares, err := queryReplicas(replicas, queries)
	if err != nil {
		t.Fatal(err)
	}
	row, err := request.Combine(shares)
	if err != nil || !bytes.Equal(row, want) {
		t.Fatalf("combined (%x, %v), want %x", row, err, want)
	}
	clear(row)
	row, err = request.Combine(shares)
	if err != nil || !bytes.Equal(row, want) {
		t.Fatalf("combining again got (%x, %v), want %x", row, err, want)
	}
}

func TestConcurrentReplicaAnswers(t *testing.T) {
	t.Parallel()

	const (
		clients = 16
		rowSize = 13
	)
	domain := testDomain(33, rowSize)
	image := testImage(domain)
	replicas := [2]*Database{
		testDatabase(t, domain, image),
		testDatabase(t, domain, image),
	}
	failures := make(chan error, clients)

	var workers sync.WaitGroup
	for client := range clients {
		workers.Go(func() {
			index := uint32(client * 2)
			queries, request, err := NewQueries(domain, index)
			if err != nil {
				failures <- err
				return
			}
			answers, err := queryReplicas(replicas, queries)
			if err != nil {
				failures <- err
				return
			}
			row, err := request.Combine(answers)
			if err != nil {
				failures <- err
				return
			}
			want := image[index*rowSize : (index+1)*rowSize]
			if !bytes.Equal(row, want) {
				failures <- fmt.Errorf("row %d got %x, want %x",
					index, row, want)
			}
		})
	}

	workers.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
}

func TestUninitializedHandlesRejectRequests(t *testing.T) {
	t.Parallel()

	domain := testDomain(1, 1)
	query := Query{Domain: domain, Selector: []byte{1}}
	var database Database
	if _, err := database.Answer(query); !errors.Is(err, ErrImage) {
		t.Fatalf("zero database answered with %v, want ErrImage", err)
	}

	var request Request
	if _, err := request.Combine([2]Answer{}); !errors.Is(err, ErrDomain) {
		t.Fatalf("zero request returned %v, want ErrDomain", err)
	}
	if err := (Answer{}).Validate(); !errors.Is(err, ErrDomain) {
		t.Fatalf("zero answer returned %v, want ErrDomain", err)
	}

	replica := testDatabase(t, domain, []byte{1})
	if replica.Domain() != domain {
		t.Fatalf("replica domain is %+v, want %+v", replica.Domain(), domain)
	}
}
