package main

import "testing"

func TestTransferBudget(t *testing.T) {
	basicBytes, got := simulate()
	if basicBytes != 5583629 {
		t.Fatalf("basic bytes = %d, want 5583629", basicBytes)
	}
	want := [...]result{
		{survivors: 3, stagedBytes: 2483252},
		{survivors: 136, stagedBytes: 2934023},
		{survivors: 511, stagedBytes: 4193366},
		{survivors: 951, stagedBytes: 5670446},
		{survivors: 259, stagedBytes: 3347402},
	}
	if got != want {
		t.Fatalf("scenario results = %+v, want %+v", got, want)
	}
	if catalogBytes != 98316 {
		t.Fatalf("catalog bytes = %d, want 98316", catalogBytes)
	}
}

func TestRiceBytesRetainsZeroDeltas(t *testing.T) {
	values := []uint32{0, 0, 4095, 4096}
	if got := riceBytes(values, coarseRice, deferredBits); got != 4 {
		t.Fatalf("coarse payload = %d bytes, want 4", got)
	}
	if got := riceBytes(values, basicRice, 0); got != 10 {
		t.Fatalf("basic payload = %d bytes, want 10", got)
	}
}
