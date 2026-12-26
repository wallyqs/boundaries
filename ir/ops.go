package ir

import (
	"fmt"
	"sort"
	"strings"
)

// Ops is the historical view of Core expressions. Kept for downstream
// coverage tools. The parser and checker only trust the registry.
var Ops = map[string]*OpSpec{}

func op(name, group string, minArgs, maxArgs int, operands, result, doc string) {
	spec := OpSpec{Name: name, Version: Version, Phase: FunctionPhase, Form: Expression, Group: group,
		MinArgs: minArgs, MaxArgs: maxArgs, Operands: operands, Result: result, Doc: doc,
		Verifier: "ir.check.exprType", Lowering: "backend"}
	register(spec)
	Ops[name] = &spec
}

func init() {
	// Values
	op("core.literal", "values", 1, 1, "literal", "T", "A constant. Integer literals are i64 unless ascribed f64; string literals are string unless ascribed bytes (\\xNN escapes spell raw bytes); nan, inf and -inf are f64.")
	op("core.copy", "values", 1, 1, "(%v)", "T", "A fresh copy of a value. The only way to obtain a list that may be mutated after it was passed, stored or read from another value.")
	op("core.select", "values", 3, 3, "(%cond: bool, %a: T, %b: T)", "T", "%a when %cond is true, else %b. Both operands are evaluated; operands are bindings or literals, so there is nothing to short-circuit.")
	op("core.call", "values", 0, -1, "@f (%args...)", "the callee's return type", "Call a function or host. A callee that throws makes the caller throw.")
	op("core.record", "values", 0, -1, "@R (%fields... in declaration order)", "@R", "Construct a record. Records are immutable.")
	op("core.field", "values", 2, 2, "(%r: @R, \"name\")", "the field's type", "Read a record field.")

	// Arithmetic
	op("core.add", "arithmetic", 2, 2, "(%a: N, %b: N)", "N", "i64 or f64 addition. i64 arithmetic must not overflow; TypeScript holds i64 in a double, so stay within ±2^53.")
	op("core.sub", "arithmetic", 2, 2, "(%a: N, %b: N)", "N", "Subtraction.")
	op("core.mul", "arithmetic", 2, 2, "(%a: N, %b: N)", "N", "Multiplication.")
	op("core.div", "arithmetic", 2, 2, "(%a: N, %b: N)", "N", "Division. i64 division truncates toward zero in every target and traps on zero; f64 division is IEEE-754.")
	op("core.rem", "arithmetic", 2, 2, "(%a: i64, %b: i64)", "i64", "Remainder with the sign of the dividend (truncated division); traps on zero.")
	op("core.neg", "arithmetic", 1, 1, "(%a: N)", "N", "Negation.")
	op("core.min", "arithmetic", 2, 2, "(%a: N, %b: N)", "N", "The smaller operand. For f64, NaN operands make the result unspecified; do not depend on it.")
	op("core.max", "arithmetic", 2, 2, "(%a: N, %b: N)", "N", "The larger operand.")
	op("core.abs", "arithmetic", 1, 1, "(%a: N)", "N", "Absolute value.")

	const bits = " Operands are within 0..2^32-1; targets disagree outside that range."
	op("core.bit_and", "arithmetic", 2, 2, "(%a: i64, %b: i64)", "i64", "Bitwise and."+bits)
	op("core.bit_or", "arithmetic", 2, 2, "(%a: i64, %b: i64)", "i64", "Bitwise or."+bits)
	op("core.bit_xor", "arithmetic", 2, 2, "(%a: i64, %b: i64)", "i64", "Bitwise exclusive or."+bits+" Shift with core.mul and core.div.")

	// Comparison and logic
	op("core.eq", "comparison", 2, 2, "(%a: S, %b: S)", "bool", "Equality of two scalars of the same type. f64 follows IEEE-754 (NaN is never equal).")
	op("core.ne", "comparison", 2, 2, "(%a: S, %b: S)", "bool", "Inequality of two scalars.")
	op("core.lt", "comparison", 2, 2, "(%a: O, %b: O)", "bool", "Less than. Strings compare by code point, bytes by unsigned byte.")
	op("core.lte", "comparison", 2, 2, "(%a: O, %b: O)", "bool", "Less than or equal.")
	op("core.gt", "comparison", 2, 2, "(%a: O, %b: O)", "bool", "Greater than.")
	op("core.gte", "comparison", 2, 2, "(%a: O, %b: O)", "bool", "Greater than or equal.")
	op("core.and", "logic", 2, 2, "(%a: bool, %b: bool)", "bool", "Logical and. Operands are bindings, so both are already evaluated.")
	op("core.or", "logic", 2, 2, "(%a: bool, %b: bool)", "bool", "Logical or.")
	op("core.not", "logic", 1, 1, "(%a: bool)", "bool", "Logical not.")

	// Conversion
	op("core.i64_to_f64", "conversion", 1, 1, "(%a: i64)", "f64", "Exact below 2^53, rounded to nearest above.")
	op("core.f64_to_i64", "conversion", 1, 1, "(%a: f64)", "i64", "Truncation toward zero. Defined only for finite values within i64; targets disagree outside that range, so guard first.")
	op("core.decimal", "conversion", 1, 1, "(%a: i64)", "string", "Decimal spelling, with a leading '-' when negative.")
	op("core.fixed", "conversion", 2, 2, "(%a: f64, %places: i64)", "string", "Decimal spelling with exactly this many digits after the point, no exponent, rounded from the exact binary value with ties to even. Defined for finite values and 0..100 places. A negative value that rounds to zero keeps its sign.")
	op("core.parse_i64", "conversion", 1, 1, "(%s: string)", "optional<i64>", "Strict decimal parse: optional sign, digits only, no spaces, within i64; otherwise none.")
	op("core.utf8", "conversion", 1, 1, "(%s: string)", "bytes", "The UTF-8 encoding of a string.")
	op("core.from_utf8", "conversion", 1, 1, "(%b: bytes)", "optional<string>", "Decode UTF-8 strictly; none when the bytes are not valid UTF-8.")
	op("core.byte", "conversion", 1, 1, "(%v: i64)", "bytes", "A one-byte value; traps outside 0..255.")
	op("core.from_codepoint", "conversion", 1, 1, "(%cp: i64)", "string", "The one-character string for a Unicode scalar value; traps for surrogates and values above U+10FFFF.")
	op("core.codepoint_at", "conversion", 2, 2, "(%s: string, %i: i64)", "i64", "The code point at a code-point index; traps out of range.")
	op("core.byte_at", "conversion", 2, 2, "(%b: bytes, %i: i64)", "i64", "The byte at an index, 0..255; traps out of range.")

	// Sequences
	op("core.length", "sequences", 1, 1, "(%s: string | bytes | list<T>)", "i64", "Code points of a string, bytes of a bytes value, items of a list.")
	op("core.concat", "sequences", 2, -1, "(%a: Q, %b: Q, ...)", "Q", "Concatenate strings, bytes or lists of one type. The result is fresh.")
	op("core.slice", "sequences", 3, 3, "(%s: Q, %start: i64, %end: i64)", "Q", "The half-open range [start, end) in code points, bytes or items. Bounds are clamped to the sequence and an inverted range is empty. The result is fresh.")
	op("core.get", "sequences", 2, 2, "(%l: list<T>, %i: i64)", "T", "The item at an index; traps out of range (negative indexes do not wrap).")
	op("core.contains", "sequences", 2, 2, "(%s: string, %sub: string)", "bool", "Substring test.")
	op("core.starts_with", "sequences", 2, 2, "(%s: string, %prefix: string)", "bool", "Prefix test.")
	op("core.ends_with", "sequences", 2, 2, "(%s: string, %suffix: string)", "bool", "Suffix test.")
	op("core.index_of", "sequences", 2, 2, "(%s: string, %sub: string)", "i64", "Code-point index of the first occurrence, or -1. An empty needle is found at 0.")
	op("core.split", "sequences", 2, 2, "(%s: string, %sep: string)", "list<string>", "Split on every occurrence of a non-empty separator, keeping empty pieces (so \"a,,\" splits into three). Traps on an empty separator.")
	op("core.join", "sequences", 2, 2, "(%parts: list<string>, %sep: string)", "string", "Join with a separator.")
	op("core.repeat", "sequences", 2, 2, "(%s: string, %n: i64)", "string", "Repeat n times; traps when n is negative.")
	op("core.trim_space", "sequences", 1, 1, "(%s: string)", "string", "Strip leading and trailing Unicode White_Space characters. Preserve interior spaces, zero width space, BOM and non-whitespace control characters.")
	op("core.trim_ascii", "sequences", 1, 1, "(%s: string)", "string", "Strip leading and trailing ASCII whitespace (space, \\t, \\n, \\r, \\f, \\v). Unicode spaces are kept: the targets disagree on them, so the IR says which it means.")
	op("core.ascii_lower", "sequences", 1, 1, "(%s: string)", "string", "Lower-case ASCII letters only; other characters are untouched.")
	op("core.ascii_upper", "sequences", 1, 1, "(%s: string)", "string", "Upper-case ASCII letters only.")
	op("core.list", "sequences", 0, 0, "", "list<T> (ascription required)", "A fresh empty list.")

	// Optional
	op("core.some", "optional", 1, 1, "(%v: T)", "optional<T>", "Wrap a value.")
	op("core.none", "optional", 0, 0, "", "optional<T> (ascription required)", "The absent value.")
	op("core.is_some", "optional", 1, 1, "(%o: optional<T>)", "bool", "Presence test.")
	op("core.is_none", "optional", 1, 1, "(%o: optional<T>)", "bool", "Absence test.")
	op("core.unwrap", "optional", 1, 1, "(%o: optional<T>)", "T", "The value; traps when absent. Test with core.is_some first.")
	op("core.unwrap_or", "optional", 2, 2, "(%o: optional<T>, %default: T)", "T", "The value, or the default when absent.")
}

// OpGroups lists the groups in reference order.
var OpGroups = []string{"values", "arithmetic", "comparison", "logic", "conversion", "sequences", "optional"}

// OpReference renders the operation reference as Markdown.
func OpReference() string {
	var sb strings.Builder
	sb.WriteString("# BoundariesIR Core operations\n\n")
	sb.WriteString("Type variables: N is i64 or f64; S is a scalar (bool, i64, f64, string, bytes); O is an ordered scalar (i64, f64, string, bytes); Q is a sequence (string, bytes, list<T>).\n\n")
	sb.WriteString("Statements: `%x := expr : T` declares, `%x = expr` mutates, `core.if %c { } else { }`, `core.loop { }`, `core.for %item, %index in %list { }`, `core.break`, `core.continue`, `core.return %v`, `core.fail %message` (the function must declare `throws`), `core.push %list, %v`, `core.set %list, %i, %v`.\n")
	for _, g := range OpGroups {
		fmt.Fprintf(&sb, "\n## %s\n\n", g)
		var names []string
		for name, spec := range instructions {
			if spec.Phase == FunctionPhase && spec.Form == Expression && spec.Group == g {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			spec := instructions[name]
			fmt.Fprintf(&sb, "- `%s %s : %s` — %s\n", spec.Name, spec.Operands, spec.Result, spec.Doc)
		}
	}
	return sb.String()
}
