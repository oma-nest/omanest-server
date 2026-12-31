package reporting245

import (
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"
)

var (
	a      = scope{"h1", "d1", "c1"}
	others = []scope{{"h1", "d1", "c2"}, {"h1", "d2", "c1"}, {"h2", "d1", "c1"}}
	k      = key{a, "r1"}
	day    = bucket{a, "2026-01-01"}
	base   = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).Unix()
	first  = interval{"u1", 2, base, base + 60, 45}
)

func fixture() *model {
	m := &model{zone: time.UTC, usage: map[bucket][]interval{}, desired: map[scope]int64{a: 7}, requests: map[key]request{}}
	for _, s := range others {
		m.desired[s] = 7
	}
	m.sample(base+120, true)
	return m
}

func require(t *testing.T, ok bool) {
	t.Helper()
	if !ok {
		t.Fatal("expected success")
	}
}

// Snapshot all state, including row contents and desired revisions.
func unchanged(t *testing.T, m *model, want bool, op func() bool) {
	t.Helper()
	before := *m
	before.requests = maps.Clone(m.requests)
	before.desired = maps.Clone(m.desired)
	before.usage = maps.Clone(m.usage)
	for b, rows := range before.usage {
		before.usage[b] = slices.Clone(rows)
	}
	if op() != want || !reflect.DeepEqual(before, *m) {
		t.Fatalf("expected result %v and unchanged state", want)
	}
}

func TestRetryAndIsolation(t *testing.T) {
	m := fixture()
	require(t, m.upload(day, first, true))
	require(t, m.upload(day, interval{"u2", 1, base - 60, base, 60}, true))
	require(t, m.upload(day, interval{"u3", 3, base + 60, base + 120, 0}, true))
	unchanged(t, m, true, func() bool { return m.upload(day, first, true) })
	for _, s := range others {
		b := bucket{s, day.day}
		require(t, m.total(b) == 0 && m.upload(b, first, true) && m.total(b) == 45)
	}
	prev := bucket{a, "2025-12-31"}
	require(t, m.upload(prev, interval{"u1", 2, base - 86400, base - 86340, 10}, true))
	require(t, m.total(prev) == 10 && m.total(day) == 105)
}

func TestRejectUpload(t *testing.T) {
	m := fixture()
	require(t, m.upload(day, first, true))
	for n, i := range []interval{
		// ID, sequence, both, and altered retry.
		{"u1", 1, base - 1, base, 1}, {"u2", 2, base - 1, base, 1}, {"u1", 2, base - 1, base, 1}, {"u1", 2, base, base + 60, 44},
		// Equal, contained, containing, left and right overlaps.
		{"u2", 1, base, base + 60, 45}, {"u2", 1, base + 1, base + 59, 1}, {"u2", 1, base - 1, base + 61, 1},
		{"u2", 1, base - 1, base + 1, 1}, {"u2", 1, base + 59, base + 61, 1},
		// Keys, ranges and active seconds.
		{"", 1, base - 1, base, 1}, {"u2", 0, base - 1, base, 1}, {"u2", -1, base - 1, base, 1},
		{"u2", 1, base, base, 0}, {"u2", 1, base, base - 1, 0}, {"u2", 1, base - 1, base, -1}, {"u2", 1, base - 1, base, 2},
		{"u2", 1, base + 60, base + 121, 1},
		{"u2", 1, base - 43201, base - 43199, 1},
	} {
		t.Logf("case %d", n)
		unchanged(t, m, false, func() bool { return m.upload(day, i, true) })
	}
	for _, b := range []bucket{
		{a, ""}, {a, "2026-02-30"}, {a, "2025-12-31"},
		{scope{"", "d1", "c1"}, day.day},
		{scope{"h1", "", "c1"}, day.day},
		{scope{"h1", "d1", ""}, day.day},
	} {
		unchanged(t, m, false, func() bool { return m.upload(b, first, true) })
	}
	unchanged(t, m, false, func() bool { return m.upload(day, first, false) })
	require(t, m.total(day) == 45)
}

func TestCivilDays(t *testing.T) {
	z, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	m := fixture()
	m.zone = z
	for _, tc := range []struct {
		date  string
		hours int64
	}{{"2026-03-08", 23}, {"2026-11-01", 25}} {
		start, err := time.ParseInLocation(time.DateOnly, tc.date, z)
		if err != nil {
			t.Fatal(err)
		}
		b := bucket{a, tc.date}
		end := start.Unix() + tc.hours*3600
		m.sample(end+2, true)
		bad := interval{"u1", 1, start.Unix(), end + 1, 1}
		unchanged(t, m, false, func() bool { return m.upload(b, bad, true) })
		require(t, m.upload(b, interval{"u1", 1, start.Unix(), end, tc.hours * 3600}, true))
		require(t, m.total(b) == tc.hours*3600)
	}
}

func TestDecisions(t *testing.T) {
	for _, result := range []outcome{approve, decline} {
		m := fixture()
		for _, v := range []int{-1, 0, 31} {
			unchanged(t, m, false, func() bool { return m.ask(k, v) })
		}
		unchanged(t, m, false, func() bool { return m.ask(key{a, ""}, 15) })
		require(t, m.ask(k, 30))
		r, ok := m.observe(k)
		require(t, ok && r.result == pending && r.minutes == 30 && r.revision == 1 && r.expires == m.now+3600 && !r.acknowledged)
		unchanged(t, m, false, func() bool { return m.ask(k, 15) })
		unchanged(t, m, false, func() bool { return m.ack(a, r.decision) })
		for _, s := range others {
			other := key{s, k.id}
			_, ok := m.observe(other)
			if ok {
				t.Fatal("foreign read")
			}
			unchanged(t, m, false, func() bool { return m.decide(other, 1, 7, result) })
			require(t, m.ask(other, 15))
		}
		unchanged(t, m, false, func() bool { return m.decide(k, 0, 7, result) })
		unchanged(t, m, false, func() bool { return m.decide(k, 1, 6, result) })
		unchanged(t, m, false, func() bool { return m.decide(k, 1, 7, 3) })
		require(t, m.decide(k, 1, 7, result))
		d := decision{k, 2, 7, r.expires, result}
		got, ok := m.observe(k)
		require(t, ok && got.decision == d && !got.acknowledged)
		for _, s := range others {
			unchanged(t, m, false, func() bool { return m.ack(s, d) })
			sibling, ok := m.observe(key{s, k.id})
			require(t, ok && sibling.result == pending && !sibling.acknowledged)
		}
		unchanged(t, m, false, func() bool { return m.decide(k, 1, 7, result) })
		unchanged(t, m, false, func() bool { return m.decide(k, 2, 7, 3-result) })
		before := maps.Clone(m.desired)
		require(t, m.ack(a, d))
		require(t, maps.Equal(before, m.desired))
		got, ok = m.observe(k)
		require(t, ok && got.acknowledged && m.desired[a] == 7)
		unchanged(t, m, true, func() bool { return m.ack(a, d) })
		for _, edit := range []func(*decision){
			func(x *decision) { x.id = "r2" },
			func(x *decision) { x.revision-- },
			func(x *decision) { x.desired++ },
			func(x *decision) { x.expires++ },
			func(x *decision) { x.result = 3 - result },
		} {
			bad := d
			edit(&bad)
			unchanged(t, m, false, func() bool { return m.ack(a, bad) })
		}
	}
}

func TestFences(t *testing.T) {
	for _, reason := range []string{"expired", "changed", "uncertain", "rollback"} {
		t.Run(reason, func(t *testing.T) {
			m := fixture()
			p := key{a, "r2"}
			require(t, m.ask(k, 15) && m.ask(p, 15) && m.decide(k, 1, 7, approve))
			r, ok := m.observe(k)
			require(t, ok)
			switch reason {
			case "expired":
				m.sample(r.expires, true)
			case "changed":
				m.desired[a]++
			case "uncertain":
				m.sample(m.now, false)
			case "rollback":
				m.sample(m.now-2, true)
				m.sample(m.now-1, true)
			}
			if reason == "uncertain" || reason == "rollback" {
				unchanged(t, m, false, func() bool { return m.upload(day, first, true) })
				unchanged(t, m, false, func() bool { return m.ask(key{a, "r3"}, 15) })
			}
			for _, id := range []key{k, p} {
				unchanged(t, m, false, func() bool { x, ok := m.observe(id); return ok || x != (request{}) })
			}
			unchanged(t, m, false, func() bool { return m.decide(p, 1, m.desired[a], approve) })
			unchanged(t, m, false, func() bool { return m.ack(a, r.decision) })
		})
	}
}

func TestDuplicateACKFences(t *testing.T) {
	for _, expired := range []bool{true, false} {
		m := fixture()
		require(t, m.ask(k, 1))
		m.sample(m.now+3599, true)
		require(t, m.decide(k, 1, 7, approve))
		r, ok := m.observe(k)
		require(t, ok && r.expires == m.now+1 && m.ack(a, r.decision))
		if expired {
			m.sample(r.expires, true)
		} else {
			m.desired[a]++
		}
		unchanged(t, m, false, func() bool { return m.ack(a, r.decision) })
		unchanged(t, m, false, func() bool { return m.ask(k, 1) })
	}
}
