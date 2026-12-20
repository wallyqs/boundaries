package learn

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/manifest"
)

// Failed includes the adapter and harness checks performed after DSPi
// returns. A provider success alone says nothing about those checks.
func (c TraceCall) Failed() bool {
	return c.Provider == "error" || c.Parse == "error" || c.Validation == "error" ||
		c.ModuleStatus == "error" || c.Error != "" || c.CaptureError != "" ||
		slices.ContainsFunc(c.Tools, func(t TraceTool) bool { return t.Status == "error" })
}

const traceDir = ".boundaries/traces"

func traceID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, ch := range id {
		if ch != '-' && ch != '_' && !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

// Checkpoints and trace records are project data. Never turn them into an
// arbitrary path or follow a link to a different conversation or a pipe.
func openTraceFile(m *manifest.Manifest, id, file string) (*os.File, error) {
	if !traceID(id) || !filepath.IsLocal(file) || filepath.Base(file) != file {
		return nil, fmt.Errorf("invalid trace reference")
	}
	root, err := os.OpenRoot(m.Root())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir := filepath.Join(traceDir, id)
	if info, err := root.Lstat(dir); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("invalid trace directory")
	}
	name := filepath.Join(dir, file)
	if info, err := root.Lstat(name); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid trace file")
	}
	return root.Open(name)
}

// TraceRun identifies a nonempty trace. Directory times alone miss
// errors-only runs appending successful calls to an existing index.
type TraceRun struct {
	ID      string
	Updated time.Time
}

func ReadTraceRuns(m *manifest.Manifest) ([]TraceRun, error) {
	root, err := os.OpenRoot(m.Root())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), traceDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []TraceRun
	for _, d := range entries {
		if !d.IsDir() || !traceID(d.Name()) {
			continue
		}
		info, err := root.Lstat(filepath.Join(traceDir, d.Name(), "calls.jsonl"))
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			runs = append(runs, TraceRun{d.Name(), info.ModTime()})
		}
	}
	slices.SortStableFunc(runs, func(a, b TraceRun) int { return b.Updated.Compare(a.Updated) })
	return runs, nil
}

// TracePage holds one bounded, newest-first page of completed model calls.
// Before is a record boundary for the next older page, or zero at the start.
type TracePage struct {
	RunID   string
	Calls   []TraceCall
	Before  int64
	Skipped int
	file    os.FileInfo
}

const tracePageBytes = 128 << 10

// ReadTracePage follows the live end when before is zero. Pass the previous
// live page to skip decoding unchanged data. Ignore an unfinished append
// until its newline arrives.
func ReadTracePage(m *manifest.Manifest, runID string, before int64, previous *TracePage) (*TracePage, error) {
	f, err := openTraceFile(m, runID, "calls.jsonl")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if before == 0 && previous != nil && previous.RunID == runID && previous.file != nil &&
		os.SameFile(previous.file, info) && previous.file.Size() == info.Size() && previous.file.ModTime().Equal(info.ModTime()) {
		return previous, nil
	}
	end := info.Size()
	if before > 0 {
		end = min(before, end)
	}
	start := max(int64(0), end-tracePageBytes)
	data, err := io.ReadAll(io.NewSectionReader(f, start, end-start))
	if err != nil {
		return nil, err
	}
	page := &TracePage{RunID: runID}
	if before == 0 {
		page.file = info
	}
	if start > 0 {
		// Keep a record crossing this boundary for the previous page.
		n := bytes.IndexByte(data, '\n') + 1
		if n == 0 || n == len(data) {
			page.Before, page.Skipped = start, 1
			return page, nil
		}
		page.Before = start + int64(n)
		data = data[n:]
	}
	for line, rest, ok := bytes.Cut(data, []byte{'\n'}); ok; line, rest, ok = bytes.Cut(rest, []byte{'\n'}) {
		var c TraceCall
		if json.Unmarshal(line, &c) != nil || c.Version != 1 || c.RunID != runID || !traceID(c.ID) {
			page.Skipped++
			continue
		}
		c.Error, c.CaptureError = redactTraceText(c.Error), redactTraceText(c.CaptureError)
		page.Calls = append(page.Calls, c)
	}
	slices.Reverse(page.Calls)
	return page, nil
}

// TraceBlock contains only conversation text, tool exchanges or a labeled
// partial preview. Loading the metadata index never reads these files.
type TraceBlock struct {
	Label, Text string
}

func (c TraceCall) ReadPayload(m *manifest.Manifest, side string) ([]TraceBlock, error) {
	file := c.ResponseFile
	if side == "request" {
		file = c.RequestFile
	} else if side != "response" {
		return nil, fmt.Errorf("invalid trace payload kind")
	}
	if file == "" {
		return nil, nil
	}
	stem := c.ID + "-" + side
	if !traceID(c.ID) || file != stem+".json" && file != stem+".partial.txt" {
		return nil, fmt.Errorf("invalid trace payload reference")
	}
	f, err := openTraceFile(m, c.RunID, file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, tracePayloadLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > tracePayloadLimit {
		return nil, fmt.Errorf("trace payload exceeds capture limit")
	}
	if strings.HasSuffix(file, ".partial.txt") {
		return []TraceBlock{{"Partial preview", redactTraceText(string(data))}}, nil
	}
	var messages []traceMessage
	if err := json.Unmarshal(data, &messages); err != nil {
		return nil, fmt.Errorf("invalid trace conversation")
	}
	var blocks []TraceBlock
	for _, message := range messages {
		for _, part := range message.Parts {
			label, body := message.Role, part["text"]
			switch part["type"] {
			case "text":
			case "tool_call", "tool_result":
				name, _ := part["name"].(string)
				label, body = "Tool call  "+name, part["args"]
				if part["type"] == "tool_result" {
					label, body = "Tool result  "+name, part["content"]
				}
			default:
				continue
			}
			text, ok := body.(string)
			if !ok {
				b, _ := json.Marshal(body)
				text = string(b)
			}
			blocks = append(blocks, TraceBlock{redactTraceText(label), redactTraceText(text)})
		}
	}
	return blocks, nil
}
