package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/inbox"
	"github.com/atqamz/hand/internal/retention"
	"github.com/atqamz/hand/internal/state"
)

const gcDefaultAge = 30 * 24 * time.Hour

var gcTaskGroup = regexp.MustCompile(`^(?:reports|shots)/t([1-9][0-9]*)$`)

type APIGCGroup struct {
	Path       string `json:"path"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
	Oldest     string `json:"oldest"`
	Task       string `json:"task,omitempty"`
	TaskStatus string `json:"task_status,omitempty"`
	InUse      bool   `json:"in_use"`
	Reason     string `json:"reason,omitempty"`
}

type APIGC struct {
	OlderThan  string       `json:"older_than"`
	Groups     []APIGCGroup `json:"groups"`
	TotalFiles int          `json:"total_files"`
	TotalBytes int64        `json:"total_bytes"`
	Digest     string       `json:"digest"`
}

type APIGCDone struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

type APIGCFailed struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

type APIGCRemoved struct {
	OlderThan    string        `json:"older_than"`
	Groups       []APIGCDone   `json:"groups"`
	RemovedFiles int           `json:"removed_files"`
	RemovedBytes int64         `json:"removed_bytes"`
	Failed       []APIGCFailed `json:"failed,omitempty"`
}

type apiGCBody struct {
	OlderThan   string   `json:"older_than"`
	Groups      []string `json:"groups"`
	ExpectFiles *int     `json:"expect_files"`
	ExpectBytes *int64   `json:"expect_bytes"`
	Digest      string   `json:"digest"`
}

func gcDigest(files []retention.File, groups []APIGCGroup) string {
	sorted := slices.Clone(files)
	slices.SortFunc(sorted, func(a, b retention.File) int { return strings.Compare(a.Path, b.Path) })
	sum := sha256.New()
	for _, f := range sorted {
		fmt.Fprintf(sum, "%s\x00%d\x00%d\n", f.Path, f.Size, f.Mod.UnixNano())
	}
	for _, g := range groups {
		if g.InUse {
			fmt.Fprintf(sum, "%s\x00%s\n", g.Path, g.Reason)
		}
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func (b *Board) gcAge(older string) (string, time.Duration, bool) {
	if older == "" {
		age := gcDefaultAge
		if p, err := harness.LoadPolicy(b.o.Home); err == nil && p.Retention.WarnDays > 0 {
			age = p.Retention.WarnDays
		}
		return strconv.Itoa(int(age/(24*time.Hour))) + "d", age, true
	}
	age, ok := inbox.ParseAge(older)
	return older, age, ok
}

func (b *Board) gcScan(age time.Duration) (all, old []retention.File, err error) {
	all, err = retention.Scan(b.o.Home)
	if err != nil {
		return nil, nil, err
	}
	return all, retention.Older(all, b.now(), age), nil
}

func (b *Board) gcUse(r *http.Request, all, found []retention.File) ([]APIGCGroup, error) {
	ctx := r.Context()
	marks, err := retention.Marks(ctx, b.st, b.o.Home, all)
	if err != nil {
		return nil, err
	}
	tasks, err := b.st.Tasks(ctx, nil, 1<<30)
	if err != nil {
		return nil, err
	}
	status := map[int64]string{}
	for _, t := range tasks {
		status[t.ID] = t.Status
	}
	used := map[string]retention.Mark{}
	for _, f := range all {
		group := retention.GroupOf(f.Path)
		if m, ok := marks[f.Path]; ok && (used[group].Reason == "" || m.Keep && !used[group].Keep) {
			used[group] = m
		}
	}
	groups := retention.Groups(found)
	out := make([]APIGCGroup, len(groups))
	for i, g := range groups {
		row := APIGCGroup{Path: g.Path, Files: g.Files, Bytes: g.Bytes, Oldest: g.Oldest.UTC().Format(time.RFC3339), Reason: used[g.Path].Reason}
		row.InUse = row.Reason != ""
		if m := gcTaskGroup.FindStringSubmatch(g.Path); m != nil {
			id, _ := strconv.ParseInt(m[1], 10, 64)
			row.Task, row.TaskStatus = state.TaskRef(id), status[id]
		}
		out[i] = row
	}
	return out, nil
}

func (b *Board) apiGC(w http.ResponseWriter, r *http.Request) {
	older, age, ok := b.gcAge(r.URL.Query().Get("older_than"))
	if !ok {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "older_than is a number of days from 1d to 9999d, like 30d")
		return
	}
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	if !b.gcBusy.TryLock() {
		b.apiFail(w, http.StatusConflict, "conflict", "another cleanup is running on this board; try again when it ends")
		return
	}
	defer b.gcBusy.Unlock()
	all, found, err := b.gcScan(age)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	groups, err := b.gcUse(r, all, found)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, since, APIGC{OlderThan: older, Groups: groups, TotalFiles: len(found), TotalBytes: retention.Bytes(found), Digest: gcDigest(found, groups)})
}

func (b *Board) apiGCRemove(w http.ResponseWriter, r *http.Request) {
	if !b.apiCSRF(w, r) {
		return
	}
	var in apiGCBody
	const bad = "send one JSON object with older_than, groups, expect_files, expect_bytes and digest from the list"
	if !b.apiObjectStrict(w, r, &in, bad, true) {
		return
	}
	older, age, ok := b.gcAge(in.OlderThan)
	switch {
	case in.OlderThan == "" || !ok:
		b.apiFail(w, http.StatusBadRequest, "bad_request", "older_than is a number of days from 1d to 9999d, like 30d")
		return
	case len(in.Groups) == 0:
		b.apiFail(w, http.StatusBadRequest, "bad_request", "groups names at least one group from the list")
		return
	case in.ExpectFiles == nil || in.ExpectBytes == nil || in.Digest == "":
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	pick := map[string]bool{}
	for _, g := range in.Groups {
		clean, err := retention.Scope(g)
		if err != nil || clean != g || strings.Count(g, "/") != 1 {
			b.apiFail(w, http.StatusBadRequest, "bad_request", "a group is a path like reports/t12 or shots/t12, as the list names it")
			return
		}
		pick[g] = true
	}
	f, err := b.st.Fleet(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if !b.gcBusy.TryLock() {
		b.apiFail(w, http.StatusConflict, "conflict", "another cleanup is running on this board; try again when it ends")
		return
	}
	defer b.gcBusy.Unlock()
	all, found, err := b.gcScan(age)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	groups, err := b.gcUse(r, all, found)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	chosen := slices.DeleteFunc(slices.Clone(found), func(f retention.File) bool { return !pick[retention.GroupOf(f.Path)] })
	if gcDigest(found, groups) != in.Digest || len(chosen) != *in.ExpectFiles || retention.Bytes(chosen) != *in.ExpectBytes {
		b.apiFail(w, http.StatusConflict, "conflict", "the files changed since the list was made; nothing was deleted, list them again")
		return
	}
	removed, failed := retention.Remove(b.o.Home, chosen)
	out := APIGCRemoved{OlderThan: older, Groups: []APIGCDone{}, RemovedFiles: len(removed), RemovedBytes: retention.Bytes(removed)}
	for _, g := range retention.Groups(removed) {
		out.Groups = append(out.Groups, APIGCDone{Path: g.Path, Files: g.Files, Bytes: g.Bytes})
	}
	for _, fl := range failed {
		out.Failed = append(out.Failed, APIGCFailed{Path: fl.Path, Error: Scrub(fl.Err.Error())})
	}
	b.forgetArtifactWarning()
	reply := apiReply{receipt: fmt.Sprintf("Deleted %d files (%s)", len(removed), retention.Size(retention.Bytes(removed)))}
	if len(removed) > 0 {
		detail := inbox.Count(len(removed), retention.Bytes(removed)) + " older than " + older + " by " + actor(r.Context(), "operator (desktop)")
		if err := b.st.GcRemoved(context.WithoutCancel(r.Context()), detail); err != nil {
			reply = reply.and("the deletion is done but its event was not recorded: " + Scrub(err.Error()))
		}
	}
	if len(failed) > 0 {
		reply = reply.and(strconv.Itoa(len(failed)) + " file(s) could not be deleted")
	}
	reply.send(w)
	b.apiOK(w, f, "", out)
}
