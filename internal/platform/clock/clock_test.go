package clock

import (
	"testing"
	"time"
)

func TestRealNowIsUTC(t *testing.T) {
	now := Real{}.Now()
	if now.Location() != time.UTC {
		t.Fatalf("Real.Now() location = %v, want UTC", now.Location())
	}
	if delta := time.Since(now); delta < -time.Minute || delta > time.Minute {
		t.Fatalf("Real.Now() = %v, far from wall clock", now)
	}
}

func TestFakeNowAndAdvance(t *testing.T) {
	zone := time.FixedZone("UTC+2", 2*60*60)
	start := time.Date(2026, 12, 31, 12, 0, 0, 0, zone)
	fake := &Fake{Current: start}

	if got := fake.Now(); !got.Equal(start) || got.Location() != time.UTC {
		t.Fatalf("Fake.Now() = %v (%v), want %v in UTC", got, got.Location(), start)
	}

	fake.Advance(90 * time.Minute)
	want := start.Add(90 * time.Minute)
	if got := fake.Now(); !got.Equal(want) {
		t.Fatalf("after Advance, Now() = %v, want %v", got, want)
	}
}
