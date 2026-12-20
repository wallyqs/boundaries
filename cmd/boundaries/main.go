// Command boundaries is the harness for projects that learn an oracle's
// behaviour into an IR and compile it into native packages.
package main

import (
	"fmt"
	"os"

	"github.com/wallyqs/boundaries.dev/internal/cli"
)

func main() {
	if err := cli.Main(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "boundaries: "+err.Error())
		os.Exit(1)
	}
}
