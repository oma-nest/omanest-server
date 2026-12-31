package reporting245

import "time"

type scope struct{ household, device, child string }
type bucket struct {
	scope
	day string
}
type interval struct {
	id                       string
	seq, start, end, seconds int64
}
type key struct {
	scope
	id string
}
type outcome int

const (
	pending outcome = iota
	approve
	decline
)

type decision struct {
	key
	revision, desired, expires int64
	result                     outcome
}
type request struct {
	decision
	minutes      int
	acknowledged bool
}
type model struct {
	zone     *time.Location
	now      int64
	trusted  bool
	usage    map[bucket][]interval
	desired  map[scope]int64
	requests map[key]request
}

// Harness inputs only. Membership is a partition check, never authentication.
func (m *model) assigned(s scope) bool {
	return s.household != "" && s.device != "" && s.child != "" && m.desired[s] > 0
}

// Keep the last trusted Unix second even when a later sample fails.
func (m *model) sample(now int64, trusted bool) {
	m.trusted = trusted && now >= m.now && now > 0 && now <= 253402300799 // through UTC year 9999
	if m.trusted {
		m.now = now
	}
}

func (m *model) upload(b bucket, i interval, reliable bool) bool {
	if !m.trusted || !reliable || !m.assigned(b.scope) || i.id == "" || i.seq <= 0 ||
		i.start < 0 || i.start >= i.end || i.end > m.now || i.seconds < 0 || i.seconds > i.end-i.start {
		return false
	}
	// Check both included endpoints in the fixed household zone.
	localDay := func(sec int64) string { return time.Unix(sec, 0).In(m.zone).Format(time.DateOnly) }
	if localDay(i.start) != b.day || localDay(i.end-1) != b.day {
		return false
	}
	for _, old := range m.usage[b] {
		if old.id == i.id || old.seq == i.seq {
			return old == i
		}
		if i.start < old.end && old.start < i.end {
			return false
		}
	}
	m.usage[b] = append(m.usage[b], i)
	return true
}

func (m *model) total(b bucket) int64 {
	var sum int64
	for _, i := range m.usage[b] {
		sum += i.seconds
	}
	return sum
}

func (m *model) ask(k key, minutes int) bool {
	_, exists := m.requests[k]
	if !m.trusted || !m.assigned(k.scope) || k.id == "" || exists || minutes < 1 || minutes > 30 {
		return false
	}
	m.requests[k] = request{decision: decision{k, 1, m.desired[k.scope], m.now + 3600, pending}, minutes: minutes}
	return true
}

// One visibility rule for pending reads, decisions and simulated receipts.
func (m *model) observe(k key) (request, bool) {
	r, ok := m.requests[k]
	if !ok || !m.trusted || m.now >= r.expires || m.desired[k.scope] != r.desired {
		return request{}, false
	}
	return r, true
}

func (m *model) decide(k key, expected, desired int64, result outcome) bool {
	r, ok := m.observe(k)
	if !ok || r.result != pending || expected != r.revision || desired != r.desired || (result != approve && result != decline) {
		return false
	}
	r.revision++
	r.result = result
	m.requests[k] = r
	return true
}

func (m *model) ack(s scope, d decision) bool {
	if s != d.scope {
		return false
	}
	r, ok := m.observe(d.key)
	if !ok || r.result == pending || r.decision != d {
		return false
	}
	r.acknowledged = true
	m.requests[d.key] = r
	return true
}
