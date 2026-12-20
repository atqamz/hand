package board

import (
	"context"
	"fmt"
	"math/rand"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func dayInstants(rng *rand.Rand, loc *time.Location) []time.Time {
	midnight := time.Date(2026, 10, 5, 0, 0, 0, 0, loc)
	window := 4 * 24 * time.Hour
	seen := map[time.Time]bool{}
	var out []time.Time
	add := func(at time.Time) {
		if !seen[at] {
			seen[at] = true
			out = append(out, at)
		}
	}
	for _, d := range []time.Duration{0, -time.Nanosecond, time.Nanosecond, -time.Second, time.Second, -time.Hour, time.Hour, -24 * time.Hour, 24 * time.Hour} {
		add(midnight.Add(d))
	}
	for len(out) < 40 {
		add(midnight.Add(time.Duration(rng.Int63n(int64(window))) - window/2))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func daysBoard(t *testing.T, loc *time.Location, now *time.Time) *Board {
	t.Helper()
	st, err := state.Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateFleet(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddProject(ctx, "hand", t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	b := New(st, "0123456789abcdef0123456789abcdef", Options{Controls: true, Zone: loc, Now: func() time.Time { return *now }}).(*Board)
	return b
}

func TestDaysFollowTheBoardZone(t *testing.T) {
	for _, name := range []string{"UTC", "Asia/Jakarta", "America/St_Johns", "Pacific/Kiritimati"} {
		t.Run(name, func(t *testing.T) {
			loc, err := time.LoadLocation(name)
			if err != nil {
				t.Skipf("no zone database: %v", err)
			}
			rng := rand.New(rand.NewSource(1))
			instants := dayInstants(rng, loc)
			var now time.Time
			b := daysBoard(t, loc, &now)
			ctx := context.Background()
			for i, at := range instants {
				now = at
				if _, err := b.st.AddSupervisorInput(ctx, fmt.Sprintf("note %d", i)); err != nil {
					t.Fatal(err)
				}
			}
			for i, at := range instants {
				now = at
				task, err := b.st.AddTask(ctx, "hand", fmt.Sprintf("Task %d", i), "")
				if err != nil {
					t.Fatal(err)
				}
				switch rng.Intn(4) {
				case 0:
					if _, err := b.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
						t.Fatal(err)
					}
					if _, err := b.st.Transition(ctx, task.ID, state.StatusDone); err != nil {
						t.Fatal(err)
					}
				case 1:
					if _, err := b.st.Transition(ctx, task.ID, state.StatusAbandoned); err != nil {
						t.Fatal(err)
					}
				case 2:
					if _, err := b.st.Transition(ctx, task.ID, state.StatusActive); err != nil {
						t.Fatal(err)
					}
				}
			}
			now = instants[len(instants)-1].Add(24 * time.Hour)
			tl, err := b.buildTimeline(ctx, url.Values{}, supervisorView{})
			if err != nil {
				t.Fatal(err)
			}
			if len(tl.Entries) != len(instants) {
				t.Fatalf("timeline has %d entries, want %d", len(tl.Entries), len(instants))
			}
			for i, e := range tl.Entries {
				local := parse(e.At).In(loc)
				name := local.Format("Mon 2 Jan MST")
				want := ""
				if i+1 < len(tl.Entries) && local.Format(time.DateOnly) != parse(tl.Entries[i+1].At).In(loc).Format(time.DateOnly) {
					want = name
				}
				if e.Day != want {
					t.Fatalf("entry %d at %s has divider %q, want %q in %s", i, e.At, e.Day, want, name)
				}
			}
			got, err := b.apiTaskSearchData(ctx, url.Values{"status": {"all"}})
			if err != nil {
				t.Fatal(err)
			}
			if got.Total != len(instants) {
				t.Fatalf("search total = %d, want %d", got.Total, len(instants))
			}
			seen := map[string]bool{}
			rows, prev := 0, ""
			for gi, g := range got.Groups {
				if seen[g.Day] {
					t.Fatalf("day %s appears in more than one group", g.Day)
				}
				seen[g.Day] = true
				if prev != "" && g.Day >= prev {
					t.Fatalf("group day %s follows %s; days must be new first", g.Day, prev)
				}
				prev = g.Day
				if g.Count != len(g.Tasks) || len(g.Tasks) == 0 {
					t.Fatalf("group %s count = %d for %d tasks", g.Day, g.Count, len(g.Tasks))
				}
				for ri, row := range g.Tasks {
					at := row.FinishedAt
					if at == "" {
						at = row.UpdatedAt
					}
					local := parse(at).In(loc)
					if local.Format(time.DateOnly) != g.Day {
						t.Fatalf("group %d row %d at %s is on local day %s, but group day is %s", gi, ri, at, local.Format(time.DateOnly), g.Day)
					}
					if ri == 0 && g.Name != local.Format("Mon 2 Jan MST") {
						t.Fatalf("group %s name = %q, want %q", g.Day, g.Name, local.Format("Mon 2 Jan MST"))
					}
					if !strings.HasSuffix(g.Name, local.Format("MST")) {
						t.Fatalf("group %d row %d zone %q is not in group name %q", gi, ri, local.Format("MST"), g.Name)
					}
					rows++
				}
			}
			if rows != len(instants) {
				t.Fatalf("search rows = %d, want %d", rows, len(instants))
			}
		})
	}
}
