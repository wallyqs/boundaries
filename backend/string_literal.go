package backend

import (
	"fmt"
	"strconv"
)

// StringLiteral quotes a measured string for a generated entry point with
// the same escaping rules as the target's IR emitter.
func StringLiteral(target, value string) (string, error) {
	switch target {
	case "go":
		return strconv.Quote(value), nil
	case "python":
		return pyString(value), nil
	case "ruby":
		return rbString(value), nil
	case "rust":
		return rsString(value), nil
	case "typescript":
		return tsString(value), nil
	default:
		return "", fmt.Errorf("unknown target %q", target)
	}
}
