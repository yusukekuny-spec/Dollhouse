package saya

import (
	"dollhouse/engine/internal/monitor"
)

// The kernel's stall numbers decide what Saya does while the computer
// struggles. Every number is a percent of the last ten seconds ("avg10"):
// "some" is the time at least one task waited, "full" the time every
// runnable task waited, which is much worse at a smaller number.
//
// The limits are configurable: change pressureLimits and the responses
// follow. The defaults are numbers a well-running computer never reaches.
type PressureLimits struct {
	MemSome   float64 // memory: at least one task waiting this much — background tuning waits
	MemFull   float64 // memory: every task waiting this much — background tuning waits
	IOSome    float64 // disk: at least one task waiting this much — investigate disk-backed activity
	IOFull    float64 // disk: every task waiting this much — investigate disk-backed activity
	Some      float64 // any resource: this much of "some" — excessive: reduce concurrency
	Full      float64 // any resource: this much of "full" — excessive: reduce concurrency
	CritFull  float64 // any resource: this much of "full" — critical when held for CritTicks
	CritTicks int     // how many readings in a row must hold before critical counts
}

// pressureLimits are the numbers the responses below turn on at. They can be
// changed before the engine runs; tests change them too.
var pressureLimits = PressureLimits{
	MemSome: 10, MemFull: 2,
	IOSome: 10, IOFull: 2,
	Some: 30, Full: 5,
	CritFull: 10, CritTicks: 3,
}

// pressureReading is the seam tests replace: it reads the computer once.
var pressureReading = func() (monitor.Pressure, error) { return monitor.PressureNow() }

// pressureNow reads the computer once. A kernel that reports no pressure is
// read as a computer with none: nothing stalls on a number that is not there.
func pressureNow() monitor.Pressure {
	p, err := pressureReading()
	if err != nil {
		return monitor.Pressure{}
	}
	return p
}

// Stalls is what the current readings mean for what Saya does.
type Stalls struct {
	Memory    bool // background tuning waits until the computer is calm again
	Disk      bool // something is stalling the drive: investigate disk-backed model activity
	Excessive bool // the computer is stalling badly: reduce concurrency
	Critical  bool // this reading is critical; held for CritTicks it refuses allocations
}

// stallsNow says what the readings mean, against the current limits.
func stallsNow(p monitor.Pressure) Stalls {
	l := pressureLimits
	return Stalls{
		Memory:    p.Memory.SomeAvg10 >= l.MemSome || p.Memory.FullAvg10 >= l.MemFull,
		Disk:      p.IO.SomeAvg10 >= l.IOSome || p.IO.FullAvg10 >= l.IOFull,
		Excessive: anyAtLeast(p, l.Some, l.Full),
		Critical:  anyFullAtLeast(p, l.CritFull),
	}
}

func anyAtLeast(p monitor.Pressure, some, full float64) bool {
	for _, r := range [3]monitor.Resource{p.CPU, p.Memory, p.IO} {
		if r.SomeAvg10 >= some || r.FullAvg10 >= full {
			return true
		}
	}
	return false
}

func anyFullAtLeast(p monitor.Pressure, full float64) bool {
	for _, r := range [3]monitor.Resource{p.CPU, p.Memory, p.IO} {
		if r.FullAvg10 >= full {
			return true
		}
	}
	return false
}
