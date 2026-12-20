//go:build darwin || linux

package cli

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type codeCopyDone struct {
	id   uint64
	err  error
	text string
}

// Over SSH the clipboard belongs to the viewing terminal, not the host
// running the worker. OSC 52 also works without a local desktop helper.
func clipboardCommand() []string {
	if os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != "" {
		return nil
	}
	if runtime.GOOS == "darwin" {
		return []string{"/usr/bin/pbcopy"}
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if path, err := exec.LookPath("wl-copy"); err == nil {
			return []string{path}
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if path, err := exec.LookPath("xclip"); err == nil {
			return []string{path, "-selection", "clipboard"}
		}
		if path, err := exec.LookPath("xsel"); err == nil {
			return []string{path, "--clipboard", "--input"}
		}
	}
	return nil
}

func (s *codeSession) copyStatus(message string) {
	s.copyNotice = message
	s.copyUntil = time.Now().Add(3 * time.Second)
}

func (s *codeSession) copySelection(text string) {
	if text == "" || s.mouse == nil {
		return
	}
	if len(s.clipboard) == 0 {
		s.copyViaTerminal(text)
		return
	}
	s.copyWithHelper(text, s.clipboard...)
}

// Only the UI loop writes to the terminal. A successful write doesn't
// confirm the terminal accepted it, so don't claim a successful paste.
func (s *codeSession) copyViaTerminal(text string) {
	if s.mouse != nil && text != "" {
		if _, err := fmt.Fprintf(s.mouse, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(text))); err == nil {
			s.copyStatus("Sent to terminal clipboard (OSC 52)")
			return
		}
	}
	s.copyStatus("Clipboard unavailable · Try --no-mouse for native selection")
}

// Keep reading input while a desktop helper runs. Send text only on stdin.
func (s *codeSession) copyWithHelper(text string, argv ...string) {
	if s.cancelCopy != nil {
		s.cancelCopy()
	}
	s.copyID++
	id := s.copyID
	// Exiting immediately after copying should still finish that copy.
	// runCode waits for this bounded operation before returning.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 2*time.Second)
	s.cancelCopy = cancel
	s.worker.Add(1)
	go func() {
		defer s.worker.Done()
		defer cancel()
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		if argv[0] == "/usr/bin/pbcopy" {
			cmd.Env = append(cmd.Environ(), "LC_ALL=en_US.UTF-8")
		}
		cmd.Stdin = strings.NewReader(text)
		cmd.WaitDelay = time.Second
		result := codeCopyDone{id: id, err: cmd.Run()}
		if result.err != nil {
			result.text = text
		}
		select {
		case s.done <- result:
		case <-s.ctx.Done():
		}
	}()
}
