package learn

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	adapterInitialContextBytes = 12 << 10
	adapterExtraContextBytes   = 8 << 10
	adapterContextRequests     = 3
)

type adapterExcerpt struct {
	Path  string `json:"path"`
	Start int    `json:"start"`
	End   int    `json:"end"`
	Text  string `json:"text"`
}

type adapterFileContext struct {
	LineCount int              `json:"line_count"`
	Excerpts  []adapterExcerpt `json:"excerpts,omitempty"`
}

func adapterSourceLines(source string) []string {
	lines := strings.SplitAfter(source, "\n")
	if lines[len(lines)-1] == "" {
		return lines[:len(lines)-1]
	}
	return lines
}

// Start with the editable file catalog and a small window around the
// candidate or a dispatch point in each file.
func initialAdapterContext(files map[string]string, symbol string) map[string]adapterFileContext {
	catalog := make(map[string]adapterFileContext, len(files))
	perFile := min(3<<10, adapterInitialContextBytes/max(1, len(files)))
	name := symbol[strings.LastIndex(symbol, ".")+1:]
	for path, source := range files {
		lines := adapterSourceLines(source)
		file := adapterFileContext{LineCount: len(lines)}
		if len(lines) == 0 {
			catalog[path] = file
			continue
		}
		if len(source) <= perFile {
			file.Excerpts = []adapterExcerpt{{path, 1, len(lines), source}}
			catalog[path] = file
			continue
		}
		anchor, score := 0, 0
		for i, line := range lines {
			rank := 0
			switch {
			case name != "" && strings.Contains(line, name):
				rank = 3
			case strings.Contains(line, "case") && (strings.Contains(line, "inventory") || strings.Contains(line, "probe")):
				rank = 2
			case strings.Contains(line, "inventory") || strings.Contains(line, "probe"):
				rank = 1
			}
			if rank > score && len(line) <= perFile {
				anchor, score = i, rank
			}
		}
		start, end := anchor, anchor
		bytes := 0
		for end < len(lines) && bytes+len(lines[end]) <= perFile {
			bytes += len(lines[end])
			end++
		}
		for start > 0 && bytes+len(lines[start-1]) <= perFile {
			start--
			bytes += len(lines[start])
		}
		if start < end {
			file.Excerpts = []adapterExcerpt{{path, start + 1, end, strings.Join(lines[start:end], "")}}
		}
		catalog[path] = file
	}
	return catalog
}

func requestedAdapterContext(files map[string]string, ranges []string, budget int) ([]adapterExcerpt, int, error) {
	if len(ranges) > 3 {
		return nil, 0, fmt.Errorf("adapter context requests %q exceed the three-range limit", ranges)
	}
	excerpts := make([]adapterExcerpt, 0, len(ranges))
	total := 0
	for _, request := range ranges {
		path, query, search := strings.Cut(request, ":find=")
		var numbers string
		if !search {
			separator := strings.LastIndexByte(request, ':')
			if separator < 0 {
				return nil, 0, fmt.Errorf("adapter context request %q must use path:START-END or path:find=TEXT", request)
			}
			path, numbers = request[:separator], request[separator+1:]
		}
		source, ok := files[path]
		if !ok {
			return nil, 0, fmt.Errorf("adapter context request %q names a path outside the readable adapter file catalog", request)
		}
		lines := adapterSourceLines(source)
		var start, end int
		if search {
			query = strings.TrimSpace(query)
			if query == "" || len(query) > 120 {
				return nil, 0, fmt.Errorf("adapter context request %q needs a search term of 1 to 120 bytes", request)
			}
			for i, line := range lines {
				if strings.Contains(line, query) {
					start, end = max(1, i+1-10), min(len(lines), i+1+10)
					break
				}
			}
			if start == 0 {
				return nil, 0, fmt.Errorf("adapter context request %q found no matching line", request)
			}
		} else {
			first, last, _ := strings.Cut(numbers, "-")
			var startErr, endErr error
			start, startErr = strconv.Atoi(first)
			end, endErr = strconv.Atoi(last)
			switch {
			case startErr != nil || endErr != nil:
				return nil, 0, fmt.Errorf("adapter context request %q needs numeric start and end lines", request)
			case start < 1 || end < start || end > len(lines):
				return nil, 0, fmt.Errorf("adapter context request %q is outside the file's %d lines or is reversed", request, len(lines))
			case end-start >= 60:
				return nil, 0, fmt.Errorf("adapter context request %q exceeds the 60-line limit", request)
			}
		}
		text := strings.Join(lines[start-1:end], "")
		total += len(text)
		if total > budget {
			return nil, 0, fmt.Errorf("adapter context request %q exceeds the remaining %d-byte budget", request, budget)
		}
		excerpts = append(excerpts, adapterExcerpt{path, start, end, text})
	}
	return excerpts, total, nil
}
