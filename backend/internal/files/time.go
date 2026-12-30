package files

import "time"

// Disks round times down: NTFS to 100 ns, UDF to 1 µs, exFAT to 10 ms, servers and old ext to 1 s and FAT to 2 s.
// FAT and exFAT begin in 1980, FAT in local time.
func SameTime(source, target int64) bool {
	if source == target {
		return true
	}
	first := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
	if source < target && time.Unix(0, target).Sub(first).Abs() <= 14*time.Hour {
		return true
	}
	stamp := time.Unix(0, source)
	for _, unit := range []time.Duration{100, time.Microsecond, 10 * time.Millisecond, time.Second, 2 * time.Second} {
		if stamp.Truncate(unit).UnixNano() == target {
			return true
		}
	}
	return false
}

func EqualTime(a, b int64) bool {
	return SameTime(a, b) || SameTime(b, a)
}
