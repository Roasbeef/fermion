package filterproof

// Phase names a part of the work, so that its cost can be counted.
type Phase string

// These are the phases in the order in which they can end.
const (
	PhaseParse    Phase = "parse"
	PhaseTxids    Phase = "txids"
	PhaseMerkle   Phase = "merkle"
	PhaseElements Phase = "elements"
	PhaseGroup    Phase = "group"
	PhaseSipHash  Phase = "siphash"
	PhaseOrder    Phase = "order"
	PhaseFilter   Phase = "filter"
)

// PhaseEnd, if it is set, is called when a phase ends. A guest sets it once,
// before any work, to read its cycle counter. It must not be set while
// other goroutines use the package.
var PhaseEnd func(Phase)

func ended(p Phase) {
	if PhaseEnd != nil {
		PhaseEnd(p)
	}
}
