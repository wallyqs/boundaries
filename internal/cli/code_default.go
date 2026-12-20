//go:build !darwin && !linux

package cli

import "fmt"

func runCode([]string) error {
	return fmt.Errorf("the Sumi terminal frontend requires macOS or Linux")
}
