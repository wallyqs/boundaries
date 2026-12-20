//go:build darwin || linux

package cli

import (
	"fmt"
	"image"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
)

// Sumi frames SGR mouse reports as keys and exposes their raw sequence.
// Mode 1002 reports motion only while a button is held, so hovering over
// the live log doesn't trigger a stream of repaints.
func (s *codeSession) setMouse(enabled bool) {
	if s.mouse == nil {
		return
	}
	if enabled {
		fmt.Fprint(s.mouse, "\x1b[?1006h\x1b[?1002h")
	} else {
		s.selection = nil
		fmt.Fprint(s.mouse, "\x1b[?1002l\x1b[?1006l")
	}
}

func (s *codeSession) mouseEvent(sequence string) bool {
	report, ok := strings.CutPrefix(sequence, "\x1b[<")
	if !ok {
		return false
	}
	// Consume clicks, releases and malformed reports too. None of these
	// belong in the prompt, even if a terminal sends them during teardown.
	report, pressed := strings.CutSuffix(report, "M")
	if !pressed {
		var released bool
		report, released = strings.CutSuffix(report, "m")
		if !released {
			return true
		}
	}
	button, coords, _ := strings.Cut(report, ";")
	column, row, _ := strings.Cut(coords, ";")
	code, err := strconv.Atoi(button)
	x, xerr := strconv.Atoi(column)
	y, yerr := strconv.Atoi(row)
	if err != nil || xerr != nil || yerr != nil || x < 1 || y < 1 {
		return true
	}
	p := image.Pt(x-1, y-1)
	const modifiers = 4 | 8 | 16 // Shift, Alt and Ctrl
	modified := code&modifiers != 0
	code &^= modifiers
	switch {
	case code == 0 && pressed:
		s.beginSelection(p)
		if sel := s.selection; sel != nil {
			sel.click = !modified && p == sel.anchor
		}
	case (code == 32 || code == 0 && !pressed) && s.selection != nil && s.selection.dragging:
		sel := s.selection
		sel.move(p)
		// A drag that returns to its starting cell is still a drag.
		sel.click = sel.click && !modified && p == sel.anchor
		if !pressed {
			sel.dragging = false
			if sel.anchor == sel.end || sel.text() == "" {
				s.selection = nil
			}
			if sel.click {
				s.clickTrace(p)
			}
		}
	case pressed && (code == 64 || code == 65):
		s.selection = nil
		delta := 3
		if code == 65 {
			delta = -delta
		}
		// Mouse coordinates start at one. The log has a one-column
		// margin and two header rows, even when the panes are stacked.
		if s.report && (x > s.logWidth+1 || y > s.logHeight+2) {
			s.scrollPanel(-delta)
		} else {
			s.scrollLog(delta)
		}
	}
	return true
}

// Sumi turns Ctrl-Z into SIGTSTP for the current process. Under task that
// leaves the wrapper running in the foreground with no one reading input.
// Handle the signal on the UI loop so the whole job stops in cooked mode.
func (s *codeSession) watchTerminal(app *ui.App) func() {
	s.suspend = func() error { return app.SuspendTerminal(stopCodeJob) }
	stops := make(chan os.Signal, 1)
	signal.Notify(stops, syscall.SIGTSTP)
	go func() {
		for {
			select {
			case <-s.ctx.Done():
				app.Exit()
				return
			case <-stops:
				app.Do(s.suspendView)
			}
		}
	}()
	return func() { signal.Stop(stops) }
}

func (s *codeSession) suspendView() {
	if s.suspend != nil {
		s.setMouse(false)
		defer s.setMouse(true)
		if err := s.suspend(); err != nil {
			s.note("suspend", err.Error())
		}
	}
}

func stopCodeJob() error {
	// Don't signal a background group or the shell's own session group
	// when job control is disabled.
	var foreground int32
	_, _, err := syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(), syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&foreground)))
	if err != 0 {
		return fmt.Errorf("read foreground job: %w", err)
	}
	session, _, err := syscall.Syscall(syscall.SYS_GETSID, 0, 0, 0)
	if err != 0 {
		return fmt.Errorf("read terminal session: %w", err)
	}
	group, e := syscall.Getpgid(0)
	if e != nil {
		return e
	}
	if group <= 1 || group != int(foreground) || uintptr(group) == session {
		return fmt.Errorf("Ctrl-Z requires a foreground job with shell job control")
	}
	// SIGSTOP cannot be caught by the SIGTSTP handler above. The call
	// returns after fg continues the job, then Sumi restores the view.
	return syscall.Kill(-group, syscall.SIGSTOP)
}
