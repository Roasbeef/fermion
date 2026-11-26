package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/btcsuite/btcd/wire/v2"
	"github.com/roasbeef/fermion/checkpoint"
)

func TestBuildAndServe(t *testing.T) {
	var raw, digest bytes.Buffer
	const block = "1f1e1d1c1b1a191817161514131211100f0e0d0c0b0a09080706050403020100"
	if err := build(wire.TestNet, strings.NewReader(block+" 030000012345000000\n"), &raw, &digest); err != nil {
		t.Fatal(err)
	}
	root, err := checkpoint.ParseRoot(strings.TrimSpace(digest.String()))
	if err != nil {
		t.Fatal(err)
	}
	h := handler(root, raw.Bytes())
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/catalog/"+root.String(), nil))
		switch method {
		case http.MethodGet:
			if rec.Code != http.StatusOK || !bytes.Equal(raw.Bytes(), rec.Body.Bytes()) {
				t.Fatal("catalog GET changed bytes")
			}
		case http.MethodHead:
			if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
				t.Fatal("invalid HEAD response")
			}
		case http.MethodPost:
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatal("unexpected POST response")
			}
		}
	}
}
