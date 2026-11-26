// Command fermion builds and serves immutable stage-zero catalogs.
package main

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/checkpoint"
)

func build(net wire.BitcoinNet, r io.Reader, out, digest io.Writer) error {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 4096), 2*wire.MaxCFilterDataSize+128)
	var sources []checkpoint.Source
	for scan.Scan() {
		fields := strings.Fields(scan.Text())
		if len(fields) != 2 || len(fields[0]) != 64 || len(fields[1]) > 2*wire.MaxCFilterDataSize || len(sources) == checkpoint.MaxRecords {
			return errors.New("expected block display hash and basic filter within profile bounds")
		}
		block, err := chainhash.NewHashFromStr(fields[0])
		if err != nil {
			return err
		}
		basic, err := hex.DecodeString(fields[1])
		if err != nil {
			return err
		}
		sources = append(sources, checkpoint.Source{Block: *block, Basic: basic})
	}
	if err := scan.Err(); err != nil {
		return err
	}
	data, root, err := checkpoint.Build(net, sources)
	if err != nil {
		return err
	}
	if _, err := out.Write(data); err != nil {
		return err
	}
	_, err = fmt.Fprintln(digest, root)
	return err
}

func handler(root checkpoint.Root, data []byte) http.Handler {
	path := "/catalog/" + root.String()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	})
}

func run(args []string) error {
	const usage = "usage: fermion build NETWORK | serve NETWORK ROOT FILE LISTEN"
	if len(args) < 2 {
		return errors.New(usage)
	}
	var net wire.BitcoinNet
	switch args[1] {
	case "regtest":
		net = wire.TestNet
	case "simnet":
		net = wire.SimNet
	default:
		return fmt.Errorf("unsupported network %q", args[1])
	}
	switch {
	case args[0] == "build" && len(args) == 2:
		return build(net, os.Stdin, os.Stdout, os.Stderr)
	case args[0] == "serve" && len(args) == 5:
		root, err := checkpoint.ParseRoot(args[2])
		if err != nil {
			return err
		}
		f, err := os.Open(args[3])
		if err != nil {
			return err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, checkpoint.MaxSize+1))
		if err != nil {
			return err
		}
		if _, err := checkpoint.Open(net, root, data); err != nil {
			return err
		}
		server := http.Server{
			Addr: args[4],
			Handler: handler(root, data),
			ReadHeaderTimeout: 5 * time.Second,
			WriteTimeout: 10 * time.Second,
			IdleTimeout: 30 * time.Second,
			MaxHeaderBytes: 8192,
		}
		return server.ListenAndServe()
	default:
		return errors.New(usage)
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
