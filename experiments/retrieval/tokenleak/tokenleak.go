// Package tokenleak measures what the cheap alternatives to private
// retrieval disclose when the index is public.
//
// Searchable symmetric encryption protects a data owner's index from the
// server that stores it. Its search token is a deterministic function of the
// keyword, and the server learns which token repeats and which records it
// matches. A Bitcoin history archive inverts the setting: every script in
// the index is public and the querier is not the owner. Whoever can evaluate
// the token function on the public scripts, which includes the server in
// every keyed or oblivious-PRF variant, recovers each queried script that
// has history. A token for an unused script matches nothing today and
// identifies the script as soon as it first appears on chain.
//
// Truncating the token to a bucket prefix restores k-anonymity for one
// query. A wallet sends one prefix per script, and that set is a
// fingerprint. An observer who knows that a few scripts belong together,
// for example from common-input ownership, tests whether all of them fall
// in the queried buckets.
//
// The functions here quantify both effects for the retrieval experiment.
package tokenleak

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"math"
)

// Token is a deterministic search token.
type Token [16]byte

// TokenFor derives the token for a script. The key is known to the server:
// it either chose it, as in an oblivious-PRF lookup, or the function is
// public.
func TokenFor(key, script []byte) Token {
	mac := hmac.New(sha256.New, key)
	mac.Write(script)

	return Token(mac.Sum(nil))
}

// Bucket returns the leading bits of a token, the value a k-anonymous
// range query reveals. Bits must be in [0, 32].
func Bucket(token Token, bits int) uint32 {
	if bits <= 0 {
		return 0
	}

	return binary.BigEndian.Uint32(token[:4]) >> (32 - min(bits, 32))
}

// Dictionary is the server's table from token to public script.
type Dictionary map[Token][]byte

// NewDictionary evaluates the token function on every public script.
func NewDictionary(key []byte, scripts [][]byte) Dictionary {
	d := make(Dictionary, len(scripts))
	for _, script := range scripts {
		d[TokenFor(key, script)] = script
	}

	return d
}

// Extend adds scripts that became public after the queries were observed.
func (d Dictionary) Extend(key []byte, scripts [][]byte) {
	for _, script := range scripts {
		d[TokenFor(key, script)] = script
	}
}

// Recover returns how many observed tokens the dictionary inverts.
func (d Dictionary) Recover(observed []Token) int {
	recovered := 0
	for _, token := range observed {
		if _, ok := d[token]; ok {
			recovered++
		}
	}

	return recovered
}

// Fingerprint is the set of buckets one wallet restore queried.
type Fingerprint map[uint32]struct{}

// NewFingerprint collects the buckets of a wallet's scripts.
func NewFingerprint(key []byte, scripts [][]byte, bits int) Fingerprint {
	f := make(Fingerprint, len(scripts))
	for _, script := range scripts {
		f[Bucket(TokenFor(key, script), bits)] = struct{}{}
	}

	return f
}

// Covers reports whether every script of a known cluster falls in a
// queried bucket.
func (f Fingerprint) Covers(key []byte, cluster [][]byte, bits int) bool {
	for _, script := range cluster {
		bucket := Bucket(TokenFor(key, script), bits)
		if _, ok := f[bucket]; !ok {
			return false
		}
	}

	return true
}

// ExpectedFalseClusters returns the expected number of unrelated clusters
// whose scripts all land in the queried buckets by chance. A value far
// below one means a full match identifies the wallet.
func ExpectedFalseClusters(clusters float64, clusterSize, queried,
	bits int) float64 {

	hit := float64(queried) / math.Pow(2, float64(bits))

	return clusters * math.Pow(math.Min(hit, 1), float64(clusterSize))
}
