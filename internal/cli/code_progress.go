//go:build darwin || linux

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/learn"
)

const (
	codeLineLimit = 180
	codeTraceTail = 192 << 10
)

type codeLine struct {
	time  time.Time
	phase string
	text  string
}

type codeLog struct {
	file      os.FileInfo
	runID     string
	before    int64 // end of the preceding page in work.jsonl
	lines     []codeLine
	stage     learn.WorkEvent
	call      learn.WorkEvent // Latest DSPi start, until its result or a new stage.
	preflight string
}

func (log *codeLog) refresh(path, runID string) (bool, error) {
	if runID == "" {
		changed := log.runID != ""
		*log = codeLog{}
		return changed, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		changed := log.file != nil
		*log = codeLog{}
		return changed, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if log.runID == runID && log.file != nil && os.SameFile(log.file, info) &&
		log.file.Size() == info.Size() && log.file.ModTime() == info.ModTime() {
		return false, nil
	}
	page, err := readCodePage(f, info, runID, info.Size())
	if err != nil {
		return false, err
	}
	*log = page
	return true, nil
}

// Read a bounded slice ending at a record boundary (or the live end of
// file). A work run holds the project lock, so a different run marks its
// beginning. The cursor includes events trimmed from the live tail.
func readCodePage(f *os.File, info os.FileInfo, runID string, end int64) (codeLog, error) {
	start := max(int64(0), end-codeTraceTail)
	data, err := io.ReadAll(io.NewSectionReader(f, start, end-start))
	if err != nil {
		return codeLog{}, err
	}
	if start > 0 {
		if _, rest, found := bytes.Cut(data, []byte{'\n'}); found && len(rest) > 0 {
			data, start = rest, end-int64(len(rest))
		} else {
			data = nil
		}
	}
	page := codeLog{file: info, runID: runID, before: start}
	var offsets []int64
	for line, rest, found := bytes.Cut(data, []byte{'\n'}); found; line, rest, found = bytes.Cut(rest, []byte{'\n'}) {
		var event learn.WorkEvent
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		if event.RunID != runID {
			page.before = 0
			continue
		}
		switch event.Kind {
		case "llm":
			page.call = event
			continue
		case "stage":
			page.call = learn.WorkEvent{}
			page.stage = event
			page.preflight = event.ProbeSummary(page.preflight)
			page.lines = append(page.lines, codeLine{event.Time, strings.ToUpper(event.Phase), event.Message})
		case "diagnostic":
			page.lines = append(page.lines, codeLine{event.Time, "NOTE", event.Message})
		case "heartbeat":
			page.stage = event
			continue
		default:
			continue
		}
		offsets = append(offsets, end-int64(len(rest)+len(line)+1))
	}
	if trim := len(page.lines) - codeLineLimit; trim > 0 {
		page.before = offsets[trim]
		page.lines = page.lines[trim:]
	}
	return page, nil
}

func (log *codeLog) older(path string) error {
	end := log.before
	log.before = 0
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(log.file, info) || info.Size() < log.file.Size() {
		return nil
	}
	page, err := readCodePage(f, log.file, log.runID, end)
	if err == nil {
		*log = page
	}
	return err
}
