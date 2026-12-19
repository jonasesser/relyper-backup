// Relyper-owned file (not part of upstream Backrest).

package livetransfer

import (
	"errors"
	"math"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/pkg/restic"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }
func near(got, want float64) bool        { return math.Abs(got-want) < want*0.02+1 }
func sampler(m *map[uint64]uint64, err *error) func(int) (map[uint64]uint64, error) {
	return func(int) (map[uint64]uint64, error) {
		if *err != nil {
			return nil, *err
		}
		cp := map[uint64]uint64{}
		for k, v := range *m {
			cp[k] = v
		}
		return cp, nil
	}
}

func TestSentRateAndClosedSockets(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	socks := map[uint64]uint64{}
	var err error
	m := newMeter(clk.now, sampler(&socks, &err))

	// 1 MB/s for 15 s over two data connections; the first one closes.
	for i := 1; i <= 15; i++ {
		clk.add(time.Second)
		if i <= 8 {
			socks[1] = uint64(i) * 1_000_000
		} else {
			delete(socks, 1)
			socks[2] = uint64(i-8) * 1_000_000
		}
		m.Sample(42)
	}
	s := m.Stats()
	if !s.SentKnown || s.Sent != 15_000_000 {
		t.Fatalf("sent = %d known=%v, want 15 MB", s.Sent, s.SentKnown)
	}
	if !near(s.SentRate, 1_000_000) {
		t.Fatalf("rate = %f, want ~1 MB/s", s.SentRate)
	}
	if s.SentIdle != 0 {
		t.Fatalf("idle = %v while sending", s.SentIdle)
	}

	// Nothing more is sent: the rate falls and idle time grows.
	for i := 0; i < 30; i++ {
		clk.add(time.Second)
		m.Sample(42)
	}
	s = m.Stats()
	if s.SentRate != 0 || s.SentIdle != 30*time.Second || s.Sent != 15_000_000 {
		t.Fatalf("after stop: rate=%f idle=%v sent=%d", s.SentRate, s.SentIdle, s.Sent)
	}
	if m.SentBytes() != 15_000_000 {
		t.Fatalf("SentBytes = %d", m.SentBytes())
	}
}

func TestUnknownWhenSamplingFails(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	socks := map[uint64]uint64{}
	err := errors.New("no sock_diag")
	m := newMeter(clk.now, sampler(&socks, &err))
	m.Sample(1)
	if s := m.Stats(); s.SentKnown {
		t.Fatalf("expected unknown, got %+v", s)
	}
	if m.SentBytes() != -1 {
		t.Fatalf("SentBytes = %d, want -1", m.SentBytes())
	}
	st := &v1.BackupProgressStatusEntry{}
	Fill(st, &restic.BackupProgressEntry{SecondsElapsed: 5, SecondsRemaining: 7}, m.Stats())
	if st.BytesSent != nil || st.SecondsElapsed != 5 || st.SecondsRemaining != 7 {
		t.Fatalf("fill: %+v", st)
	}
}

func TestProcessRate(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	socks := map[uint64]uint64{}
	var err error
	m := newMeter(clk.now, sampler(&socks, &err))
	for i := 0; i <= 20; i++ {
		m.Processed(int64(i) * 500_000) // 2 messages per second
		clk.add(500 * time.Millisecond)
	}
	clk.add(-500 * time.Millisecond)
	if r := m.Stats().ProcessRate; !near(r, 1_000_000) {
		t.Fatalf("process rate = %f", r)
	}
	st := &v1.BackupProgressStatusEntry{}
	socks[9] = 123
	m.Sample(1)
	Fill(st, nil, m.Stats())
	if st.BytesSent == nil || *st.BytesSent != 123 || st.BytesDoneRate == 0 {
		t.Fatalf("fill: %+v", st)
	}
}
