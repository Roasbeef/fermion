package walletrestore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Open uses a dedicated local POSIX journal path. The base checkpoint is
// checked against a previously created journal on restart. The containing
// directory must exist and support atomic rename and directory sync.
func Open(path string, base Stamp) (*Wallet, error) {
	if path == "" || base.Hash == [32]byte{} {
		return nil, ErrChain
	}
	data, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Wallet{path: path, state: journal{Base: base}}, nil
	}
	if err != nil {
		return nil, err
	}
	defer data.Close()

	decoder := json.NewDecoder(data)
	var state journal
	if err := decoder.Decode(&state); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("trailing wallet journal data")
	}
	if state.Base != base {
		return nil, ErrChain
	}
	return &Wallet{path: path, state: state}, nil
}

func replace(path string, state journal) (bool, error) {
	dir := filepath.Dir(path)
	directory, err := os.Open(dir)
	if err != nil {
		return false, err
	}
	defer directory.Close()

	file, err := os.CreateTemp(dir, ".wallet-restore-")
	if err != nil {
		return false, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := json.NewEncoder(file).Encode(state); err != nil {
		return false, err
	}
	if err := file.Sync(); err != nil {
		return false, err
	}
	if err := file.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return false, err
	}
	return true, directory.Sync()
}
