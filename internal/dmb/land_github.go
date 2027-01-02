package dmb

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The one GraphQL question that answers everything the queue wants to know about a branch.
const landQuery string = "query($owner:String!,$name:String!,$branch:String!){repository(owner:$owner,name:$name){pullRequests(first:1,states:OPEN,headRefName:$branch,orderBy:{field:CREATED_AT,direction:DESC}){nodes{number url headRefOid baseRefName mergeable isDraft body labels(first:50){nodes{name}} commits(last:1){nodes{commit{statusCheckRollup{contexts(first:100){pageInfo{hasNextPage} nodes{... on CheckRun{name status conclusion databaseId detailsUrl checkSuite{workflowRun{databaseId}}} ... on StatusContext{context state targetUrl}}}}}}} reviewThreads(first:100){pageInfo{hasNextPage} nodes{id isResolved comments(first:1){nodes{path line body authorAssociation author{login __typename}}}}} comments(last:100){nodes{body author{login}}} reviews(last:100){nodes{state body authorAssociation author{login __typename} commit{oid}}}}}}}"

// GitHub refuses a pull request or comment text of more than 65536 characters.
const landLongestText int = 20000

const landMostAttempts int = 4

const landChecks string = "commits/nodes/0/commit/statusCheckRollup/contexts"

// Someone who has to review a commit before it is merged, and the comment that asks them to.
type LandReviewer struct {
	Login string
	Ask   *string
}

type LandGitHub struct {
	Root      string
	Owner     string
	Name      string
	Reviewers []LandReviewer
	// The `gh pr merge` flag that this repository allows.
	Method string
	// Whether the repository has workflows, so that no checks means "not started yet".
	ExpectsChecks bool
}

type LandFailedCheck struct {
	Check int
	Run   int
	What  string
}

type LandFinding interface{ isLandFinding() }

type LandFindingDecided struct{ Verdict LandVerdict }
type LandFindingFailed struct{ Checks []LandFailedCheck }

// The position of the first reviewer who has not looked at this commit.
type LandFindingUnreviewed struct{ At int }

func (LandFindingDecided) isLandFinding()    {}
func (LandFindingFailed) isLandFinding()     {}
func (LandFindingUnreviewed) isLandFinding() {}

type LandAgain int

const (
	LandAgainNow LandAgain = iota
	LandAgainLater
	LandAgainNever
)

var landAgainNames = [...]string{"Now", "Later", "Never"}

func (v LandAgain) String() string      { return "LandAgain." + landAgainNames[v] }
func (v LandAgain) EnumNames() []string { return landAgainNames[:] }

// The value at a `/`-separated path, or null.
func landAt(value jsonx.Value, path string) jsonx.Value {
	var cur jsonx.Value = value
	for _, part := range rt.Split(path, "/") {
		if cur.IsList() {
			items := cur.Items()

			at, err := rt.ParseCount(part)
			if err != nil {
				return jsonx.Value{}
			}
			if at >= len(items) {
				return jsonx.Value{}
			}
			cur = items[at]
		} else {
			v, ok := cur.Get(part)
			if !ok {
				return jsonx.Value{}
			}
			cur = v
		}
	}
	return cur
}

func landNodes(value jsonx.Value, path string) []jsonx.Value {
	var out []jsonx.Value
	if value2 := landAt(value, path); value2.IsList() {
		items := value2.Items()
		for i := range len(items) {
			out = append(out, items[i])
		}
	}
	return out
}

func landText(value jsonx.Value, path string) string {
	if value2 := landAt(value, path); value2.IsString() {
		value3 := value2.Text()
		return value3
	}
	return ""
}

func landTrue(value jsonx.Value, path string) bool {
	return rt.Equal(landAt(value, path), jsonx.Bool(true))
}

func landNumber(value jsonx.Value, path string) *int {
	found := landAt(value, path)
	if found.IsNumber() {
		v, err := rt.ParseCount(found.Encode())
		if err != nil {
			return nil
		}
		return new(v)
	}
	return nil
}

// GitHub names the same bot with and without `[bot]`.
func landSameLogin(a, b string) bool {
	return landPlainLogin(a) == landPlainLogin(b)
}

func landPlainLogin(login string) string {
	plain := rt.AsciiLower(login)
	for strings.HasSuffix(plain, "[bot]") {
		plain = plain[:len(plain)-5]
	}
	return plain
}

// The mark that shows that the reviewers were asked to look at a commit.
func landAsked(head string) string {
	return "<!-- dmb-land " + head + " -->"
}

// Whether the words of this author may stop a merge or reach a worker.
func landTrusted(entry jsonx.Value, reviewers []LandReviewer) bool {
	if ciIn([]string{"OWNER", "MEMBER", "COLLABORATOR"}, landText(entry, "authorAssociation")) || landText(entry, "author/__typename") == "Bot" {
		return true
	}
	login := landText(entry, "author/login")
	for _, reviewer := range reviewers {
		if landSameLogin(reviewer.Login, login) {
			return true
		}
	}
	return false
}

// The reviews that ask for changes on this commit and were not taken back.
func landRefusals(pull jsonx.Value, head string, reviewers []LandReviewer) []string {
	var last rt.Map[string, jsonx.Value]
	for _, review := range landNodes(pull, "reviews/nodes") {
		decides := ciIn([]string{"APPROVED", "CHANGES_REQUESTED", "DISMISSED"}, landText(review, "state"))
		if decides && landText(review, "commit/oid") == head && landTrusted(review, reviewers) {
			last.Insert(landText(review, "author/login"), review)
		}
	}
	var logins []string
	for _, login := range slices.Clone(last.Keys()) {
		logins = append(logins, login)
	}
	rt.Sort(logins)
	var out []string
	for _, login2 := range logins {
		review2, ok := last.Get(login2)
		if !ok {
			continue
		}
		if landText(review2, "state") == "CHANGES_REQUESTED" {
			out = append(out, login2+" asks for changes: "+landText(review2, "body"))
		}
	}
	return out
}

func landOpenFindings(pull jsonx.Value, reviewers []LandReviewer) []string {
	var out []string
	for _, thread := range landNodes(pull, "reviewThreads/nodes") {
		if !rt.Equal(landAt(thread, "isResolved"), jsonx.Bool(false)) {
			continue
		}
		comments := landNodes(thread, "comments/nodes")
		if len(comments) == 0 || !landTrusted(comments[0], reviewers) {
			continue
		}
		line := landAt(comments[0], "line").Encode()
		out = append(out, "Thread "+landText(thread, "id")+", "+landText(comments[0], "path")+":"+line+" "+landText(comments[0], "body"))
	}
	return out
}

func landHowToAnswer(pull jsonx.Value, findings []string) string {
	url := landText(pull, "url")
	all := strings.Join(findings, "\n\n")
	return "open review comments on " + url + "; fix or answer each one and resolve it. A comment that is already dealt with still has to be resolved, or the job comes back.\nAnswer a thread:  gh api graphql -f query='mutation($id:ID!,$body:String!){addPullRequestReviewThreadReply(input:{pullRequestReviewThreadId:$id,body:$body}){comment{id}}}' -f id=THREAD -f body='TEXT'\nResolve a thread: gh api graphql -f query='mutation($id:ID!){resolveReviewThread(input:{threadId:$id}){thread{isResolved}}}' -f id=THREAD\n" + all
}

// What keeps a pull request back before its checks and reviews matter.
// Just after another merge GitHub forgets for a while whether this one conflicts; `tested` says the queue knows.
func landObstacle(pull jsonx.Value, head, trunk string, tested bool) *LandVerdict {
	if landText(pull, "headRefOid") != head {
		return new(LandVerdict(LandVerdictPending{What: "GitHub has not seen the newest commit yet"}))
	}
	if landTrue(pull, "isDraft") {
		return new(LandVerdict(LandVerdictPending{What: "the pull request is a draft"}))
	}
	for _, label := range landNodes(pull, "labels/nodes") {
		if ciIn([]string{"hold", "on hold", "do not merge", "do-not-merge", "needs-human"}, rt.AsciiLower(landText(label, "name"))) {
			return new(LandVerdict(LandVerdictPending{What: "a label holds the pull request"}))
		}
	}
	base := landText(pull, "baseRefName")
	if base != trunk {
		return new(LandVerdict(LandVerdictRejected{Why: "its pull request goes into " + base + " instead of " + trunk + "; change its base"}))
	}
	mergeable := landText(pull, "mergeable")
	if mergeable == "MERGEABLE" || tested && mergeable == "UNKNOWN" {
		return nil
	}
	if mergeable == "CONFLICTING" {
		return new(LandVerdict(LandVerdictConflicts{}))
	}
	return new(LandVerdict(LandVerdictPending{What: "GitHub is still working out whether it can be merged"}))
}

// The failed checks, and the names of those that still run.
func landCheckResults(checks []jsonx.Value) ([]LandFailedCheck, []string) {
	var failed []LandFailedCheck
	var running []string
	for _, check := range checks {
		is := false
		if value := landAt(check, "name"); value.IsString() {
			is = true
		}
		modern := is
		var v string
		if modern {
			v = "name"
		} else {
			v = "context"
		}
		name := landText(check, v)
		var v2 string
		if modern {
			v2 = "detailsUrl"
		} else {
			v2 = "targetUrl"
		}
		link := landText(check, v2)
		var result string
		if landText(check, "status") == "COMPLETED" {
			result = landText(check, "conclusion")
		} else if modern {
			result = "PENDING"
		} else {
			result = landText(check, "state")
		}
		if ciIn([]string{"SUCCESS", "NEUTRAL", "SKIPPED"}, result) {
			continue
		}
		if ciIn([]string{"PENDING", "EXPECTED", ""}, result) {
			running = append(running, name)
		} else {
			failed = append(failed, LandFailedCheck{
				Check: rt.Or(landNumber(check, "databaseId"), 0),
				Run:   rt.Or(landNumber(check, "checkSuite/workflowRun/databaseId"), 0),
				What:  "the check " + name + " failed: " + link,
			})
		}
	}
	return failed, running
}

// Whether a reviewer's comment says that the review of `head` is finished.
func landTellsOfReview(body, head string) bool {
	mark := "<!-- codex-review-state:v1 "
	at, ok := rt.Find(body, mark)
	if !ok {
		return strings.Contains(body, head[:min(10, len(head))])
	}
	rest := body[at+len(mark) : len(body)]
	end, ok2 := rt.Find(rest, " -->")
	if !ok2 {
		return false
	}
	state, err := jsonx.Decode[jsonx.Value](rest[:end])
	if err != nil {
		return false
	}
	return landText(state, "code_review/commit_sha") == head && landText(state, "code_review/status") == "completed"
}

func landHasReviewed(pull jsonx.Value, head string, reviewer LandReviewer) bool {
	for _, review := range landNodes(pull, "reviews/nodes") {
		if landSameLogin(reviewer.Login, landText(review, "author/login")) && landText(review, "commit/oid") == head {
			return true
		}
	}
	for _, comment := range landNodes(pull, "comments/nodes") {
		if landSameLogin(reviewer.Login, landText(comment, "author/login")) && landTellsOfReview(landText(comment, "body"), head) {
			return true
		}
	}
	return false
}

func landJudgePull(pull jsonx.Value, head, trunk string, reviewers []LandReviewer, expectsChecks, tested bool) LandFinding {
	if found := landObstacle(pull, head, trunk, tested); found != nil {
		return LandFindingDecided{Verdict: *found}
	}
	findings := landOpenFindings(pull, reviewers)
	for _, refusal := range landRefusals(pull, head, reviewers) {
		findings = append(findings, refusal)
	}
	if !(len(findings) == 0) {
		return LandFindingDecided{Verdict: LandVerdictRejected{Why: landHowToAnswer(pull, findings)}}
	}
	if landTrue(pull, "reviewThreads/pageInfo/hasNextPage") || landTrue(pull, landChecks+"/pageInfo/hasNextPage") {
		return LandFindingDecided{Verdict: LandVerdictPending{What: "it has more than 100 checks or review threads, which is more than this queue reads"}}
	}
	checks := landNodes(pull, landChecks+"/nodes")
	if len(checks) == 0 && expectsChecks {
		return LandFindingDecided{Verdict: LandVerdictPending{What: "no check has started yet"}}
	}
	failed, running := landCheckResults(checks)
	if !(len(failed) == 0) {
		return LandFindingFailed{Checks: failed}
	}
	if !(len(running) == 0) {
		return LandFindingDecided{Verdict: LandVerdictPending{What: "checks still run: " + strings.Join(running, ", ")}}
	}
	at := 0
	for _, reviewer := range reviewers {
		if !landHasReviewed(pull, head, reviewer) {
			return LandFindingUnreviewed{At: at}
		}
		at++
	}
	return LandFindingDecided{Verdict: LandVerdictReady{}}
}

// Why a pull request that was ready may no longer be merged, or nothing.
func landNoLongerReady(finding LandFinding) *string {
	switch kind := finding.(type) {
	case LandFindingFailed:
		var all []string
		for _, check := range kind.Checks {
			all = append(all, check.What)
		}
		return new("not merged, because meanwhile: " + strings.Join(all, "\n"))
	case LandFindingUnreviewed:
		return new("not merged, because it is no longer ready: a review is missing")
	case LandFindingDecided:
		switch kind2 := kind.Verdict.(type) {
		case LandVerdictReady:
			return nil
		case LandVerdictPending:
			return new("not merged, because meanwhile: " + kind2.What)
		case LandVerdictRejected:
			return new("not merged, because meanwhile: " + kind2.Why)
		case LandVerdictConflicts:
			return new("not merged, because it is no longer ready: it conflicts with the trunk")
		case LandVerdictMerged:
			return new("not merged, because it is no longer ready: it was merged already")
		default:
			panic("unreachable")
		}
	default:
		panic("unreachable")
	}
}

// Whether a run given as `ATTEMPT STATUS` may be started once more.
func landAgain(state string) LandAgain {
	at, ok := rt.Find(state, " ")
	if !ok {
		return LandAgainNever
	}
	attempt, err := rt.ParseCount(state[:at])
	if err != nil {
		return LandAgainNever
	}
	if attempt >= landMostAttempts {
		return LandAgainNever
	}
	if state[at+1:len(state)] == "completed" {
		return LandAgainNow
	}
	return LandAgainLater
}

func landMergeMethod(about jsonx.Value) *string {
	if landTrue(about, "squashMergeAllowed") {
		return new("--squash")
	}
	if landTrue(about, "mergeCommitAllowed") {
		return new("--merge")
	}
	return nil
}

func landAnswer(text string) (jsonx.Value, error) {
	v, err := jsonx.Decode[jsonx.Value](text)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "unreadable answer from GitHub"}
	}
	return v, nil
}

func landGh(h *Host, root string, args []string) (string, error) {
	cmd := sys.NewCommand("gh")
	cmd.Cwd = root
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	what := strings.Join(slices.Clone(args[0:min(2, len(args))]), " ")
	output, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			return "", DbError{Message: "gh " + what + ": " + rt.Trim(failure.Output.Stderr)}
		case sys.IoError:
			return "", DbError{Message: "gh " + what + ": " + gateMapError(failure.Kind)}
		default:
			panic("unreachable")
		}
	}
	return rt.Trim(output.Stdout), nil
}

// Connects to the GitHub repository of `root` through the user's own `gh`.
func landGithub(h *Host, root string, reviewers []LandReviewer) (LandGitHub, error) {
	v, err := landGh(h, root, []string{"repo", "view", "--json", "nameWithOwner,squashMergeAllowed,mergeCommitAllowed"})
	if err != nil {
		return LandGitHub{}, err
	}
	about, err := landAnswer(v)
	if err != nil {
		return LandGitHub{}, err
	}
	full := landText(about, "nameWithOwner")
	at, ok := rt.Find(full, "/")
	if !ok {
		return LandGitHub{}, DbError{Message: "gh does not know this repository"}
	}
	found := landMergeMethod(about)
	if found == nil {
		return LandGitHub{}, DbError{Message: "this repository allows neither squash nor merge commits, and a rebased pull request cannot be undone as one"}
	}
	method := *found
	files := rt.Or(gitText(h, root, []string{"ls-files", "--", ".github/workflows"}), "")
	return LandGitHub{
		Root:          root,
		Owner:         full[:at],
		Name:          full[at+1 : len(full)],
		Reviewers:     slices.Clone(reviewers),
		Method:        method,
		ExpectsChecks: !(rt.Trim(files) == ""),
	}, nil
}

func landPush(h *Host, hub LandGitHub, commit, branch string) error {
	ok, _, errValue := coverageGit(h, hub.Root, []string{"push", "-q", "origin", commit + ":refs/heads/" + branch})
	if !ok {
		return DbError{Message: "cannot push " + branch + ": " + rt.Trim(errValue)}
	}
	return nil
}

func landOpenPull(h *Host, hub LandGitHub, branch string) (*jsonx.Value, error) {
	v, err := landGh(h, hub.Root, []string{"api", "graphql", "-f", "query=" + landQuery, "-F", "owner=" + hub.Owner, "-F", "name=" + hub.Name, "-f", "branch=" + branch})
	if err != nil {
		return nil, err
	}
	answer, err := landAnswer(v)
	if err != nil {
		return nil, err
	}
	found := landNodes(answer, "data/repository/pullRequests/nodes")
	if len(found) == 0 {
		return nil, nil
	}
	return new(found[0]), nil
}

// The merged pull request of a branch at exactly this commit.
func landWasMerged(h *Host, hub LandGitHub, branch string, head, trunk string) (*int, error) {
	v, err := landGh(h, hub.Root, []string{"pr", "list", "--head", branch, "--base", trunk, "--state", "merged", "--limit", "20", "--json", "number,headRefOid"})
	if err != nil {
		return nil, err
	}
	answer, err := landAnswer(v)
	if err != nil {
		return nil, err
	}
	if answer.IsList() {
		items := answer.Items()
		for i := range len(items) {
			if landText(items[i], "headRefOid") == head {
				return landNumber(items[i], "number"), nil
			}
		}
	}
	return nil, nil
}

func landCreate(h *Host, hub LandGitHub, branch, trunk string, title, body string) error {
	if _, err := landGh(h, hub.Root, []string{"pr", "create", "--head", branch, "--base", trunk, "--title", title, "--body", body}); err != nil {
		return err
	}
	return nil
}

func landAPI(h *Host, hub LandGitHub, path, jq string) *string {
	subject := rt.Try(landGh(h, hub.Root, []string{"api", "repos/" + hub.Owner + "/" + hub.Name + "/" + path, "--jq", jq}))
	if subject.Err == nil {
		return new(subject.Value)
	}
	return nil
}

// Starts a check again that failed only because no machine was free for it.
func landRestarted(h *Host, hub LandGitHub, check, run int) bool {
	found := landAPI(h, hub, "check-runs/"+strconv.Itoa(check)+"/annotations", ".[].message")
	if found == nil {
		return false
	}
	notes := *found
	if !strings.Contains(notes, "not acquired by Runner") {
		return false
	}
	found2 := landAPI(h, hub, "actions/runs/"+strconv.Itoa(run), `"\(.run_attempt) \(.status)"`)
	if found2 == nil {
		return false
	}
	state := *found2
	subject := landAgain(state)
	switch subject {
	case LandAgainNow:
		return rt.Try(landGh(h, hub.Root, []string{"run", "rerun", strconv.Itoa(run), "--failed"})).Err == nil
	case LandAgainLater:
		return true
	case LandAgainNever:
		return false
	default:
		panic("unreachable")
	}
}

func landSettle(h *Host, hub LandGitHub, finding LandFinding, pull jsonx.Value, number int, head string) (LandVerdict, error) {
	switch kind := finding.(type) {
	case LandFindingDecided:
		return kind.Verdict, nil
	case LandFindingFailed:
		var realValue []string
		for _, failed := range kind.Checks {
			if !landRestarted(h, hub, failed.Check, failed.Run) {
				realValue = append(realValue, failed.What)
			}
		}
		if len(realValue) == 0 {
			return LandVerdictPending{What: "no machine was free for a check, which is started again"}, nil
		}
		return LandVerdictRejected{Why: strings.Join(realValue, "\n")}, nil
	case LandFindingUnreviewed:
		reviewer := hub.Reviewers[kind.At]
		mark := landAsked(head)
		known := strings.Contains(landText(pull, "body"), mark)
		for _, comment := range landNodes(pull, "comments/nodes") {
			if strings.Contains(landText(comment, "body"), mark) {
				known = true
			}
		}
		if !known && reviewer.Ask != nil {
			if _, err := landGh(h, hub.Root, []string{"pr", "comment", strconv.Itoa(number), "--body", *reviewer.Ask + "\n\n" + mark}); err != nil {
				return nil, err
			}
		}
		return LandVerdictPending{What: reviewer.Login + " has not reviewed this commit yet"}, nil
	default:
		panic("unreachable")
	}
}

// Fails unless the pull request may still be merged this second.
func landLookAgain(h *Host, hub LandGitHub, pull LandPull, trunk string) error {
	branch, err := landGh(h, hub.Root, []string{"pr", "view", strconv.Itoa(pull.Number), "--json", "headRefName", "--jq", ".headRefName"})
	if err != nil {
		return err
	}
	v, err := landOpenPull(h, hub, branch)
	if err != nil {
		return err
	}
	if v == nil {
		return DbError{Message: "its pull request is no longer open"}
	}
	var now jsonx.Value = *v
	finding := landJudgePull(now, pull.Head, trunk, hub.Reviewers, hub.ExpectsChecks, true)
	if found := landNoLongerReady(finding); found != nil {
		return DbError{Message: *found}
	}
	return nil
}

// Merges, waiting for GitHub where it needs a moment. Returns the commit that is on the trunk now.
func landMergeNow(h *Host, hub LandGitHub, number int, head string) (string, error) {
	problem := ""
	waits := []int64{0, 2000, 5000, 10000, 20000}
	for _, wait := range waits {
		if wait > 0 {
			h.Clock.Sleep(time.Duration(wait) * time.Millisecond)
		}
		if _, err := landGh(h, hub.Root, []string{"pr", "merge", strconv.Itoa(number), hub.Method, "--match-head-commit", head}); err != nil {
			switch failure := err.(type) {
			case DbError:
				problem = failure.Message
			}
		}
		state, err := landGh(h, hub.Root, []string{"pr", "view", strconv.Itoa(number), "--json", "state,mergeCommit", "--jq", `.state + " " + (.mergeCommit.oid // "")`})
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(state, "MERGED ") {
			return state[7:len(state)], nil
		}
	}
	return "", DbError{Message: "GitHub did not merge it: " + problem}
}

func landHubPull(h *Host, hub LandGitHub, job WorkJob, branch string, head, trunk string) (LandPull, error) {
	there := rt.Or(gitText(h, hub.Root, []string{"rev-parse", "-q", "--verify", "refs/remotes/origin/" + branch}), "")
	if rt.Trim(there) != head {
		if err := landPush(h, hub, head, branch); err != nil {
			return LandPull{}, err
		}
	}
	v, err := landOpenPull(h, hub, branch)
	if err != nil {
		return LandPull{}, err
	}
	if v == nil {
		v2, err := landWasMerged(h, hub, branch, head, trunk)
		if err != nil {
			return LandPull{}, err
		}
		if v2 != nil {
			return LandPull{Number: *v2, Head: head, Verdict: LandVerdictMerged{}}, nil
		}
		commits := rt.Or(gitText(h, hub.Root, []string{"log", "--reverse", "--no-merges", "--format=%B", "refs/remotes/origin/" + trunk + ".." + head}), "")
		body := firstChars(rt.Trim(commits), landLongestText) + "\n\nJob `" + job.ID + "` of the work board.\n\n" + landAsked(head)
		if err := landCreate(h, hub, branch, trunk, job.Title, body); err != nil {
			return LandPull{}, err
		}
		return LandPull{Number: 0, Head: head, Verdict: LandVerdictPending{What: "its pull request was opened now"}}, nil
	}
	var pull jsonx.Value = *v
	found := landNumber(pull, "number")
	if found == nil {
		return LandPull{}, DbError{Message: "GitHub sent a pull request without a number"}
	}
	number := *found
	finding := landJudgePull(pull, head, trunk, hub.Reviewers, hub.ExpectsChecks, false)
	v3, err := landSettle(h, hub, finding, pull, number, head)
	if err != nil {
		return LandPull{}, err
	}
	return LandPull{Number: number, Head: head, Verdict: v3}, nil
}

func landHubUndo(h *Host, hub LandGitHub, branch, title string, why, trunk string) error {
	found := gitText(h, hub.Root, []string{"rev-parse", "--verify", "refs/heads/" + branch})
	if found == nil {
		return DbError{Message: "the undo branch is missing"}
	}
	found2 := *found
	head := rt.Trim(found2)
	if err := landPush(h, hub, head, branch); err != nil {
		return err
	}
	v, err := landOpenPull(h, hub, branch)
	if err != nil {
		return err
	}
	if v == nil {
		if err := landCreate(h, hub, branch, trunk, title, why); err != nil {
			return err
		}
	}
	v2, err := landOpenPull(h, hub, branch)
	if err != nil {
		return err
	}
	if v2 == nil {
		return DbError{Message: "GitHub did not open the undo pull request"}
	}
	var pull jsonx.Value = *v2
	if _, err := landMergeNow(h, hub, rt.Or(landNumber(pull, "number"), 0), head); err != nil {
		return err
	}
	return nil
}
