// Package livetransfer is Relyper-owned (not part of upstream Backrest): it
// adds live transfer figures to a running backup.
//
// restic's own status line only says how much it has read and processed.
// When the storage is the bottleneck (a slow FTP server, a hung upload),
// those numbers stand still and nobody can tell a slow upload from a dead
// one. The Meter therefore also measures what really leaves the machine:
// the bytes the storage server has acknowledged on the TCP connections of
// the restic process and its helpers (rclone, ssh). That works on Linux
// (the Docker image); elsewhere the sent bytes are reported as unknown,
// never guessed.
package livetransfer

import (
	"sync"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/pkg/restic"
)

// Window is the time span the rates are averaged over.
const Window = 10 * time.Second

// SampleInterval is how often the sockets are read.
const SampleInterval = time.Second

type point struct {
	at time.Time
	n  int64
}

// Stats is one reading of the meter.
type Stats struct {
	// ProcessRate is restic's read/processing speed in bytes per second.
	ProcessRate float64
	// SentKnown says whether Sent, SentRate and SentIdle were measured.
	SentKnown bool
	// Sent is the number of bytes the storage has received so far.
	Sent int64
	// SentRate is the upload speed in bytes per second.
	SentRate float64
	// SentIdle is how long nothing was sent (0 while data flows).
	SentIdle time.Duration
}

// Meter measures one backup. The zero value is not usable; call New.
type Meter struct {
	now    func() time.Time
	sample func(pid int) (map[uint64]uint64, error)

	mu        sync.Mutex
	start     time.Time
	sockets   map[uint64]uint64 // per socket inode: bytes acknowledged
	closed    int64             // bytes of sockets that are gone
	sentKnown bool
	sent      []point
	processed []point
	lastGrow  time.Time

	stopOnce sync.Once
	stop     chan struct{}
}

// New returns a meter that has not started sampling yet.
func New() *Meter {
	return newMeter(time.Now, treeSentBytes)
}

func newMeter(now func() time.Time, sample func(int) (map[uint64]uint64, error)) *Meter {
	t := now()
	return &Meter{
		now:      now,
		sample:   sample,
		start:    t,
		sockets:  map[uint64]uint64{},
		lastGrow: t,
		stop:     make(chan struct{}),
	}
}

// Attach starts sampling the sockets of the process pid and its children
// every SampleInterval until Stop. Meant as restic.WithStartHook callback.
func (m *Meter) Attach(pid int) {
	m.Sample(pid)
	go func() {
		t := time.NewTicker(SampleInterval)
		defer t.Stop()
		for {
			select {
			case <-m.stop:
				return
			case <-t.C:
				m.Sample(pid)
			}
		}
	}()
}

// Stop ends sampling. Safe to call more than once and without Attach.
func (m *Meter) Stop() {
	m.stopOnce.Do(func() { close(m.stop) })
}

// Sample reads the sockets once. If reading fails the sent bytes become
// unknown rather than wrong.
func (m *Meter) Sample(pid int) {
	cur, err := m.sample(pid)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.sentKnown = false
		return
	}
	// A socket that disappeared has sent its last known count for good.
	for ino, n := range m.sockets {
		if _, ok := cur[ino]; !ok {
			m.closed += int64(n)
			delete(m.sockets, ino)
		}
	}
	for ino, n := range cur {
		if n >= m.sockets[ino] {
			m.sockets[ino] = n
		}
	}
	total := m.closed
	for _, n := range m.sockets {
		total += int64(n)
	}
	now := m.now()
	if len(m.sent) == 0 || total > m.sent[len(m.sent)-1].n {
		m.lastGrow = now
	}
	m.sentKnown = true
	m.sent = appendPoint(m.sent, point{now, total})
}

// Processed records restic's bytes_done from a status message.
func (m *Meter) Processed(bytesDone int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.processed = appendPoint(m.processed, point{m.now(), bytesDone})
}

// Stats returns the current figures.
func (m *Meter) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	s := Stats{ProcessRate: rate(m.processed, now)}
	if m.sentKnown && len(m.sent) > 0 {
		s.SentKnown = true
		s.Sent = m.sent[len(m.sent)-1].n
		s.SentRate = rate(m.sent, now)
		if idle := now.Sub(m.lastGrow); idle >= 2*SampleInterval {
			s.SentIdle = idle
		}
	}
	return s
}

// SentBytes returns the bytes sent so far, or -1 when unknown. The stall
// watch counts a growing value as progress.
func (m *Meter) SentBytes() int64 {
	s := m.Stats()
	if !s.SentKnown {
		return -1
	}
	return s.Sent
}

// Fill copies restic's time figures and the meter's figures into a status
// entry before it is sent to the UI.
func Fill(st *v1.BackupProgressStatusEntry, entry *restic.BackupProgressEntry, s Stats) {
	if st == nil {
		return
	}
	if entry != nil {
		st.SecondsElapsed = entry.SecondsElapsed
		st.SecondsRemaining = entry.SecondsRemaining
	}
	st.BytesDoneRate = s.ProcessRate
	if s.SentKnown {
		sent := s.Sent
		st.BytesSent = &sent
		st.BytesSentRate = s.SentRate
		st.SentIdleSeconds = int64(s.SentIdle / time.Second)
	}
}

// appendPoint keeps the points of the last Window plus one older point, so
// a rate can always be taken over the whole window.
func appendPoint(ps []point, p point) []point {
	ps = append(ps, p)
	cut := 0
	for cut+1 < len(ps) && p.at.Sub(ps[cut+1].at) >= Window {
		cut++
	}
	return ps[cut:]
}

// rate is the growth per second between the oldest kept point and now. The
// time since the newest point counts too, so a value that stopped growing
// lets the rate fall towards zero instead of freezing.
func rate(ps []point, now time.Time) float64 {
	if len(ps) < 2 {
		return 0
	}
	first, last := ps[0], ps[len(ps)-1]
	dt := now.Sub(first.at).Seconds()
	if dt <= 0 || last.n <= first.n {
		return 0
	}
	return float64(last.n-first.n) / dt
}
