package main

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type Deployment struct {
	Local GitFixture
	Exe   string
	Seq   int
}

type Approval struct {
	File    string
	Digest  string
	Receipt string
}

func recoveryCommand(h *Host, d *Deployment, args []string, status byte) (string, error) {
	d.Seq++
	id := "recovery-" + strconv.Itoa(d.Seq)
	argv := extended([]string{"verify-control", "run", "--root", ".", "--id", id, "impact", "--", "recovery"}, args)
	r, err := isolatedRun(h, d.Exe, argv, d.Local.Repo, d.Local.Env, 12000000000)
	if err != nil {
		return "", err
	}
	dir := join(d.Local.Repo, ".scratch/evidence/"+id)
	errValue, err := h.Fs.ReadText(join(dir, "stderr.txt"))
	if err != nil {
		return "", Failure{Message: "missing " + id + " stderr"}
	}
	if err := require(r.Status == status, id+": expected "+strconv.Itoa(int(status))+" got "+strconv.Itoa(int(r.Status))+": "+r.Err+" "+errValue); err != nil {
		return "", err
	}
	if status != 0 {
		return errValue, nil
	}
	raw, err := h.Fs.ReadText(join(dir, "stdout.txt"))
	if err != nil {
		return "", Failure{Message: "missing " + id + " stdout"}
	}
	return rt.Trim(raw), nil
}

func approveDeployment(h *Host, d *Deployment, next, initial string) (Approval, error) {
	for _, file := range []string{"live.bin", "old.bin"} {
		path := join(d.Local.Repo, file)
		if initial == "" {
			if err := h.Fs.Write(path, []byte{65, 0, 255, 1}); err != nil {
				return Approval{}, err
			}
		} else if err := h.Fs.WriteText(path, initial); err != nil {
			return Approval{}, err
		}
	}
	if err := h.Fs.WriteText(join(d.Local.Repo, "new.bin"), next); err != nil {
		return Approval{}, err
	}
	file2 := "approval-" + strconv.Itoa(d.Seq) + ".json"
	expiry := h.Clock.Wall().Ns/1000000000 + 90
	digest, err := recoveryCommand(h, d, []string{"approve", "--target", "live.bin", "--rollback", "old.bin", "--deploy", "new.bin", "--probe", "health" + sys.ExeSuffix, "--output", file2, "--expires", strconv.FormatInt(expiry, 10), "--duration", "1", "--interval", "2", "--threshold", "5", "--baseline-max", "2"}, 0)
	if err != nil {
		return Approval{}, err
	}
	bytesValue, err := h.Fs.Read(join(d.Local.Repo, file2))
	if err != nil {
		return Approval{}, err
	}
	if err := require(hex.EncodeToString(rt.SHA256(bytesValue)) == digest, "approval file digest mismatch"); err != nil {
		return Approval{}, err
	}
	receipt := join(d.Local.Repo, "live.bin.recovery-"+digest+".json")
	return Approval{File: file2, Digest: digest, Receipt: receipt}, nil
}

func deploy(h *Host, d *Deployment, a Approval, status byte, wrong bool) (string, error) {
	var digest string
	if wrong {
		digest = strings.Repeat("0", 64)
	} else {
		digest = a.Digest
	}
	v, err := recoveryCommand(h, d, []string{"run", "--approval", a.File, "--digest", digest}, status)
	if err != nil {
		return "", err
	}
	return v, nil
}

func targetIs(h *Host, d Deployment, text string) error {
	data, err := h.Fs.Read(join(d.Local.Repo, "live.bin"))
	if err != nil {
		return err
	}
	var expected string
	if text == "" {
		expected = "4100ff01"
	} else {
		expected = hex.EncodeToString([]byte(text))
	}
	if err := require(hex.EncodeToString(data) == expected, "unexpected deployed bytes"); err != nil {
		return err
	}
	return nil
}

func healthSuite(h *Host, pair Pair, home, program string) error {
	local, err := boardFixture(h, home, "deployment")
	if err != nil {
		return err
	}
	if err := stageWorker(h, program, join(local.Repo, "health"+sys.ExeSuffix)); err != nil {
		return err
	}
	d := Deployment{Local: local, Exe: pair.Candidate}
	regression, err := approveDeployment(h, &d, "X", "")
	if err != nil {
		return err
	}
	v, err := deploy(h, &d, regression, 2, true)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v, "digest mismatch"), "invalid digest accepted"); err != nil {
		return err
	}
	v2, err := h.Fs.Exists(regression.Receipt)
	if err != nil {
		return err
	}
	if err := require(!v2, "invalid approval consumed"); err != nil {
		return err
	}
	v3, err := deploy(h, &d, regression, 0, false)
	if err != nil {
		return err
	}
	rolled, err := parse(v3)
	if err != nil {
		return err
	}
	v4, err := field(rolled, "state")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsString(), new("rolled_back")), "expected rollback"); err != nil {
		return err
	}
	v5, err := field(rolled, "baseline")
	if err != nil {
		return err
	}
	ok := rt.Equal(v5.AsFloat(), new(float64(1.0)))
	if ok {
		v6, err := field(rolled, "observed")
		if err != nil {
			return err
		}
		ok = rt.Equal(v6.AsFloat(), new(float64(6.0)))
	}
	if err := require(ok, "wrong probe readings"); err != nil {
		return err
	}
	if err := targetIs(h, d, ""); err != nil {
		return err
	}
	if _, err := deploy(h, &d, regression, 2, false); err != nil {
		return err
	}
	v7, err := readSnapshot(h, regression.Receipt)
	if err != nil {
		return err
	}
	if err := require(equivalent(v7, rolled), "replay changed receipt"); err != nil {
		return err
	}
	healthy, err := approveDeployment(h, &d, "OK", "")
	if err != nil {
		return err
	}
	start := h.Clock.Now()
	v8, err := deploy(h, &d, healthy, 0, false)
	if err != nil {
		return err
	}
	v9, err := parse(v8)
	if err != nil {
		return err
	}
	v10, err := field(v9, "state")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v10.AsString(), new("healthy")), "healthy deployment rejected"); err != nil {
		return err
	}
	if err := require(h.Clock.Now()-start >= 1000000000, "monitor ended early"); err != nil {
		return err
	}
	if err := targetIs(h, d, "OK"); err != nil {
		return err
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "E", B: "probe failed"}, rt.Tuple2[string, string]{A: "X", B: "baseline is not healthy"}, rt.Tuple2[string, string]{A: "B", B: "finite number"}} {
		blocked, err := approveDeployment(h, &d, "new", item.A)
		if err != nil {
			return err
		}
		v11, err := deploy(h, &d, blocked, 2, false)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v11, item.B), "missing "+item.B); err != nil {
			return err
		}
		if err := targetIs(h, d, item.A); err != nil {
			return err
		}
		v12, err := readSnapshot(h, blocked.Receipt)
		if err != nil {
			return err
		}
		v13, err := field(v12, "failed_phase")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v13.AsString(), new("started")), "wrong failure phase"); err != nil {
			return err
		}
	}
	stale, err := approveDeployment(h, &d, "X", "")
	if err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(d.Local.Repo, "new.bin"), "different"); err != nil {
		return err
	}
	v11, err := deploy(h, &d, stale, 2, false)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v11, "deploy drifted"), "deployment drift missed"); err != nil {
		return err
	}
	if err := targetIs(h, d, ""); err != nil {
		return err
	}
	changed, err := approveDeployment(h, &d, "T", "")
	if err != nil {
		return err
	}
	v12, err := deploy(h, &d, changed, 2, false)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v12, "rollback drifted"), "rollback drift missed"); err != nil {
		return err
	}
	v13, err := readSnapshot(h, changed.Receipt)
	if err != nil {
		return err
	}
	v14, err := field(v13, "failed_phase")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v14.AsString(), new("monitoring")), "expected monitoring failure"); err != nil {
		return err
	}
	if err := targetIs(h, d, "T"); err != nil {
		return err
	}
	locked, err := approveDeployment(h, &d, "X", "")
	if err != nil {
		return err
	}
	if err := h.Fs.CreateDir(join(d.Local.Repo, "live.bin.recovery-lock")); err != nil {
		return err
	}
	v15, err := deploy(h, &d, locked, 2, false)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v15, "target lock"), "target lock ignored"); err != nil {
		return err
	}
	v16, err := h.Fs.Exists(locked.Receipt)
	if err != nil {
		return err
	}
	if err := require(!v16, "locked approval consumed"); err != nil {
		return err
	}
	if err := targetIs(h, d, ""); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: recovery approvals, health checks and binary rollback\n")); err != nil {
		return err
	}
	return nil
}

func health(h *Host, args []string) byte {
	if len(args) != 1 {
		return 1
	}
	data, err := h.Fs.Read(args[0])
	if err != nil {
		return 1
	}
	var first byte
	if len(data) == 0 {
		first = 0
	} else {
		first = data[0]
	}
	switch first {
	case 69:
		return 2
	case 66:
		if err := h.Stdio.Write([]byte("{\"value\":true}\n")); err != nil {
			return 4
		}
	case 84:
		if err := h.Fs.WriteText("old.bin", "changed"); err != nil {
			return 3
		}
		if err := h.Stdio.Write([]byte("{\"value\":10}\n")); err != nil {
			return 4
		}
	case 88:
		if err := h.Stdio.Write([]byte("{\"value\":6}\n")); err != nil {
			return 4
		}
	default:
		if err := h.Stdio.Write([]byte("{\"value\":1}\n")); err != nil {
			return 4
		}
	}
	return 0
}
