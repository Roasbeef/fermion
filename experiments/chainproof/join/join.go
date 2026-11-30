// Package join is the statement that combines two adjacent header proofs
// into one. Each epoch can be proved on its own, in parallel, from a
// starting state computed natively. Joins then combine the receipts in a
// tree, and the root covers the whole chain.
//
// A child is a step receipt or an earlier join's receipt. Its journal's tag
// says which, and the tag picks the image its receipt has to verify
// against. The statement trusts the proof system and the two images a
// verifier pins. It is a measurement artifact and has had no outside review.
package join

import "github.com/roasbeef/fermion/chainproof"

const (
	// Tag opens a join journal. It differs from the step journal's tag.
	Tag = "BTCJOIN1"

	// FixedSize is the size of a join journal before its ending state.
	FixedSize = len(Tag) + 3*32

	// MaxSize is the size of the largest join journal. No step journal is
	// larger.
	MaxSize = FixedSize + chainproof.StateFixedSize + 32*32
)

// Images names the two guests a tree is made of. A guest cannot hold its
// own ID, so both are inputs, and a verifier pins both.
type Images struct {
	Step [32]byte
	Join [32]byte
}

// Journal is what a join commits. It claims that valid headers lead from
// the state with digest Start to End, through receipts made only by the two
// guests Images names. The claim holds only if Images.Join is the ID the
// join's receipt verifies against.
type Journal struct {
	Images Images
	Start  [32]byte
	End    chainproof.State
}

// Encode returns the canonical encoding.
func (j *Journal) Encode() []byte {
	out := make([]byte, 0, MaxSize)
	out = append(out, Tag...)
	out = append(out, j.Images.Step[:]...)
	out = append(out, j.Images.Join[:]...)
	out = append(out, j.Start[:]...)
	return j.End.Encode(out)
}

// Decode parses a join journal and accepts only canonical encodings. It
// does not check the images or the start.
func Decode(data []byte) (Journal, bool) {
	var j Journal
	if len(data) < FixedSize || string(data[:len(Tag)]) != Tag {
		return j, false
	}
	at := len(Tag)
	j.Images.Step = [32]byte(data[at : at+32])
	j.Images.Join = [32]byte(data[at+32 : at+64])
	j.Start = [32]byte(data[at+64 : at+96])
	var ok bool
	j.End, ok = chainproof.DecodeState(data[FixedSize:])
	return j, ok
}

// Verify returns the ending state of a root journal whose receipt the
// caller has verified against images.Join. The caller pins both images and
// the start.
func Verify(journal []byte, images Images, start [32]byte) (chainproof.State, bool) {
	j, ok := Decode(journal)
	if !ok || j.Images != images || j.Start != start {
		return chainproof.State{}, false
	}
	return j.End, true
}

// Check joins two adjacent journals. It returns the joined journal and the
// image each child's receipt has to verify against. The caller has to
// verify a receipt for left against verify[0] and one for right against
// verify[1] before it commits the result.
func Check(images Images, left, right []byte) (journal []byte, verify [2][32]byte, ok bool) {
	l, leftImage, ok := child(images, left)
	if !ok {
		return nil, verify, false
	}
	r, rightImage, ok := child(images, right)
	if !ok {
		return nil, verify, false
	}
	// The right child starts exactly where the left one ends. The digest
	// covers the whole state, including the header commitment, so the two
	// agree on everything the next header's rules depend on.
	if l.End.Digest() != r.Start {
		return nil, verify, false
	}
	joined := Journal{Images: images, Start: l.Start, End: r.End}
	return joined.Encode(), [2][32]byte{leftImage, rightImage}, true
}

// child decodes either kind of journal. It requires the journal to name the
// tree's images and returns the image its receipt has to verify against.
func child(images Images, data []byte) (Journal, [32]byte, bool) {
	if j, ok := Decode(data); ok {
		return j, images.Join, j.Images == images
	}
	s, ok := chainproof.DecodeStepJournal(data)
	return Journal{Images: images, Start: s.Start, End: s.End},
		images.Step, ok && s.Image == images.Step
}
