package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/ircompat"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/learn"
	"github.com/wallyqs/boundaries.dev/oracle"
)

func listOperations(args []string) error {
	fs := newFlags("ir ops")
	dialect := fs.String("dialect", "", "select a dialect, or all")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: boundaries ir ops [--dialect NAME]")
	}
	if *dialect == "" {
		fmt.Print(ir.OpReference())
		return nil
	}
	var out strings.Builder
	for _, op := range ir.Operations("") {
		if *dialect == "all" || *dialect == op.Dialect() {
			fmt.Fprintf(&out, "%s (%s) -> %s  [%s v%s, %s]\n", op.Name, op.Operands, op.Result, op.Phase, op.Version, op.Verifier)
		}
	}
	if out.Len() == 0 {
		return fmt.Errorf("unknown IR dialect %q", *dialect)
	}
	fmt.Print(out.String())
	return nil
}

func declarationCount(m *ir.Module) string {
	if len(m.Decls) == 1 {
		return "1 declaration"
	}
	return fmt.Sprintf("%d declarations", len(m.Decls))
}

func inspectArtifact(path, format string) error {
	m, err := ircompat.ParseFile(path)
	if err != nil {
		return err
	}
	if len(m.Decls) > 0 {
		if d, ok := m.Decls[0].(*ir.DialectDecl); ok && d.Phase == ir.CommandPhase {
			return inspectCommandView(m.Name, format, m)
		}
	}
	if err := ircompat.CheckArtifact(path, m); err != nil {
		return err
	}
	switch format {
	case "check":
		fmt.Printf("%s: structure ok (%s). Source, grants and observations still require independent verification.\n", path, declarationCount(m))
	case "bir":
		fmt.Print(ir.FormatModule(m))
	case "json":
		out, err := ircompat.Export(m)
		if err != nil {
			return err
		}
		fmt.Print(string(out))
	case "summary":
		fmt.Print(ircompat.Summary(m))
	default:
		return fmt.Errorf("unknown artifact format %q (choose summary, bir or json)", format)
	}
	return nil
}

func inspectCommand(name, format string) error {
	return inspectCommandView(name, format, nil)
}

func inspectCommandView(name, format string, view *ir.Module) error {
	m, err := project()
	if err != nil && view != nil {
		return fmt.Errorf("checking a command view requires its project. Use -C PROJECT before ir: %w", err)
	}
	if err != nil {
		return err
	}
	b, ds, err := gate.LoadIR(m, false)
	if err != nil {
		printDiags(ds)
		return err
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return err
	}
	if pin == nil {
		return fmt.Errorf("no oracle pin yet. Run work to index the commands")
	}
	pending := func() error {
		if view != nil {
			return fmt.Errorf("no installed command catalog for @%s", view.Name)
		}
		progress, err := learn.ReadInterfaceProgress(m)
		if err != nil {
			return err
		}
		if text, found := progress.ExplainPendingCommand(name); found {
			if format != "summary" {
				return fmt.Errorf("no installed IR for %q. Use --format summary to inspect the pending work", name)
			}
			fmt.Print(text)
			return nil
		}
		return fmt.Errorf("no bound command %q. See status --commands for open scopes", name)
	}
	bindings, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath))
	if os.IsNotExist(err) {
		return pending()
	}
	if err != nil {
		return err
	}
	index, err := synthesis.LinkCommands(m.Root(), pin.Digest, b, bindings)
	if err != nil {
		return err
	}
	var route *synthesis.Route
	if view != nil {
		route, err = index.CheckCommandView(b, view)
		if err != nil {
			return err
		}
		if format == "check" {
			fmt.Printf("%s matches the current linked command view (%s). No executable was run.\n", route.Name, declarationCount(view))
			return nil
		}
	} else {
		route = index.Command(name)
	}
	if route == nil {
		return pending()
	}
	switch format {
	case "summary":
		fmt.Print(index.Explain(route))
	case "bir":
		fmt.Print(ir.FormatModule(index.CommandView(route)))
	default:
		return fmt.Errorf("command views support --format summary or bir")
	}
	return nil
}
