package dmb

import (
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LoadTicks struct {
	Idle  int
	Total int
}

func loadLinuxTicks(stat string) *LoadTicks {
	line, ok := rt.At(rt.Lines(stat), 0)
	if !ok {
		return nil
	}
	fields := rt.Fields(line)
	if len(fields) < 6 || fields[0] != "cpu" {
		return nil
	}
	ticks := LoadTicks{Idle: 0, Total: 0}
	end := min(9, len(fields))
	for i := 1; i < end; i++ {
		value, err := rt.ParseCount(fields[i])
		if err != nil {
			return nil
		}
		ticks.Total += value
		if i == 4 || i == 5 {
			ticks.Idle += value
		}
	}
	return new(ticks)
}

func loadTicks(h *Host) *LoadTicks {
	if sys.Target() == sys.Windows {
		idle := rt.Filled[int](1, 0)
		kernel := rt.Filled[int](1, 0)
		user := rt.Filled[int](1, 0)
		if LoadCpuWindows(&idle, &kernel, &user) == 0 {
			return nil
		}
		// Windows counts idle time inside kernel time.
		return new(LoadTicks{Idle: idle[0], Total: kernel[0] + user[0]})
	}
	if sys.Target() == sys.MacOS {
		info := rt.Filled[uint32](4, 0)
		count := rt.Filled[uint32](1, 4)
		if LoadCpuStats(LoadCpuMach(), 3, &info, &count) != 0 {
			return nil
		}
		return new(LoadTicks{Idle: int(info[2]), Total: int(info[0]) + int(info[1]) + int(info[2]) + int(info[3])})
	}
	v, err := h.Fs.ReadText("/proc/stat")
	if err != nil {
		return nil
	}
	return loadLinuxTicks(v)
}

func loadBusyBetween(a, b LoadTicks) float64 {
	if b.Total <= a.Total || b.Idle < a.Idle {
		return 1.0
	}
	total := float64(b.Total - a.Total)
	share := 1.0 - float64(b.Idle-a.Idle)/total
	if share < 0.0 {
		return 0.0
	}
	return share
}

// Share of the processor in use over the next `ms`. A processor that cannot be read counts as fully busy.
func loadBusy(h *Host, ms int64) float64 {
	found := loadTicks(h)
	if found == nil {
		return 1.0
	}
	before := *found
	h.Clock.Sleep(time.Duration(ms) * time.Millisecond)
	found2 := loadTicks(h)
	if found2 == nil {
		return 1.0
	}
	return loadBusyBetween(before, *found2)
}
