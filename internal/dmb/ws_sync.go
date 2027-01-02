package dmb

import (
	"math"
	"strconv"
)

type WsOpts struct {
	Cmd         string
	DB          *string
	Positionals []string
	AsJSON      bool
	UseGlobal   bool
	Offline     bool
	NoOrca      bool
	ForcePrs    bool
	Fast        bool
	AllRepos    bool
	NoSync      bool
	MaxBytes    int
	Limit       int
	Depth       int
	Days        float64
	Format      string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *WsOpts) SetDefaults() {
	v.MaxBytes = 1400
	v.Limit = 15
	v.Depth = 2
	v.Days = 30.0
	v.Format = "text"
}

type WsStats struct {
	Repo            string  `json:"repo,required"`
	RepoKey         string  `json:"repo_key,required"`
	Checkout        string  `json:"checkout,required"`
	MainCheckout    string  `json:"main_checkout,required"`
	Branch          string  `json:"branch,required"`
	FilesIndexed    int     `json:"files_indexed,required"`
	FilesSkipped    int     `json:"files_skipped,required"`
	FilesFiltered   int     `json:"files_filtered,required"`
	FilesRemoved    int     `json:"files_removed,required"`
	TotalFiles      int     `json:"total_files,required"`
	TotalSymbols    int     `json:"total_symbols,required"`
	WorkspacesCount int     `json:"workspaces_count,required"`
	OrcaUsed        bool    `json:"orca_used,required"`
	PrsCount        int     `json:"prs_count,required"`
	PrsCached       bool    `json:"prs_cached,required"`
	ProjectStates   int     `json:"project_states,required"`
	ElapsedMs       float64 `json:"elapsed_ms,required"`
}

func wsBytes(h *Host, path string) int {
	total := 0
	for _, suffix := range []string{"", "-wal", "-shm"} {
		meta, err := h.Fs.Stat(path + suffix)
		if err != nil {
			continue
		}
		total += meta.Len
	}
	return total
}

func wsKb(h *Host, path string) float64 {
	return math.Round(float64(wsBytes(h, path))/1024.0*100.0) / 100.0
}

func wsOne(kb float64) string {
	n := int(math.Round(kb * 10.0))
	return strconv.Itoa(n/10) + "." + strconv.Itoa(n%10)
}

func wsUpdateCounts(h *Host, db int, repo WsRepo, files WsFiles) error {
	if err := executeBound(db, "UPDATE repos SET file_count=?,symbol_count=?,last_sync_ts=? WHERE repo_key=?", []Param{ParamInteger{int64(files.TotalFiles)}, ParamInteger{int64(files.TotalSymbols)}, ParamReal{wsNow(h)}, ParamText{repo.RepoKey}}); err != nil {
		return err
	}
	return nil
}

func wsSync(h *Host, db int, repo WsRepo, opts WsOpts) (_ WsStats, err error) {
	start := h.Clock.Now()
	// Keep filesystem and subprocess work outside the SQLite write lock.
	trees := wsPrepareWorktrees(h, repo, opts.NoOrca, opts.UseGlobal, opts.Fast)
	index, err := wsPrepareIndex(h, db, repo)
	if err != nil {
		return WsStats{}, err
	}
	prs, err := wsPreparePrs(h, db, repo, opts.Offline, opts.ForcePrs)
	if err != nil {
		return WsStats{}, err
	}
	states := wsScanStates(h, repo.CheckoutRoot)
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return WsStats{}, err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	if err := wsUpsertRepo(h, db, repo, true); err != nil {
		return WsStats{}, err
	}
	f, err := wsApplyIndex(db, repo, index)
	if err != nil {
		return WsStats{}, err
	}
	workspacesCount, orcaUsed, err := wsApplyWorktrees(h, db, repo, trees)
	if err != nil {
		return WsStats{}, err
	}
	prsCount, prsCached, err := wsApplyPrs(db, repo, prs)
	if err != nil {
		return WsStats{}, err
	}
	projectStates, err := wsApplyStates(h, db, repo, states)
	if err != nil {
		return WsStats{}, err
	}
	if err := wsUpdateCounts(h, db, repo, f); err != nil {
		return WsStats{}, err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return WsStats{}, err
	}
	_ = execute(db, "PRAGMA incremental_vacuum")
	v2 := wsDisplay(repo.CheckoutRoot)
	v3 := wsDisplay(repo.MainCheckout)
	var v string
	if repo.CurrentBranch == "" {
		v = "detached"
	} else {
		v = repo.CurrentBranch
	}
	return WsStats{
		Repo:            repo.Name,
		RepoKey:         repo.RepoKey,
		Checkout:        v2,
		MainCheckout:    v3,
		Branch:          v,
		FilesIndexed:    f.FilesIndexed,
		FilesSkipped:    f.FilesSkipped,
		FilesFiltered:   f.FilesFiltered,
		FilesRemoved:    f.FilesRemoved,
		TotalFiles:      f.TotalFiles,
		TotalSymbols:    f.TotalSymbols,
		WorkspacesCount: workspacesCount,
		OrcaUsed:        orcaUsed,
		PrsCount:        prsCount,
		PrsCached:       prsCached,
		ProjectStates:   projectStates,
		ElapsedMs:       math.Round(float64(h.Clock.Now()-start)/100000.0) / 10.0,
	}, nil
}
