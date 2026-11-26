package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/roasbeef/fermion/archive"
)

func TestPrivateFramesOverLoopback(t *testing.T) {
	manifest, pin, original, present := prepare(t, demoDirectories)
	const reads = 9
	selectorSize, err := original.domain.Shape.SelectorSize()
	if err != nil {
		t.Fatal(err)
	}
	absent := fixtureScript(2*(demoDirectories/3) + 3)
	requestSize := frameHeader + selectorSize
	responseSize := frameHeader + int(original.domain.Shape.RowSize)
	for _, sample := range []struct {
		label  string
		script []byte
		events int
		err    error
	}{
		{"present", present, demoEventCount, nil},
		{"absent", absent, 0, nil},
		{"corrupt", present, 0, archive.ErrProof},
	} {
		t.Run(sample.label, func(t *testing.T) {
			client := original
			if sample.label == "corrupt" {
				round := bits.Len32(manifest.DirectoryCount) + 1
				client.peers[0] = flipAnswer(client.peers[0],
					round, archive.RowSize)
			}
			var seen [2]chan receivedFrame
			var addresses [2]string
			for i, peer := range client.peers {
				server, received := startReplica(t, peer,
					requestSize)
				seen[i], addresses[i] = received, server.URL
				client.peers[i] = sendLoopback(server,
					responseSize)
			}
			if addresses[0] == addresses[1] {
				t.Fatal("want separate loopback listeners")
			}
			events, found, err := restore(&client, manifest, pin,
				sample.script, demoPageRounds)
			if !errors.Is(err, sample.err) ||
				found != (sample.events > 0) ||
				len(events) != sample.events {

				t.Fatalf("found %v, %d events, err %v",
					found, len(events), err)
			}
			checkBudget(t, client.budget, reads, 704, 36)
			if len(seen[0]) != reads || len(seen[1]) != reads {
				t.Fatalf("observed %d and %d requests",
					len(seen[0]), len(seen[1]))
			}
			for range reads {
				a, b := <-seen[0], <-seen[1]
				for _, frame := range []receivedFrame{a, b} {
					if !frame.fixedShape(requestSize,
						responseSize) {

						t.Fatal("wrong transport shape")
					}
				}
				tokenA, shareA, errA := decodeFrame(
					a.body, client.domain, selectorSize,
				)
				tokenB, shareB, errB := decodeFrame(
					b.body, client.domain, selectorSize,
				)
				if errA != nil || errB != nil {
					t.Fatalf("frames: %v %v", errA, errB)
				}
				if tokenA == tokenB {
					t.Fatal("reused token across replicas")
				}
				var ones int
				for i := range shareA {
					joined := shareA[i] ^ shareB[i]
					ones += bits.OnesCount8(joined)
				}
				if ones != 1 {
					t.Fatalf("selector has %d ones", ones)
				}
			}
		})
	}
}

type receivedFrame struct {
	uri       string
	method    string
	body      []byte
	replySize int
}

func (f receivedFrame) fixedShape(requestSize, responseSize int) bool {
	return f.uri == "/pir" && f.method == http.MethodPost &&
		len(f.body) == requestSize && f.replySize == responseSize
}

func startReplica(t *testing.T, peer handler, maxRequest int) (
	*httptest.Server, chan receivedFrame) {

	t.Helper()
	seen := make(chan receivedFrame, 32)
	handle := func(w http.ResponseWriter, req *http.Request) {
		reader := io.LimitReader(req.Body, int64(maxRequest)+1)
		body, err := io.ReadAll(reader)
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		answer, err := peer(body)
		if err != nil {
			http.Error(w, "request rejected", http.StatusBadRequest)
			return
		}
		seen <- receivedFrame{
			uri: req.URL.RequestURI(), method: req.Method,
			body: body, replySize: len(answer),
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(answer)
	}
	server := httptest.NewServer(http.HandlerFunc(handle))
	t.Cleanup(server.Close)
	return server, seen
}

func sendLoopback(server *httptest.Server, maxReply int) handler {
	client := server.Client()
	client.Timeout = 5 * time.Second
	url := server.URL + "/pir"
	return func(packet []byte) ([]byte, error) {
		response, err := client.Post(url, "application/octet-stream",
			bytes.NewReader(packet))
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("loopback status %d",
				response.StatusCode)
		}
		reader := io.LimitReader(response.Body, int64(maxReply)+1)
		return io.ReadAll(reader)
	}
}
