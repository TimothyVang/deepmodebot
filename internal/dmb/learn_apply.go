package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const learnBegin string = "<!-- deepmodebot-lessons:begin (written by dmb lessons; undo with `dmb lessons undo`) -->"

const learnEnd string = "<!-- deepmodebot-lessons:end -->"

const learnBlockMax int64 = 12

type LearnCard struct {
	ID       int64    `json:"id,required"`
	Text     string   `json:"text,required"`
	Triggers []string `json:"triggers,required"`
	Scope    string   `json:"scope,required"`
	Written  bool     `json:"written,required"`
}

type LearnCards struct {
	Lessons []LearnCard `json:"lessons"`
}

func learnUserRules(h *Host) string {
	chosen := learnConfig(h).Rules
	if chosen == "" {
		return nativeJoin(homeDir(h), ".omp/agent/AGENTS.md")
	}
	return chosen
}

// Puts the block into a rule file, or takes it out when there are no lines. None means the file has a broken block.
func learnBlockInto(old string, lines []string) *string {
	var block string
	if len(lines) == 0 {
		block = ""
	} else {
		block = learnBegin + "\n## Lessons from earlier chats\n\n" + strings.Join(lines, "\n") + "\n" + learnEnd + "\n"
	}
	begin, ok := rt.Find(old, learnBegin)
	if !ok {
		begin = len(old)
	}
	end, ok2 := rt.Find(old, learnEnd)
	if !ok2 {
		end = len(old)
	}
	if begin == len(old) && end == len(old) {
		if block == "" {
			return new(old)
		}
		var gap string
		if old == "" {
			gap = ""
		} else if strings.HasSuffix(old, "\n") {
			gap = "\n"
		} else {
			gap = "\n\n"
		}
		return new(old + gap + block)
	}
	if end == len(old) || begin > end {
		return nil
	}
	rest := end + len(learnEnd)
	if strings.HasPrefix(old[rest:len(old)], "\r\n") {
		rest += 2
	} else if strings.HasPrefix(old[rest:len(old)], "\n") {
		rest++
	}
	head := old[:begin]
	if block == "" && strings.HasSuffix(head, "\n\n") {
		head = head[:len(head)-1]
	}
	return new(head + block + old[rest:len(old)])
}

func learnBlockWrite(h *Host, path string, lines []string) (bool, error) {
	there, _ := h.Fs.Exists(path)
	if !there && len(lines) == 0 {
		return false, nil
	}
	var old string
	if there {
		v, err := h.Fs.ReadText(path)
		if err != nil {
			return false, DbError{Message: "cannot read " + path}
		}
		old = v
	} else {
		old = ""
	}
	found := learnBlockInto(old, lines)
	if found == nil {
		return false, DbError{Message: path + " has a broken lessons block; nothing was changed"}
	}
	if *found == old {
		return false, nil
	}
	if err := h.Fs.WriteAtomic(path, []byte(*found)); err != nil {
		return false, DbError{Message: "cannot write " + path}
	}
	return true, nil
}

// Rules for every chat. Older rules that needed a stronger fix stay until that fix exists.
func learnWritten(db int) ([][]string, error) {
	v, err := learnRows(db, "SELECT id,text FROM lessons WHERE state='live' ORDER BY always DESC,live_at DESC,id DESC LIMIT ?1", []Param{ParamInteger{learnBlockMax}}, 2)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// Lessons about Deepmode itself that two chats needed, or that the person asked for outright.
func learnRepoLines(db int) ([]string, error) {
	var out []string
	v, err := learnRows(db, "SELECT text FROM lessons l WHERE state='live' AND scope='deepmode' AND (always=1 OR\n        (SELECT count(DISTINCT t.session) FROM evidence e JOIN turns t ON t.id=e.turn_id WHERE e.case_id=l.case_id AND e.kind='struggle')>1)\n        ORDER BY live_at DESC,id DESC LIMIT ?1", []Param{ParamInteger{learnBlockMax}}, 1)
	if err != nil {
		return nil, err
	}
	for _, row := range v {
		out = append(out, "- "+row[0])
	}
	return out, nil
}

// Writes the lesson cards that prompts are matched with, and the block in the person's own rule file.
func learnApply(h *Host, db int) (bool, error) {
	var written rt.Set[string]
	var lines []string
	v, err := learnWritten(db)
	if err != nil {
		return false, err
	}
	for _, row := range v {
		written.Insert(row[0])
		lines = append(lines, "- "+row[1])
	}
	var cards []LearnCard
	v2, err := learnRows(db, "SELECT id,text,triggers,scope FROM lessons WHERE state IN ('live','hint') ORDER BY id", []Param{}, 4)
	if err != nil {
		return false, err
	}
	for _, row2 := range v2 {
		v3, _ := rt.ParseInt(row2[0], int64(math.MaxInt64))
		v5 := row2[1]
		v4, _ := jsonx.Decode[[]string](row2[2])
		cards = append(cards, LearnCard{ID: v3, Text: v5, Triggers: v4, Scope: row2[3], Written: written.Has(row2[0])})
	}
	if err := learnWrite(h, "cards.json", jsonx.Encode(LearnCards{Lessons: cards})); err != nil {
		return false, err
	}
	v3, err := learnBlockWrite(h, learnUserRules(h), lines)
	if err != nil {
		return false, err
	}
	return v3, nil
}

func learnDrop(h *Host, db int, id int64, why string) (bool, error) {
	v, err := learnCount(db, "SELECT count(*) FROM lessons WHERE id=?1 AND state IN ('live','hint','asks','checked','worded','objected','reworded','draft')", []Param{ParamInteger{id}})
	if err != nil {
		return false, err
	}
	if v == 0 {
		return false, nil
	}
	if err := executeBound(db, "UPDATE lessons SET state='off',reason=?2 WHERE id=?1", []Param{ParamInteger{id}, ParamText{why}}); err != nil {
		return false, err
	}
	if _, err := learnApply(h, db); err != nil {
		return false, err
	}
	return true, nil
}

func learnAllow(h *Host, db int, id int64) (bool, error) {
	v, err := learnCount(db, "SELECT count(*) FROM lessons WHERE id=?1 AND state IN ('asks','off')", []Param{ParamInteger{id}})
	if err != nil {
		return false, err
	}
	if v == 0 {
		return false, nil
	}
	if err := executeBound(db, "UPDATE lessons SET state='live',live_at=?2,reason='"+learnAllowed+"' WHERE id=?1", []Param{ParamInteger{id}, ParamText{learnNow(h)}}); err != nil {
		return false, err
	}
	if _, err := learnApply(h, db); err != nil {
		return false, err
	}
	return true, nil
}

const learnAllowed string = "allowed by the user"

const learnRetired string = "did not help"

const learnTrialHours int = 336

const learnTrialReturns int64 = 3

type LearnUse struct {
	Before    int64
	BeforeAll int64
	Since     int64
	SinceAll  int64
}

// Reviewed chats with the struggle and in total. A chat that was already open when the lesson went live never loaded it, so it counts as before.
func learnUse(db int, id int64) (LearnUse, error) {
	v, err := learnRows(db, "WITH chats AS (SELECT session,min(at) AS start FROM turns GROUP BY session HAVING sum(state<>'new')>0),\n        hurt AS (SELECT DISTINCT t.session FROM lessons l JOIN evidence e ON e.case_id=l.case_id AND e.kind='struggle' JOIN turns t ON t.id=e.turn_id WHERE l.id=?1),\n        marked AS (SELECT start>=(SELECT live_at FROM lessons WHERE id=?1) AS later,session IN (SELECT session FROM hurt) AS hit FROM chats)\n        SELECT COALESCE(sum(later=0 AND hit),0),COALESCE(sum(later=0),0),COALESCE(sum(later AND hit),0),COALESCE(sum(later),0) FROM marked", []Param{ParamInteger{id}}, 4)
	if err != nil {
		return LearnUse{}, err
	}
	row := v[0]
	v2, _ := rt.ParseInt(row[0], int64(math.MaxInt64))
	v3, _ := rt.ParseInt(row[1], int64(math.MaxInt64))
	v4, _ := rt.ParseInt(row[2], int64(math.MaxInt64))
	v5, _ := rt.ParseInt(row[3], int64(math.MaxInt64))
	return LearnUse{Before: v2, BeforeAll: v3, Since: v4, SinceAll: v5}, nil
}

// Turns off lessons whose struggle is as common in the chats that had them as it was before. A lesson the person allowed stays.
func learnRetire(h *Host, db int) ([]string, error) {
	var out []string
	v, err := learnRows(db, "SELECT id,text FROM lessons WHERE state IN ('live','hint') AND reason<>?1 AND live_at<=?2 ORDER BY id", []Param{ParamText{learnAllowed}, ParamText{learnAgo(h, learnTrialHours)}}, 2)
	if err != nil {
		return nil, err
	}
	for _, row := range v {
		id, _ := rt.ParseInt(row[0], int64(math.MaxInt64))
		use, err := learnUse(db, id)
		if err != nil {
			return nil, err
		}
		if use.Since < learnTrialReturns || use.Since*use.BeforeAll < use.Before*use.SinceAll {
			continue
		}
		v2, err := learnDrop(h, db, id, learnRetired+": in "+strconv.FormatInt(use.Before, 10)+" of "+strconv.FormatInt(use.BeforeAll, 10)+" chats before, in "+strconv.FormatInt(use.Since, 10)+" of "+strconv.FormatInt(use.SinceAll, 10)+" since")
		if err != nil {
			return nil, err
		}
		if v2 {
			out = append(out, strconv.FormatInt(id, 10)+". "+row[1])
		}
	}
	return out, nil
}
