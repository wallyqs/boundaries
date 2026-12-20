//go:build !darwin && !linux

package proc

import "os/exec"

func isolate(*exec.Cmd) {}
