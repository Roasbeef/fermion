package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
)

const (
	// firstHeight and lastHeight bound the pinned window: difficulty
	// epoch 484, 2,016 consecutive mainnet blocks.
	firstHeight = 975_744
	lastHeight  = 977_759

	// windowBlocks is the number of blocks in the window.
	windowBlocks = lastHeight - firstHeight + 1

	// pinnedLastHash authenticates the window. Every earlier block hash
	// follows from it through the header chain. Two independent block
	// explorers reported this hash for height 977,759 on 2026-11-27.
	pinnedLastHash = "000000000000000000014c898e899640328b6cfc5df246cda6" +
		"90e84cedb3ddbf"

	// headerFileStart is the first height of the bulk header file that
	// covers the window.
	headerFileStart = 900_000

	// filterFileBlocks is the number of filters per bulk filter file.
	filterFileBlocks = 2_000

	// maxBody bounds any single download.
	maxBody = 64 << 20
)

// flavors are the output-type-restricted filter sets the source serves
// beside the basic filter.
var flavors = []string{"segwit", "p2wpkh", "p2wsh", "p2tr"}

var errSource = errors.New("unexpected response from the data source")

var client = &http.Client{Timeout: 5 * time.Minute}

// get downloads a URL into memory with a few retries.
func get(url string) ([]byte, error) {
	var last error
	for attempt := range 5 {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*attempt) * time.Second)
		}
		resp, err := client.Get(url)
		if err != nil {
			last = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		resp.Body.Close()
		if err != nil {
			last = err
			continue
		}
		if resp.StatusCode != http.StatusOK || len(body) > maxBody {
			last = fmt.Errorf("%w: %s returned %d with %d bytes",
				errSource, url, resp.StatusCode, len(body))
			continue
		}

		return body, nil
	}

	return nil, last
}

// save writes a file atomically.
func save(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}

// windowHashes downloads the bulk header file, checks that the window's
// headers link to the pinned hash and returns one hash per height.
func windowHashes(source, dir string) ([]chainhash.Hash, error) {
	path := filepath.Join(dir, "headers.bin")
	raw, err := os.ReadFile(path)
	if err != nil {
		url := fmt.Sprintf("%s/headers/%d", source, headerFileStart)
		if raw, err = get(url); err != nil {
			return nil, err
		}
		if err := save(path, raw); err != nil {
			return nil, err
		}
	}

	const headerSize = wire.MaxBlockHeaderPayload
	need := (lastHeight - headerFileStart + 1) * headerSize
	if len(raw) < need {
		return nil, fmt.Errorf("%w: header file is %d bytes",
			errSource, len(raw))
	}

	hashes := make([]chainhash.Hash, windowBlocks)
	var previous chainhash.Hash
	for i := range hashes {
		at := (firstHeight - headerFileStart + i) * headerSize
		var header wire.BlockHeader
		if err := header.Deserialize(
			bytes.NewReader(raw[at : at+headerSize]),
		); err != nil {
			return nil, err
		}
		if i > 0 && header.PrevBlock != previous {
			return nil, fmt.Errorf("%w: header %d does not link",
				errSource, firstHeight+i)
		}
		hashes[i] = header.BlockHash()
		previous = hashes[i]
	}
	if previous.String() != pinnedLastHash {
		return nil, fmt.Errorf("%w: window ends at %s", errSource, previous)
	}

	return hashes, nil
}

// blockPath and spentPath name the raw files for one height.
func blockPath(dir string, height int) string {
	return filepath.Join(dir, "blocks", fmt.Sprintf("%d.bin", height))
}

func spentPath(dir string, height int) string {
	return filepath.Join(dir, "spent", fmt.Sprintf("%d.json", height))
}

// filterPath names a bulk filter file of the given flavor.
func filterPath(dir, flavor string, start int) string {
	return filepath.Join(dir, "filters",
		fmt.Sprintf("%s-%d.bin", flavor, start))
}

// fetch downloads every raw input into dir. Files that already exist are
// kept, so an interrupted run resumes.
func fetch(source, dir string, workers int) error {
	for _, sub := range []string{"blocks", "spent", "filters"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return err
		}
	}
	hashes, err := windowHashes(source, dir)
	if err != nil {
		return err
	}

	type job struct{ url, path string }
	var jobs []job
	for i, hash := range hashes {
		height := firstHeight + i
		jobs = append(jobs,
			job{
				fmt.Sprintf("%s/block/%s", source, hash),
				blockPath(dir, height),
			},
			job{
				fmt.Sprintf("%s/block/%s/spenttxouts", source, hash),
				spentPath(dir, height),
			},
		)
	}
	for start := firstHeight / filterFileBlocks * filterFileBlocks; start <= lastHeight; start += filterFileBlocks {
		jobs = append(jobs, job{
			fmt.Sprintf("%s/filters/%d", source, start),
			filterPath(dir, "basic", start),
		})
		for _, flavor := range flavors {
			jobs = append(jobs, job{
				fmt.Sprintf("%s/filters/type/%s/%d", source, flavor, start),
				filterPath(dir, flavor, start),
			})
		}
	}

	queue := make(chan job)
	failures := make(chan error, len(jobs))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for j := range queue {
				if _, err := os.Stat(j.path); err == nil {
					continue
				}
				body, err := get(j.url)
				if err == nil {
					err = save(j.path, body)
				}
				if err != nil {
					failures <- err
				}
			}
		})
	}
	for _, j := range jobs {
		queue <- j
	}
	close(queue)
	wg.Wait()
	close(failures)

	return <-failures
}
