package main

import (
	"testing"
	"time"
)

func TestWaitForLock(t *testing.T) {
	// A lock that is free after a number of tries.
	fake := func(after int, tries *int) func() bool {
		return func() bool { *tries++; return *tries > after }
	}
	cases := []struct {
		name    string
		after   int
		wait    time.Duration
		took    bool
		said    int
		atLeast int
	}{
		{"free at once", 0, time.Minute, true, 0, 1},
		{"taken, no wait", 5, 0, false, 0, 1},
		{"freed while waiting", 3, time.Minute, true, 1, 4},
		{"never freed", 1 << 30, 20 * time.Millisecond, false, 1, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tries, said := 0, 0
			took := waitForLock(fake(c.after, &tries), c.wait, time.Millisecond, func() { said++ })
			if took != c.took || said != c.said || tries < c.atLeast {
				t.Fatalf("took %v, said %d times, tried %d times; want %v, %d, at least %d", took, said, tries, c.took, c.said, c.atLeast)
			}
		})
	}
}

func TestAfterUpdateIsReadOnce(t *testing.T) {
	t.Setenv("SAYA_UPDATED", "1")
	if !afterUpdate() {
		t.Fatal("the marker was not seen")
	}
	if afterUpdate() {
		t.Fatal("the marker stays for the programs Saya starts")
	}
}
