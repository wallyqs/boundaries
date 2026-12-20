// Native error adapter for generic JSON primitives.
package lm

import "encoding/json"

func strictRawJSON(raw json.RawMessage) error {
	if failure := lmStrictRawJSON(raw); failure != nil {
		return &ValidationError{failure.Type, failure.Message}
	}
	return nil
}
func strictJSON(value any) error {
	if failure := lmStrictJSON(value); failure != nil {
		return &ValidationError{failure.Type, failure.Message}
	}
	return nil
}
