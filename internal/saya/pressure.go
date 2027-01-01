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
	Some      float64 // any resource: this much of "some" — excessive: no tuning; memory: reduce concurrency
	Full      float64 // any resource: this much of "full" — excessive: no tuning; memory: reduce concurrency
	CritFull  float64 // memory: this much of "full" — critical when held for CritTicks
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
	Excessive bool // the computer is stalling badly: tuning does not start
	Short     bool // programs are stuck waiting for memory: an idle model goes, if it is not the only one
	Critical  bool // this reading is critical; held for CritTicks it refuses allocations
}

// stallsNow says what the readings mean, against the current limits. Only
// memory stalls cost a model or refuse one: unloading gives back memory, not
// disk or processor time, and loading a model keeps the disk busy by itself.
// A stall is a program that waits for memory, so memory that is merely full,
// such as with a large model, is none.
func stallsNow(p monitor.Pressure) Stalls {
	l := pressureLimits
	return Stalls{
		Memory:    p.Memory.SomeAvg10 >= l.MemSome || p.Memory.FullAvg10 >= l.MemFull,
		Disk:      p.IO.SomeAvg10 >= l.IOSome || p.IO.FullAvg10 >= l.IOFull,
		Excessive: anyAtLeast(p, l.Some, l.Full),
		Short:     p.Memory.SomeAvg10 >= l.Some || p.Memory.FullAvg10 >= l.Full,
		Critical:  p.Memory.FullAvg10 >= l.CritFull,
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
