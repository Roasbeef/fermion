package neutrinoadapter

import (
	"bytes"
	"testing"

	"github.com/btcsuite/btcd/address/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/archive"
	"github.com/roasbeef/fermion/extract"
	"github.com/roasbeef/fermion/pir"
	"github.com/roasbeef/fermion/pir/xor"
	"github.com/roasbeef/fermion/walletrestore"
)

func derive(branch walletrestore.Branch, index uint32) (address.Address, error) {
	key := [20]byte{byte(branch), byte(index), 7}
	return address.NewAddressWitnessPubKeyHash(key[:], params)
}

func buildArchive(t *testing.T, chain fixtureChain, stop uint32) *archive.Snapshot {
	t.Helper()
	genesis := chain.blocks[0].BlockHash()
	prior, err := extract.NewState(genesis, genesis, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := extract.Build(prior, extract.Pin{
		PriorRoot: prior.Commitment(), StopHeight: stop, StopHash: chain.blocks[stop].BlockHash(),
	}, func(height uint32) ([]byte, error) {
		var out bytes.Buffer
		err := chain.blocks[height].Serialize(&out)
		return out.Bytes(), err
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func evidence(t *testing.T, snapshot *archive.Snapshot, withhold bool) walletrestore.FetchEvidence {
	t.Helper()
	manifest := snapshot.Manifest()
	domain, err := pir.XORProofRows(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var image []byte
	for index := range manifest.RowCount {
		row, err := snapshot.Row(index)
		if err != nil {
			t.Fatal(err)
		}
		proof, err := snapshot.Proof(index)
		if err != nil {
			t.Fatal(err)
		}
		image = append(image, row...)
		for _, sibling := range proof.Siblings {
			image = append(image, sibling[:]...)
		}
	}
	var replicas [2]*xor.Database
	for i := range replicas {
		replicas[i], err = xor.NewDatabase(domain, image)
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(index uint32) *archive.ProvenRow {
		queries, request, err := xor.NewQueries(domain, index)
		if err != nil {
			t.Fatal(err)
		}
		var answers [2]xor.Answer
		for i, replica := range replicas {
			answers[i], err = replica.Answer(queries[i])
			if err != nil {
				t.Fatal(err)
			}
		}
		encoded, err := request.Combine(answers)
		if err != nil {
			t.Fatal(err)
		}
		siblings := make([]archive.Hash, manifest.ProofDepth())
		for i := range siblings {
			offset := archive.RowSize + i*len(siblings[i])
			copy(siblings[i][:], encoded[offset:])
		}
		return &archive.ProvenRow{
			Data:  encoded[:archive.RowSize],
			Proof: archive.Proof{Index: index, Siblings: siblings},
		}
	}

	return func(script []byte) (walletrestore.Evidence, error) {
		var result walletrestore.Evidence
		for index := uint32(0); index < snapshot.Manifest().DirectoryCount; index++ {
			row := read(index)
			directory, err := archive.VerifyDirectoryRow(snapshot.Manifest(),
				snapshot.Root(), *row)
			if err != nil {
				return result, err
			}
			switch bytes.Compare(directory.Script(), script) {
			case -1:
				result.Lower = row
			case 1:
				result.Upper = row
				return result, nil
			default:
				result = walletrestore.Evidence{Directory: row}
				first, count := directory.PageRange()
				if withhold {
					count--
				}
				for i := range count {
					result.Pages = append(result.Pages, *read(first + i))
				}
				return result, nil
			}
		}
		return result, nil
	}
}

func oracle(t *testing.T, chain fixtureChain, script []byte) []archive.Record {
	t.Helper()
	known := make(map[wire.OutPoint]bool)
	var history []archive.Record
	for height, block := range chain.blocks {
		for pos, tx := range block.Transactions {
			locator, err := archive.NewLocator(uint64(height), uint64(pos))
			if err != nil {
				t.Fatal(err)
			}
			for i, output := range tx.TxOut {
				if !bytes.Equal(output.PkScript, script) {
					continue
				}
				out := wire.OutPoint{Hash: tx.TxHash(), Index: uint32(i)}
				known[out] = true
				history = append(history, archive.Record{Script: script, Event: archive.Event{
					Locator: locator, Kind: archive.Receive, Index: uint32(i), Value: uint64(output.Value),
					Outpoint: archive.Outpoint{TxID: out.Hash, Index: out.Index},
				}})
			}
			for i, input := range tx.TxIn {
				out := input.PreviousOutPoint
				if known[out] {
					delete(known, out)
					history = append(history, archive.Record{Script: script, Event: archive.Event{
						Locator: locator, Kind: archive.Spend, Index: uint32(i),
						Outpoint: archive.Outpoint{TxID: out.Hash, Index: out.Index},
					}})
				}
			}
		}
	}
	return history
}
