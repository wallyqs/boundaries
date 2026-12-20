package driverir

import "fmt"

// RecheckSDK is available only to the harness during private replay of
// an installed plan. The project manifest must name the exact transition.
// Never promote a proposal from this function. All callers must rederive
// the rules and run full acceptance before publication.
func (r Requirement) RecheckSDK(pin string, previous Contract, x Installation, id, from, to string) (Installation, error) {
	if !sha.MatchString(from) || !sha.MatchString(to) || id != r.Key() || from != previous.Grant.SDK || to != r.Contract.Grant.SDK || from == to {
		return Installation{}, fmt.Errorf("unapproved driver SDK transition")
	}
	// Reconstruct the old evidence and run the ordinary grant, plan and
	// port checks with the original SDK. A crossed method or changed site
	// fails here even if somebody copied a valid migration entry.
	old := r
	old.Contract.Grant.SDK = from
	next, err := old.Recheck(pin, previous, x)
	if err != nil {
		return Installation{}, err
	}
	next.Plan.Basis = Hash(r.Contract)
	next.Evidence = r.Basis(pin)
	if _, err := r.Compile(pin, next); err != nil {
		return Installation{}, err
	}
	return next, nil
}
