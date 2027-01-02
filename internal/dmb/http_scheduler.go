package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func cronField(field string, value int32) bool {
	if field == "*" {
		return true
	}
	for _, piece := range rt.Split(field, ",") {
		part := rt.Trim(piece)
		if strings.HasPrefix(part, "*/") {
			step, err := rt.ParseInt(part[2:len(part)], int32(math.MaxInt32))
			if err != nil {
				continue
			}
			if step > 0 && value%step == 0 {
				return true
			}
		} else {
			v, v2 := rt.Find(part, "-")
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				low, err := rt.ParseInt(part[:result.Value], int32(math.MaxInt32))
				if err != nil {
					continue
				}
				high, err := rt.ParseInt(part[result.Value+1:len(part)], int32(math.MaxInt32))
				if err != nil {
					continue
				}
				if low <= value && value <= high {
					return true
				}
			} else {
				v3, err := rt.ParseInt(part, int32(math.MaxInt32))
				if err != nil {
					v3 = -1
				}
				if v3 == value {
					return true
				}
			}
		}
	}
	return false
}

func cronMatches(expr string, stamp rt.Timestamp) bool {
	fields := rt.Fields(expr)
	if len(fields) != 5 {
		return false
	}
	utc := rt.UTC(stamp)
	var day int32
	subject := rt.DayOfWeek(utc.Date)
	switch subject {
	case rt.Sun:
		day = 0
	case rt.Mon:
		day = 1
	case rt.Tue:
		day = 2
	case rt.Wed:
		day = 3
	case rt.Thu:
		day = 4
	case rt.Fri:
		day = 5
	case rt.Sat:
		day = 6
	}
	return cronField(fields[0], int32(utc.Time.Minute)) && cronField(fields[1], int32(utc.Time.Hour)) && cronField(fields[2], int32(utc.Date.Day)) && cronField(fields[3], int32(utc.Date.Month)) && cronField(fields[4], day)
}

func cronSubmit(h *Host, workers *[]HttpWorker, server StudioMcp, row HttpCron) error {
	prompt := rt.Trim(streamString(row.Payload, []string{"prompt"}))
	if prompt == "" {
		prompt = "Run scheduled Deepmode check: " + row.Name
	}
	model := streamString(row.Payload, []string{"model"})
	thread := row.ThreadID
	if thread == "" {
		v, err := jsonx.Parse(`{"source":"cron"}`)
		if err != nil {
			v = jsonx.Value{}
		}
		opts := HttpCreateThread{AssistantID: row.AssistantID, Harness: row.Harness, Model: model, SandboxTier: "none", Metadata: v}
		created, err := httpStoreThread(h, server, opts, "{\"messages\":[]}")
		if err != nil {
			return err
		}
		doc, err := jsonx.Parse(created.Body)
		if err != nil {
			doc = jsonx.Value{}
		}
		thread = streamString(doc, []string{"thread_id"})
		if thread == "" {
			return DbError{Message: "missing scheduled thread"}
		}
	}
	json := "{\"prompt\":" + jsonx.Encode(prompt) + ",\"model\":" + jsonx.Encode(model) + ",\"harness\":" + jsonx.Encode(row.Harness) + "}"
	v2, err := jsonx.Parse(json)
	if err != nil {
		v2 = jsonx.Value{}
	}
	args := httpRunArgs(thread, v2)
	reply, err := httpSchedule(h, workers, server, thread, args, "async", "", row.CronID)
	if err != nil {
		return err
	}
	if reply.Status != 202 {
		return DbError{Message: reply.Body}
	}
	return nil
}

type StudioScheduler struct {
	Next     int
	Minute   int64
	Launched rt.Set[string]
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *StudioScheduler) SetDefaults() {
	v.Minute = -1
}

func cronDue(clock StudioScheduler, row HttpCron, stamp rt.Timestamp, workers []HttpWorker) bool {
	if !row.Enabled || clock.Launched.Has(row.CronID) || !cronMatches(row.Schedule, stamp) {
		return false
	}
	for i := range len(workers) {
		if workers[i].Cron == row.CronID {
			return false
		}
		if !(row.ThreadID == "") && workers[i].Thread == row.ThreadID {
			return false
		}
	}
	return true
}

func cronTick(h *Host, clock *StudioScheduler, workers *[]HttpWorker, server StudioMcp) {
	now := h.Clock.Now()
	if now < clock.Next {
		return
	}
	clock.Next = now + 30000000000
	stamp := h.Clock.Wall()
	minute := stamp.Ns / 60000000000
	if clock.Minute != minute {
		clock.Launched = rt.Set[string]{}
		clock.Minute = minute
	}
	rows, err := httpSchedules(server.DB)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("Studio schedules: " + failure.Message)
		return
	}
	for _, row := range rows {
		if len(*workers) >= 32 {
			break
		}
		if !cronDue(*clock, row, stamp, *workers) {
			continue
		}
		clock.Launched.Insert(row.CronID)
		if err := cronSubmit(h, workers, server, row); err != nil {
			switch failure := err.(type) {
			case DbError:
				h.Stdio.Eprintln("Studio schedule " + row.CronID + ": " + failure.Message)
			}
		}
	}
}
