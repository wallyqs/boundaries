package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"runtime/metrics"
	"time"
)

type varz struct {
	Version    string    `json:"version"`
	GoVersion  string    `json:"go"`
	PID        int       `json:"pid"`
	Start      time.Time `json:"start"`
	Now        time.Time `json:"now"`
	Uptime     string    `json:"uptime"`
	Mem        uint64    `json:"mem"`
	HeapAlloc  uint64    `json:"heap_alloc"`
	HeapLive   uint64    `json:"heap_live"`
	HeapGoal   uint64    `json:"heap_goal"`
	TotalAlloc uint64    `json:"total_alloc"`
	GCCycles   uint64    `json:"gc_cycles"`
	GoMemLimit uint64    `json:"gomemlimit"`
	GoMaxProcs int       `json:"gomaxprocs"`
	Goroutines int       `json:"goroutines"`
}

func varzHandler(start time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		samples := []metrics.Sample{
			{Name: "/memory/classes/total:bytes"},
			{Name: "/memory/classes/heap/released:bytes"},
			{Name: "/memory/classes/heap/objects:bytes"},
			{Name: "/gc/heap/live:bytes"},
			{Name: "/gc/heap/goal:bytes"},
			{Name: "/gc/heap/allocs:bytes"},
			{Name: "/gc/cycles/total:gc-cycles"},
			{Name: "/gc/gomemlimit:bytes"},
		}
		metrics.Read(samples)
		total, released := samples[0].Value.Uint64(), samples[1].Value.Uint64()
		now := time.Now()
		stats := varz{
			Version: Version, GoVersion: runtime.Version(), PID: os.Getpid(), Start: start, Now: now,
			Uptime: now.Sub(start).Round(time.Millisecond).String(),
			Mem:    total - released, HeapAlloc: samples[2].Value.Uint64(), HeapLive: samples[3].Value.Uint64(),
			HeapGoal: samples[4].Value.Uint64(), TotalAlloc: samples[5].Value.Uint64(),
			GCCycles: samples[6].Value.Uint64(), GoMemLimit: samples[7].Value.Uint64(),
			GoMaxProcs: runtime.GOMAXPROCS(0), Goroutines: runtime.NumGoroutine(),
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(stats)
	}
}
