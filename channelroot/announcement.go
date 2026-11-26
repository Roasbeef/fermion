// Package channelroot builds a reference registry of open P2WSH channels
// from a pinned set of BOLT 7 announcements and authenticated funding data.
package channelroot

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"github.com/btcsuite/btcd/chainhash/v2"
	"github.com/btcsuite/btcd/txscript/v2"
)

const (
	announcementType = 256
	signatureSize    = 64
	keySize          = 33
	payloadOffset    = 2 + 4*signatureSize

	// AnnouncementSize includes the type and an empty features field.
	AnnouncementSize = payloadOffset + 2 + 32 + 8 + 4*keySize
	minConfirmations = 6
)

type announcement struct {
	digest [32]byte
	scid   uint64
	keys   [4][keySize]byte
}

func parseAnnouncement(raw []byte, scope Scope) (announcement, error) {
	var ann announcement
	if len(raw) != AnnouncementSize || binary.BigEndian.Uint16(raw) != announcementType {
		return ann, fmt.Errorf("%w: message shape", ErrAnnouncement)
	}
	payload := raw[payloadOffset:]
	if binary.BigEndian.Uint16(payload) != 0 || !bytes.Equal(payload[2:34], scope.Genesis[:]) {
		return ann, fmt.Errorf("%w: features or chain", ErrAnnouncement)
	}
	ann.scid = binary.BigEndian.Uint64(payload[34:42])
	height, _, _ := position(ann.scid)
	if height == 0 || uint64(height)+minConfirmations > scope.NextHeight {
		return announcement{}, fmt.Errorf("%w: funding height or confirmations", ErrAnnouncement)
	}
	for i := range ann.keys {
		start := 42 + i*keySize
		copy(ann.keys[i][:], payload[start:start+keySize])
	}
	if bytes.Compare(ann.keys[0][:], ann.keys[1][:]) >= 0 || ann.keys[2] == ann.keys[3] {
		return announcement{}, fmt.Errorf("%w: unordered nodes or duplicate funding keys", ErrAnnouncement)
	}
	ann.digest = chainhash.DoubleHashH(payload)
	for i, key := range ann.keys {
		pub, err := btcec.ParsePubKey(key[:])
		if err != nil || !bytes.Equal(pub.SerializeCompressed(), key[:]) {
			return announcement{}, fmt.Errorf("%w: public key %d", ErrAnnouncement, i)
		}
		start := 2 + i*signatureSize
		var r, s btcec.ModNScalar
		if r.SetByteSlice(raw[start:start+signatureSize/2]) ||
			s.SetByteSlice(raw[start+signatureSize/2:start+signatureSize]) ||
			r.IsZero() || s.IsZero() || s.IsOverHalfOrder() ||
			!ecdsa.NewSignature(&r, &s).Verify(ann.digest[:], pub) {

			return announcement{}, fmt.Errorf("%w: signature %d", ErrAnnouncement, i)
		}
	}
	return ann, nil
}

func position(scid uint64) (height, txIndex, outputIndex uint32) {
	return uint32(scid >> 40), uint32(scid >> 16 & 0xffffff), uint32(scid & 0xffff)
}

func (a announcement) fundingScript() [34]byte {
	left, right := a.keys[2], a.keys[3]
	if bytes.Compare(left[:], right[:]) > 0 {
		left, right = right, left
	}
	var witness [71]byte
	witness[0] = txscript.OP_2
	witness[1] = txscript.OP_DATA_33
	copy(witness[2:35], left[:])
	witness[35] = txscript.OP_DATA_33
	copy(witness[36:69], right[:])
	witness[69] = txscript.OP_2
	witness[70] = txscript.OP_CHECKMULTISIG
	digest := sha256.Sum256(witness[:])
	var script [34]byte
	script[0] = txscript.OP_0
	script[1] = txscript.OP_DATA_32
	copy(script[2:], digest[:])
	return script
}
