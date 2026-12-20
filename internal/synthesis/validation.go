package synthesis

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
)

// PreservesValidation proves that an action proposal retains the exact
// guard-only binding. This lets the worker keep testing the older, safe
// rejection while an independent task is preparing the rest of the action.
func (r *Route) PreservesValidation(old *Route) bool {
	if old == nil || old.Runtime == nil || !old.Runtime.ValidationOnly || r == nil || !r.Projected() || r.Runtime.ValidationOnly || r.Profile == "" || len(r.Missing) > 0 ||
		r.ID != old.ID || r.Action != old.Action || r.Location != old.Location || old.Declaration == nil || !reflect.DeepEqual(r.Declaration, old.Declaration) ||
		len(old.Decisions) != 1 || old.Decisions[0].Role != "guard" || len(r.Decisions) < 1 || !reflect.DeepEqual(r.Decisions[0], old.Decisions[0]) {
		return false
	}
	var before, after map[string]any
	if json.Unmarshal(old.Registration, &before) != nil || json.Unmarshal(r.Registration, &after) != nil || before["guard"] == nil {
		return false
	}
	// The new executable can additionally bind global connection options.
	// Local argument names, types, defaults and guard bindings cannot change.
	if _, exists := before["globals"]; !exists {
		delete(after, "globals")
	}
	if !reflect.DeepEqual(before, after) {
		return false
	}
	for key, kind := range old.Inputs {
		if r.Inputs[key] != kind {
			return false
		}
	}
	for _, site := range old.Runtime.Evidence {
		if !slices.Contains(r.Runtime.Evidence, site) {
			return false
		}
	}
	for _, id := range old.Scenarios {
		if !slices.Contains(r.Scenarios, id) {
			return false
		}
	}
	return true
}

// A successful help invocation or another rejection cannot turn a
// validation-only binding into a verified action. Keep the original
// independent comparisons as well as successful observations on both
// sides of the development split.
func (s Suite) checkGuardedAction(r Route, checks map[string]string) error {
	if !r.Projected() || len(r.Decisions) == 0 || r.Decisions[0].Role != "guard" {
		return nil
	}
	for _, id := range []string{"reject", "reject-variant", "help", "invalid-flag"} {
		if checks[id] != "held-out" {
			return fmt.Errorf("%s needs the original held-out guard check %s", r.ID, id)
		}
	}
	passed := map[string]bool{}
	for _, c := range s.Cases {
		if c.Operation != r.ID || c.ID == "help" || c.ID == "invalid-flag" {
			continue
		}
		var a, b struct {
			Exit  *int `json:"exit_status"`
			Ready bool `json:"ready"`
		}
		valid := json.Unmarshal(c.Oracle, &a) == nil && json.Unmarshal(c.Target, &b) == nil && a.Exit != nil && b.Exit != nil
		if c.ID == "reject" || c.ID == "reject-variant" {
			if !valid || *a.Exit == 0 || *b.Exit != *a.Exit {
				return fmt.Errorf("%s must still reject %s", r.ID, c.ID)
			}
			continue
		}
		if valid && a.Ready && b.Ready && *a.Exit == 0 && *b.Exit == 0 {
			passed[c.Group] = true
		}
	}
	if !passed["development"] || !passed["held-out"] {
		return fmt.Errorf("%s needs successful action evidence in both development and held-out cases", r.ID)
	}
	return nil
}
