//go:build integration

package integration_test

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/btcsuite/btcd/address/v2"
	"github.com/btcsuite/btcd/chaincfg/v2"
	"github.com/btcsuite/btcd/rpcclient"
)

// startNode runs the supplied btcd on loopback with a fresh simnet chain.
func startNode(t *testing.T, extraArgs ...string) (*rpcclient.Client, string) {
	t.Helper()
	binary := os.Getenv("BTCD_BINARY")
	if binary == "" {
		t.Fatal("set BTCD_BINARY to a btcd with experimental stage support")
	}
	binary, err := exec.LookPath(binary)
	if err != nil {
		t.Fatalf("locate btcd: %v", err)
	}

	miningAddress, err := address.NewAddressPubKeyHash(
		make([]byte, 20), &chaincfg.SimNetParams,
	)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	configPath := filepath.Join(dir, "btcd.conf")
	if err := os.WriteFile(configPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(dir, "btcd.output"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })

	p2pPort := reservePort(t)
	rpcPort := reservePort(t)
	p2pAddress := p2pPort.Addr().String()
	rpcAddress := rpcPort.Addr().String()
	const (
		rpcUser = "simnet"
		rpcPass = "simnet-test"
	)
	args := []string{
		"--simnet", "--experimentalprogressivecfilters", "--notls",
		"--configfile=" + configPath,
		"--datadir=" + filepath.Join(dir, "data"),
		"--logdir=" + filepath.Join(dir, "logs"),
		"--listen=" + p2pAddress,
		"--rpclisten=" + rpcAddress,
		"--rpcuser=" + rpcUser,
		"--rpcpass=" + rpcPass,
		"--miningaddr=" + miningAddress.String(),
	}
	args = append(args, extraArgs...)
	cmd := exec.Command(binary, args...)
	cmd.Stdout, cmd.Stderr = log, log

	// Hold both addresses until the subprocess is ready to bind them.
	_ = p2pPort.Close()
	_ = rpcPort.Close()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start simnet node: %v", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})

	client, err := rpcclient.New(&rpcclient.ConnConfig{
		Host:         rpcAddress,
		User:         rpcUser,
		Pass:         rpcPass,
		HTTPPostMode: true,
		DisableTLS:   true,
	}, nil)
	if err != nil {
		t.Fatalf("create simnet RPC client: %v", err)
	}
	t.Cleanup(client.Shutdown)

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		if _, err := client.GetBlockCount(); err == nil {
			return client, p2pAddress
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			output, _ := os.ReadFile(log.Name())
			t.Fatalf("simnet RPC did not become ready\n%s", output)
		case err := <-exited:
			// Preserve the result for cleanup to join.
			exited <- err
			output, _ := os.ReadFile(log.Name())
			t.Fatalf("simnet node exited: %v\n%s", err, output)
		}
	}
}

func reservePort(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}
