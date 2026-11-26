package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/roasbeef/fermion/rangefilter"
)

const maxProjectionFileSize = 36 << 20

type blockJSON struct {
	Height           *uint32  `json:"height"`
	Hash             string   `json:"hash"`
	PrevHash         string   `json:"prev_hash"`
	Outputs          []string `json:"outputs"`
	SpentPrevOutputs []string `json:"spent_prev_outputs"`
}

type projectionJSON struct {
	Network string      `json:"network"`
	Blocks  []blockJSON `json:"blocks"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "build" && args[0] != "verify") {
		return errors.New("use fermion-range build -projection FILE -out FILE or fermion-range verify -projection FILE -object FILE")
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	projectFile := flags.String("projection", "", "JSON projection from authenticated blocks and resolved prevouts")
	var objectFile *string
	var scripts [][]byte
	if command == "build" {
		objectFile = flags.String("out", "", "new file for the serialized range object")
	} else {
		objectFile = flags.String("object", "", "serialized range object to verify")
		flags.Func("script", "hex script to query after verification (repeatable)", func(text string) error {
			script, err := hex.DecodeString(text)
			if err != nil {
				return err
			}
			scripts = append(scripts, script)
			return nil
		})
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *projectFile == "" || *objectFile == "" || flags.NArg() != 0 {
		return errors.New("provide -projection and an object path. Use -out for build or -object for verify")
	}

	network, projection, err := loadProjection(*projectFile)
	if err != nil {
		return err
	}
	if command == "build" {
		object, err := rangefilter.Build(network, projection)
		if err != nil {
			return err
		}
		return writeNew(*objectFile, object)
	}

	object, err := readBounded(*objectFile, rangefilter.MaxObjectSize)
	if err != nil {
		return err
	}
	verified, err := rangefilter.Verify(object, network, projection)
	if err != nil {
		return err
	}
	descriptor, _ := verified.Descriptor()
	commitment, _ := verified.Commitment()
	if _, err := fmt.Fprintf(stdout, "verified inclusive range %d-%d, commitment %x\n",
		descriptor.FirstHeight, descriptor.LastHeight, commitment); err != nil {
		return err
	}
	if len(scripts) == 0 {
		return nil
	}
	match, err := verified.MatchAny(scripts)
	if err != nil {
		return err
	}
	if match {
		_, err = fmt.Fprintln(stdout, "possible match")
	} else {
		_, err = fmt.Fprintln(stdout, "authenticated negative")
	}
	return err
}

func loadProjection(path string) (uint32, []rangefilter.Block, error) {
	data, err := readBounded(path, maxProjectionFileSize)
	if err != nil {
		return 0, nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var raw projectionJSON
	if err := decoder.Decode(&raw); err != nil {
		return 0, nil, fmt.Errorf("projection JSON: %w", err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return 0, nil, errors.New("trailing data after the projection JSON")
	}

	network, err := strconv.ParseUint(raw.Network, 16, 32)
	if err != nil || len(raw.Network) != 8 {
		return 0, nil, errors.New("projection network must be eight hexadecimal digits")
	}
	if len(raw.Blocks) == 0 || len(raw.Blocks) > rangefilter.MaxBlocks {
		return 0, nil, fmt.Errorf("projection must contain 1 to %d blocks", rangefilter.MaxBlocks)
	}

	var scriptCount, scriptBytes int
	blocks := make([]rangefilter.Block, len(raw.Blocks))
	for i, record := range raw.Blocks {
		if record.Height == nil || record.Outputs == nil || record.SpentPrevOutputs == nil {
			return 0, nil, fmt.Errorf("block %d must supply height, outputs and spent_prev_outputs", i)
		}
		hash, err := decodeHash(record.Hash)
		if err != nil {
			return 0, nil, fmt.Errorf("block %d hash: %w", i, err)
		}
		prevHash, err := decodeHash(record.PrevHash)
		if err != nil {
			return 0, nil, fmt.Errorf("block %d prev_hash: %w", i, err)
		}

		var groups [2][][]byte
		for j, scripts := range [2][]string{record.Outputs, record.SpentPrevOutputs} {
			if len(scripts) > rangefilter.MaxProjectionScripts-scriptCount {
				return 0, nil, errors.New("projection exceeds script count limit")
			}
			scriptCount += len(scripts)
			groups[j] = make([][]byte, len(scripts))
			for k, encoded := range scripts {
				if len(encoded) > 2*(rangefilter.MaxProjectionBytes-scriptBytes) {
					return 0, nil, errors.New("projection exceeds script byte limit")
				}
				script, err := hex.DecodeString(encoded)
				if err != nil {
					return 0, nil, fmt.Errorf("block %d script %d: %w", i, k, err)
				}
				scriptBytes += len(script)
				groups[j][k] = script
			}
		}
		blocks[i] = rangefilter.Block{
			Height:           *record.Height,
			Hash:             hash,
			PrevHash:         prevHash,
			Outputs:          groups[0],
			SpentPrevOutputs: groups[1],
		}
	}
	return uint32(network), blocks, nil
}

func decodeHash(text string) ([32]byte, error) {
	if len(text) != chainhash.MaxHashStringSize {
		return [32]byte{}, errors.New("expected a 64-digit block hash in display order")
	}
	hash, err := chainhash.NewHashFromStr(text)
	if err != nil {
		return [32]byte{}, err
	}
	return *hash, nil
}

func readBounded(path string, limit int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s exceeds the %d-byte limit", path, limit)
	}
	return data, nil
}

// writeNew publishes only complete objects and preserves an existing
// destination when concurrent commands use the same output path.
func writeNew(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".fermion-range-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Link(file.Name(), path)
}
