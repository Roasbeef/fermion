# Range filter experiment

Build and verify a range object with the [two-block synthetic projection](testdata/projection.json) from the repository root.

```sh
go run ./cmd/fermion-range build \
  -projection cmd/fermion-range/testdata/projection.json -out sample.frc
go run ./cmd/fermion-range verify \
  -projection cmd/fermion-range/testdata/projection.json -object sample.frc -script 54
go run ./cmd/fermion-range verify \
  -projection cmd/fermion-range/testdata/projection.json -object sample.frc -script 55
```

The first query reports `possible match` for script `54`, which appears only in a spent output. The second reports `authenticated negative` for the synthetic interval. Both verify commands print commitment `88524efb2eb37730ac888925e82fccaecf35de8276b55f2b24d43bb4bae82a56`.

For an actual interval, supply an independently authenticated projection of every block on the accepted branch and the previous output resolved for every non-coinbase input. A sender can calculate a commitment over any object. Verification checks the interval and rebuilds its union from the local projection before answering a query.

The JSON uses eight hex digits for the network magic and 64 hex digits in Bitcoin display order for each block hash. Heights are decimal. Each block supplies both script arrays, with an empty array for an empty group. Scripts use hex strings. Supply blocks in ascending contiguous order, up to 16 per object.
