package ircompat

import (
	"fmt"
	"strings"

	"github.com/wallyqs/boundaries.dev/ir"
)

// Summary describes the checked instructions without interpreting any
// reference as a verified operation or exposing the referenced value.
func Summary(m *ir.Module) string {
	var b strings.Builder
	for _, node := range m.Decls {
		d := node.(*ir.DialectDecl)
		fmt.Fprintf(&b, "%s @%s\n", d.Phase, d.Name)
		if o := d.Origin; o != nil {
			fmt.Fprintf(&b, "  legacy %s  sha256 %s\n", o.Format, o.Source)
		}
		for _, s := range d.Steps {
			if d.Phase == ir.ReductionPhase && s.Op != "extension.shape" {
				continue
			}
			fmt.Fprintf(&b, "  %s\n", ir.FormatInstruction(s))
		}
		if d.Phase == ir.ReductionPhase {
			fmt.Fprintf(&b, "  %d ordered instructions (use --format bir for operands)\n", len(d.Steps)-1)
		}
	}
	if m.Decls[0].(*ir.DialectDecl).Phase == ir.DriverPhase {
		b.WriteString("Needs the pinned source and trusted backend to resolve the decision, typed fields, grant and limits.\n")
	} else {
		b.WriteString("Needs the pinned source for caller names, literal values, captures and replay of every referenced procedure.\n")
	}
	b.WriteString("Evidence references describe required checks. This view does not run or verify the executable.\n")
	return b.String()
}
