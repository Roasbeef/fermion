// Package discovery selects an authenticated archive snapshot and a pair of
// replicas for the two-server XOR profile. Fetching metadata, resolving
// endpoint identities and validating the active chain belong to the caller.
package discovery

import (
	"slices"
	"time"

	"github.com/roasbeef/fermion/archive"
	"github.com/roasbeef/fermion/pir"
	"github.com/roasbeef/fermion/pir/xor"
)

const (
	// Version identifies the discovery metadata contract.
	Version = 1

	// XORRowsWithProofs identifies the supported PIR suite and record encoding.
	XORRowsWithProofs Suite = 1

	// MaxAdvertisements bounds inputs to a single selection.
	MaxAdvertisements = 32

	maxIdentityLength = 128
	maxControlDomains = 8
)

// Suite identifies a PIR algorithm and record encoding.
type Suite uint8

// Endpoint is a canonical, transport-authenticated endpoint identity
// assigned by wallet configuration. Aliases must resolve to one identity.
type Endpoint string

// Authority identifies an independently assessed operator or control domain.
type Authority string

// Control identifies the parties that can observe a replica's share. Domains
// use a common namespace with Operator so overlap cannot hide across fields.
type Control struct {
	Operator Authority
	Domains  []Authority
}

// Advertisement is untrusted metadata. RetainUntil promises availability
// up to that time, exclusive. It does not authenticate the archive.
type Advertisement struct {
	Version     uint8
	Suite       Suite
	Manifest    archive.Manifest
	Domain      xor.Domain
	RetainUntil time.Time
}

// Observation binds metadata to the authenticated endpoint that delivered
// it. ObservedAt is assigned by the wallet after retrieving the metadata.
type Observation struct {
	Endpoint   Endpoint
	ObservedAt time.Time
	Advert     Advertisement
}

// View contains the wallet's current chain and operator assessments.
// ActiveRoots maps exact scopes on the current chain to manifest roots
// obtained independently under the Pinned Manifest policy. An absent scope
// is ineligible, including a scope removed by a reorg. Controls contains
// only endpoints with assessed share visibility.
type View struct {
	Now         time.Time
	ActiveRoots map[archive.Scope]archive.Hash
	Controls    map[Endpoint]Control
	MaxAge      time.Duration
}

// Request states the exact coverage and profile needed for a new session.
// FinishBy is an exclusive upper bound on the session's last use.
type Request struct {
	Scope    archive.Scope
	Suite    Suite
	FinishBy time.Time
}

// Lease authorizes one snapshot and pair until its expiration or
// invalidation. Its zero value authorizes no use.
type Lease struct {
	manifest   archive.Manifest
	domain     xor.Domain
	endpoints  [2]Endpoint
	controls   [2]Control
	admittedAt time.Time
	oldest     time.Time
	expiration time.Time
}

// Manifest returns the authenticated manifest.
func (l Lease) Manifest() archive.Manifest { return l.manifest }

// Domain binds every query and answer to the admitted snapshot and table.
func (l Lease) Domain() xor.Domain { return l.domain }

// Endpoints returns the two distinct recipients, in share order.
func (l Lease) Endpoints() [2]Endpoint { return l.endpoints }

// Valid rechecks the branch, manifest root and replica policy before a
// query or result is used. The wallet must still verify returned row proofs.
func (l Lease) Valid(view View) bool {
	root, ok := view.ActiveRoots[l.manifest.Scope]
	return ok && view.MaxAge > 0 && !view.Now.Before(l.admittedAt) &&
		view.Now.Before(l.expiration) && view.Now.Before(l.oldest.Add(view.MaxAge)) &&
		root == l.domain.SnapshotID &&
		l.controls[0].matches(view.Controls[l.endpoints[0]]) &&
		l.controls[1].matches(view.Controls[l.endpoints[1]])
}

// Decision provides separate instructions for new work and a read already in
// flight. Its zero value requests scanning and discards any current lease.
type Decision struct {
	next        Lease
	keepCurrent bool
}

// New returns the next lease, if admitted, or an invalid zero lease.
func (d Decision) New() Lease { return d.next }

// KeepCurrent reports whether an in-flight lease can finish.
func (d Decision) KeepCurrent() bool { return d.keepCurrent }

// Scan reports whether the requested interval needs wallet scanning.
func (d Decision) Scan() bool { return d.next.endpoints[0] == "" }

// Select admits only a pair agreeing with the independently pinned snapshot
// and the request's profile. New always targets the requested scope. A
// prior lease may finish separately while its branch and lease remain valid.
func Select(request Request, view View, observed []Observation,
	current Lease) Decision {

	decision := Decision{keepCurrent: current.Valid(view)}
	root, pinned := view.ActiveRoots[request.Scope]
	if !pinned || request.Suite != XORRowsWithProofs || view.Now.IsZero() ||
		!view.Now.Before(request.FinishBy) || view.MaxAge <= 0 ||
		len(observed) > MaxAdvertisements {

		return decision
	}

	candidates := make([]Lease, 0, len(observed))
	seen := make(map[Endpoint]int, len(observed))
	for _, observation := range observed {
		if observation.Advert.Manifest.Scope != request.Scope ||
			!validIdentity(observation.Endpoint) {

			continue
		}
		endpoint := observation.Endpoint
		seen[endpoint]++
		candidate, ok := admit(request, view, observation, root)
		if ok {
			candidates = append(candidates, candidate)
		}
	}

	for i, first := range candidates {
		left := first.endpoints[0]
		if seen[left] != 1 {
			continue
		}
		for _, second := range candidates[i+1:] {
			right := second.endpoints[0]
			if seen[right] != 1 ||
				!independent(view.Controls[left], view.Controls[right]) {

				continue
			}
			first.endpoints[1] = right
			for index, endpoint := range first.endpoints {
				control := view.Controls[endpoint]
				control.Domains = slices.Clone(control.Domains)
				first.controls[index] = control
			}
			if second.oldest.Before(first.oldest) {
				first.oldest = second.oldest
			}
			decision.next = first
			return decision
		}
	}
	return decision
}

func admit(request Request, view View, observation Observation,
	root archive.Hash) (Lease, bool) {

	advert := observation.Advert
	if advert.Version != Version || advert.Suite != request.Suite ||
		observation.ObservedAt.IsZero() || observation.ObservedAt.After(view.Now) ||
		archive.VerifyManifest(advert.Manifest, root) != nil {

		return Lease{}, false
	}

	expected, err := pir.XORProofRows(advert.Manifest)
	if err != nil || advert.Domain != expected {
		return Lease{}, false
	}

	expiration := observation.ObservedAt.Add(view.MaxAge)
	if advert.RetainUntil.Before(expiration) {
		expiration = advert.RetainUntil
	}
	if expiration.Before(request.FinishBy) {
		return Lease{}, false
	}

	return Lease{
		manifest:   advert.Manifest,
		domain:     expected,
		endpoints:  [2]Endpoint{observation.Endpoint},
		admittedAt: view.Now,
		oldest:     observation.ObservedAt,
		expiration: request.FinishBy,
	}, true
}

func (control Control) matches(current Control) bool {
	return control.Operator == current.Operator &&
		slices.Equal(control.Domains, current.Domains)
}

func independent(left, right Control) bool {
	if !validControl(left) || !validControl(right) {
		return false
	}
	if left.Operator == right.Operator || contains(right.Domains, left.Operator) ||
		contains(left.Domains, right.Operator) {

		return false
	}
	for _, domain := range left.Domains {
		if contains(right.Domains, domain) {
			return false
		}
	}
	return true
}

func validControl(control Control) bool {
	if !validIdentity(control.Operator) || len(control.Domains) > maxControlDomains {
		return false
	}
	for _, domain := range control.Domains {
		if !validIdentity(domain) {
			return false
		}
	}
	return true
}

func validIdentity[T ~string](id T) bool {
	if len(id) == 0 || len(id) > maxIdentityLength {
		return false
	}
	for _, b := range []byte(id) {
		if b <= ' ' || b >= 127 {
			return false
		}
	}
	return true
}

func contains(domains []Authority, authority Authority) bool {
	for _, domain := range domains {
		if domain == authority {
			return true
		}
	}
	return false
}
