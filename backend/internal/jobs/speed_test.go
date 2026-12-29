package jobs

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestSpeedAveragesTheLastSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var m meter
		m.reset()
		run := func(seconds int, blocks ...int64) (low, high int64) {
			low = 1 << 62
			for i := range seconds * 4 {
				time.Sleep(time.Second / 4)
				speed, due := m.add(blocks[i%len(blocks)])
				if !due {
					t.Fatal("no speed after a quarter of a second")
				}
				low, high = min(low, speed), max(high, speed)
			}
			return low, high
		}
		if _, due := m.add(100); due {
			t.Fatal("speed without a measurement")
		}
		if low, high := run(2, 0, 200, 100, 100); low != 400 || high > 600 {
			t.Fatal(low, high)
		}
		if low, high := run(20, 0, 200); low < 360 || high > 440 {
			t.Fatal("uneven blocks make the speed jump", low, high)
		}
		time.Sleep(20 * time.Second)
		if speed, _ := m.add(0); speed != 0 {
			t.Fatal(speed)
		}
		run(15, 1000)
		if low, high := run(1, 1000); low < 3800 || high > 4000 {
			t.Fatal("the speed keeps the past", low, high)
		}
	})
}
