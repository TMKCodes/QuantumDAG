// Package perfstats is TEMPORARY load-test instrumentation. Do not commit.
package perfstats

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type series struct {
	samples []time.Duration
	total   time.Duration
	count   int
}

var (
	mu      sync.Mutex
	data    = map[string]*series{}
	started sync.Once
	out     *os.File
)

// Record adds one duration sample under name.
func Record(name string, d time.Duration) {
	started.Do(start)
	mu.Lock()
	s := data[name]
	if s == nil {
		s = &series{}
		data[name] = s
	}
	if len(s.samples) < 200000 {
		s.samples = append(s.samples, d)
	}
	s.total += d
	s.count++
	mu.Unlock()
}

// Since records time.Since(start) under name.
func Since(name string, start time.Time) { Record(name, time.Since(start)) }

// Count records an event without a duration.
func Count(name string, n int) {
	started.Do(start)
	mu.Lock()
	s := data[name]
	if s == nil {
		s = &series{}
		data[name] = s
	}
	s.count += n
	mu.Unlock()
}

func start() {
	path := os.Getenv("QDAG_PERFSTATS")
	if path == "" {
		path = "perfstats.log"
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		f = os.Stderr
	}
	out = f
	go loop()
}

func loop() {
	const interval = 10 * time.Second
	var lastNumGC uint32
	var lastPause uint64
	lastT := time.Now()
	for range time.Tick(interval) {
		mu.Lock()
		snap := data
		data = map[string]*series{}
		mu.Unlock()

		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		now := time.Now()
		el := now.Sub(lastT).Seconds()
		lastT = now

		var b strings.Builder
		fmt.Fprintf(&b, "=== %s heap=%dMB sys=%dMB gc=%d/s pause=%.1fms/s gccpu=%.3f goroutines=%d\n",
			now.Format("15:04:05"), ms.HeapAlloc>>20, ms.Sys>>20,
			int(float64(ms.NumGC-lastNumGC)/el), float64(ms.PauseTotalNs-lastPause)/1e6/el,
			ms.GCCPUFraction, runtime.NumGoroutine())
		lastNumGC = ms.NumGC
		lastPause = ms.PauseTotalNs

		names := make([]string, 0, len(snap))
		for n := range snap {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			s := snap[n]
			if len(s.samples) == 0 {
				fmt.Fprintf(&b, "  %-40s n=%7d (%.1f/s)\n", n, s.count, float64(s.count)/el)
				continue
			}
			sort.Slice(s.samples, func(i, j int) bool { return s.samples[i] < s.samples[j] })
			q := func(p float64) time.Duration { return s.samples[int(p*float64(len(s.samples)-1))] }
			fmt.Fprintf(&b, "  %-40s n=%7d (%6.1f/s) mean=%9s p50=%9s p90=%9s p99=%9s max=%9s busy=%5.1f%%\n",
				n, s.count, float64(s.count)/el, (s.total / time.Duration(s.count)).Round(time.Microsecond),
				q(0.5).Round(time.Microsecond), q(0.9).Round(time.Microsecond), q(0.99).Round(time.Microsecond),
				s.samples[len(s.samples)-1].Round(time.Microsecond), 100*s.total.Seconds()/el)
		}
		out.WriteString(b.String())
	}
}

// ---- lock attribution (TEMPORARY) ----

var callerNames sync.Map // [2]uintptr -> string

func callerName(skip int) string {
	var pcs [2]uintptr
	n := runtime.Callers(skip+1, pcs[:])
	if v, ok := callerNames.Load(pcs); ok {
		return v.(string)
	}
	frames := runtime.CallersFrames(pcs[:n])
	short := func(f string) string {
		if i := strings.LastIndex(f, "/"); i >= 0 {
			f = f[i+1:]
		}
		return f
	}
	f1, more := frames.Next()
	name := short(f1.Function)
	if more {
		f2, _ := frames.Next()
		name += " <- " + short(f2.Function)
	}
	callerNames.Store(pcs, name)
	return name
}

type heldState struct {
	since time.Time
	name  string
}

var consHeld, mpHeld heldState

// CLock locks the consensus lock and records the wait under the caller's name.
func CLock(mu *sync.Mutex) {
	name := callerName(2)
	t := time.Now()
	mu.Lock()
	now := time.Now()
	Record("L.cons.wait  "+name, now.Sub(t))
	consHeld = heldState{since: now, name: name}
}

// CUnlock unlocks the consensus lock and records the hold under the locker's name.
func CUnlock(mu *sync.Mutex) {
	h := consHeld
	consHeld = heldState{}
	mu.Unlock()
	if !h.since.IsZero() {
		Record("L.cons.hold  "+h.name, time.Since(h.since))
	}
}

// MLock write-locks the mempool lock.
func MLock(mu *sync.RWMutex) {
	name := callerName(2)
	t := time.Now()
	mu.Lock()
	now := time.Now()
	Record("L.mp.wait    "+name, now.Sub(t))
	mpHeld = heldState{since: now, name: name}
}

// MUnlock write-unlocks the mempool lock.
func MUnlock(mu *sync.RWMutex) {
	h := mpHeld
	mpHeld = heldState{}
	mu.Unlock()
	if !h.since.IsZero() {
		Record("L.mp.hold    "+h.name, time.Since(h.since))
	}
}

// MRLock read-locks the mempool lock, recording the wait.
func MRLock(mu *sync.RWMutex) {
	name := callerName(2)
	t := time.Now()
	mu.RLock()
	Record("L.mp.rwait   "+name, time.Since(t))
}
