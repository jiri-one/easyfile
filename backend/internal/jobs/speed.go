package jobs

import "time"

// meter averages the last five seconds, so that the remaining time does not jump about.
type meter struct {
	start, last time.Time
	bytes       int64
	average     float64
}

func (m *meter) reset() {
	now := time.Now()
	*m = meter{start: now, last: now}
}

func (m *meter) add(bytes int64) (speed int64, due bool) {
	m.bytes += bytes
	now := time.Now()
	elapsed := now.Sub(m.last)
	if elapsed < time.Second/4 {
		return 0, false
	}
	window := min(now.Sub(m.start), 5*time.Second)
	share := min(1, elapsed.Seconds()/window.Seconds())
	m.average += share * (float64(m.bytes)/elapsed.Seconds() - m.average)
	m.last, m.bytes = now, 0
	return int64(m.average), true
}
