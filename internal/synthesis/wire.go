package synthesis

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// WireType bounds the scalar and homogeneous sequence types implemented by
// the isolated call capability. It is deliberately smaller than BoundariesIR.
func WireType(kind string) bool {
	switch kind {
	case "i64", "string", "bool", "f64", "list<i64>", "list<string>", "list<bool>", "list<f64>":
		return true
	}
	return false
}

func pythonType(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	switch s {
	case "int":
		return "i64"
	case "str":
		return "string"
	case "bool":
		return "bool"
	case "float":
		return "f64"
	}
	for _, prefix := range []string{"list[", "List["} {
		if strings.HasPrefix(s, prefix) && strings.HasSuffix(s, "]") {
			if elem := pythonType(s[len(prefix) : len(s)-1]); elem != "" {
				return "list<" + elem + ">"
			}
		}
	}
	return ""
}

// NormalizeCall accepts a serialized argument only when a checked schema
// demands a non-string type. Quoted numeric strings in string slots stay quoted.
func NormalizeCall(op Operation, kinds []string, rows [][]json.RawMessage) error {
	if len(kinds) != len(op.Inputs) {
		return fmt.Errorf("expected %d input_types in parameter order", len(op.Inputs))
	}
	for i, k := range kinds {
		if !WireType(k) {
			return fmt.Errorf("unsupported wire type %q", k)
		}
		if want := pythonType(op.Inputs[i].Type); want != "" && k != want {
			return fmt.Errorf("%s requires %s", op.Inputs[i].Name, want)
		}
	}
	for ri, row := range rows {
		if len(row) != len(kinds) {
			return fmt.Errorf("row %d needs %d values", ri+1, len(kinds))
		}
		for i, raw := range row {
			if len(raw) > 0 && raw[0] == '"' && kinds[i] != "string" {
				var text string
				if json.Unmarshal(raw, &text) == nil {
					raw = []byte(text)
				}
			}
			var out bytes.Buffer
			if err := json.Compact(&out, raw); err != nil || !ValidValue(kinds[i], out.Bytes()) {
				return fmt.Errorf("row %d argument %s needs a %s value", ri+1, op.Inputs[i].Name, kinds[i])
			}
			row[i] = out.Bytes()
		}
	}
	return nil
}

func ValidValue(kind string, data []byte) bool {
	if !WireType(kind) || len(data) == 0 || len(data) > 8192 || bytes.Equal(data, []byte("null")) {
		return false
	}
	var dest any
	switch kind {
	case "string":
		dest = new(string)
	case "i64":
		dest = new(int64)
	case "bool":
		dest = new(bool)
	case "f64":
		dest = new(float64)
	default:
		var values []json.RawMessage
		if json.Unmarshal(data, &values) != nil || values == nil || len(values) > 256 {
			return false
		}
		for _, v := range values {
			if !ValidValue(kind[5:len(kind)-1], v) {
				return false
			}
		}
		return true
	}
	return json.Unmarshal(data, dest) == nil
}
