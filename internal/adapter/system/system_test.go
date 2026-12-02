package system

import (
	"testing"
	"time"
)

func TestSystem(t *testing.T) {
	t.Run("given the wall clock when reading then it is now", func(t *testing.T) {
		if d := time.Since(Clock{}.Now()); d < 0 || d > time.Second {
			t.Errorf("clock off by %v", d)
		}
	})
	t.Run("given two ids when generating then they are distinct version 7 uuids", func(t *testing.T) {
		a, b := IDs{}.NewID(), IDs{}.NewID()
		if a == b || a.String()[14] != '7' {
			t.Errorf("ids = %s, %s", a, b)
		}
	})
}
