package synthesis

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// CLICheck records separate process and request observations. No response
// data from the comparison is available to the entry-point selector.
type CLICheck struct {
	Runner  string `json:"runner,omitempty"`
	Name    string `json:"name"`
	Option  string `json:"option,omitempty"`
	Oracle  string `json:"oracle_sha256,omitempty"`
	Target  string `json:"target_sha256,omitempty"`
	Problem string `json:"problem,omitempty"`
}

func (c CLICheck) Label() string {
	if c.Runner == "" {
		return c.Name
	}
	return c.Runner + " · " + c.Name
}

func (c CLICheck) Passed() bool {
	return c.Problem == "" && len(c.Oracle) == 64 && c.Oracle == c.Target
}

func MaxCLIChecks() int { return 7 + len(httpChecks) + 2*len(requestOptions) }

func (p *CLIProgram) Checks() []CLICheck {
	checks := []CLICheck{{Name: "--help"}, {Name: "--version"}, {Name: "unknown option"}}
	if p.ShortHelp {
		checks = append(checks, CLICheck{Name: "-h"})
	}
	if p.ShortVersion {
		checks = append(checks, CLICheck{Name: "-V"})
	}
	if p.FullHelp != nil {
		checks = append(checks, CLICheck{Name: "--help all"})
		if p.ShortHelp {
			checks = append(checks, CLICheck{Name: "-h all"})
		}
	}
	if p.Profile.Request != "" {
		for _, c := range httpChecks {
			checks = append(checks, CLICheck{Name: c.name})
		}
		checks = append(checks, p.optionChecks()...)
	}
	return checks
}

type cliObservation struct {
	Process processObservation `json:"process"`
	Request []byte             `json:"request,omitempty"`
}

func (o cliObservation) hash() string {
	b, _ := json.Marshal(o)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// CheckCLI compares a built artifact, not a function or an in-process mock.
// A fresh invalid option tests the general diagnostic rule. For HTTP, both
// processes see the same port and response, including exact header bytes.
func CheckCLI(ctx context.Context, dir, ref, target string, p *CLIProgram, progress func(CLICheck)) error {
	var problems []error
	for _, c := range p.Checks() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var want, got cliObservation
		var err error
		opt := c.Name
		if opt == "unknown option" {
			opt = fmt.Sprintf("--unsupported-probe-%x", time.Now().UnixNano())
		}
		if strings.HasPrefix(opt, "-") {
			args := []string{opt}
			if opt == "--help all" || opt == "-h all" {
				args = []string{strings.TrimSuffix(opt, " all"), "all"}
			}
			want.Process, err = observeBinary(ctx, dir, ref, args)
			if err == nil {
				got.Process, err = observeBinary(ctx, dir, target, args)
			}
		} else {
			want, got, err = compareHTTP(ctx, dir, ref, target, c.Name)
		}
		if err != nil {
			c.Problem = err.Error()
		} else {
			c.Oracle, c.Target = want.hash(), got.hash()
			c.Problem = difference(nil, want.Process, got.Process)
			if !bytes.Equal(want.Request, got.Request) {
				c.Problem = "request bytes differ"
			}
		}
		progress(c)
		if !c.Passed() {
			problems = append(problems, fmt.Errorf("%s: %s", c.Name, c.Problem))
		}
	}
	return errors.Join(problems...)
}

// The CLI host supports just this bounded HTTP/1 profile. Neither a model
// nor the project can put additional arguments or destinations in a probe.
var httpChecks = []struct {
	name, method string
	flags        []string
}{
	{"HTTP GET", "GET", nil},
	{"HTTP HEAD", "HEAD", []string{"-I"}},
	{"HTTP header", "GET", []string{"-H", "X-Probe: request-header"}},
	{"HTTP POST", "POST", []string{"-d", "message=measured"}},
}

func compareHTTP(ctx context.Context, dir, ref, target, name string) (cliObservation, cliObservation, error) {
	var want, got cliObservation
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return want, got, err
	}
	defer ln.Close()
	method := ""
	args := []string{"-s"}
	for _, c := range httpChecks {
		if c.name == name {
			method = c.method
			args = append(args, c.flags...)
		}
	}
	rule, flags, option := optionProbe(name)
	if option {
		method = rule.method
		args = append(args, flags...)
	}
	if method == "" {
		return want, got, fmt.Errorf("unsupported HTTP probe")
	}
	path := fmt.Sprintf("/check/%x?key=value", time.Now().UnixNano())
	if rule.long == "--path-as-is" {
		path = "/segment/.." + path
	}
	args = append(args, "http://"+ln.Addr().String()+path)
	for i, exe := range []string{ref, target} {
		ln.SetDeadline(time.Now().Add(5 * time.Second))
		var wire []byte
		done := make(chan error, 1)
		go func() {
			var err error
			wire, err = captureHTTP(ln, method, path, name)
			done <- err
		}()
		proc, err := observeBinary(ctx, dir, exe, args)
		// Don't block on Accept when a flag failed before connecting.
		ln.SetDeadline(time.Now())
		probeErr := <-done
		if err != nil {
			return want, got, err
		}
		if probeErr != nil {
			if proc.Status != 0 {
				role := "oracle"
				if i == 1 {
					role = "runner"
				}
				return want, got, fmt.Errorf("%s exited %d before completing the loopback request", role, proc.Status)
			}
			return want, got, fmt.Errorf("HTTP capture: %w", probeErr)
		}
		if proc.Status != 0 || len(proc.Stdout) == 0 {
			return want, got, fmt.Errorf("transfer did not return output successfully (exit %d)", proc.Status)
		}
		obs := cliObservation{proc, wire}
		if i == 0 {
			want = obs
		} else {
			got = obs
		}
	}
	return want, got, nil
}

func captureHTTP(ln *net.TCPListener, method, path, name string) ([]byte, error) {
	conn, err := ln.Accept()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	var wire bytes.Buffer
	request, err := http.ReadRequest(bufio.NewReader(io.TeeReader(io.LimitReader(conn, 64<<10), &wire)))
	if err != nil {
		return nil, err
	}
	defer request.Body.Close()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	rule, _, _ := optionProbe(name)
	if request.Method != method || !rule.observed(request, path, body) || request.Host != ln.Addr().String() ||
		name == "HTTP header" && request.Header.Get("X-Probe") != "request-header" ||
		name == "HTTP POST" && string(body) != "message=measured" {
		return nil, fmt.Errorf("method, target, header or body did not match the probe")
	}
	payload := "transfer " + path + "\n"
	header := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\nContent-Type: text/plain\r\nConnection: close\r\n\r\n", len(payload))
	if method == "HEAD" {
		payload = ""
	}
	_, err = io.WriteString(conn, header+payload)
	return wire.Bytes(), err
}
