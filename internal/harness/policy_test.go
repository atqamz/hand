package harness

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func writePolicy(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, PolicyFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestLoadPolicyAcceptsEveryKeyButProfiles(t *testing.T) {
	for _, body := range []string{`{}`, `{"notify":["x"]}`, `{"stall":"off","inbox":"off","retention":"off","supervisor":{"autoresume":true}}`, `{"slots":{"heavy":1,"browser":2},"worker":{"min_free_mib":1024,"display":false}}`} {
		if _, err := LoadPolicy(writePolicy(t, body)); err != nil {
			t.Fatalf("policy %s err = %v", body, err)
		}
	}
}

func TestLoadPolicyRejectsBadFiles(t *testing.T) {
	for _, body := range []string{
		`{`,
		`{"temperature":1}`,
		`{}{`,
		`{} {"notify":[]}`,
		`{"slots":{"heavy":0}}`,
		`{"slots":{"heavy":-1}}`,
		`{"slots":{"../x":1}}`,
		`{"slots":{"Heavy":1}}`,
		`{"worker":{"min_free_mib":-1}}`,
	} {
		if _, err := LoadPolicy(writePolicy(t, body)); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), PolicyFile) {
			t.Fatalf("policy %q err = %v", body, err)
		}
	}
	for body, want := range map[string]string{"": " is empty; delete it and run ", " \n": " is empty; delete it and run ", `{"notify":["x`: " is cut short: its JSON stops in the middle; finish it, or delete it and run "} {
		home := writePolicy(t, body)
		want += "`hand init " + toon.ShellWord(home) + "`"
		if _, err := LoadPolicy(home); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), filepath.Join(home, PolicyFile)+want) {
			t.Fatalf("policy %q err = %v, want %q", body, err, want)
		}
	}
	home := t.TempDir()
	if _, err := LoadPolicy(home); !errors.Is(err, state.ErrInvalid) || !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "`hand init "+toon.ShellWord(home)+"`") {
		t.Fatalf("missing policy err = %v", err)
	}
}

func TestLoadPolicyRejectsProfilesByName(t *testing.T) {
	for _, body := range []string{
		`{"profiles":{}}`,
		`{"profiles":{"deep":{"harness":"claude","model":"opus","effort":"high","approve":"ask","mcp":"mcp.json"}},"notify":["x"]}`,
	} {
		home := writePolicy(t, body)
		_, err := LoadPolicy(home)
		want := filepath.Join(home, PolicyFile) + `: "profiles" was removed; delete the key and start workers with --harness, --model and --effort (see docs/update.md)`
		if !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Fatalf("policy %s err = %v, want %q", body, err, want)
		}
	}
}

func TestPolicyReadsSlotsAndWorkerSettings(t *testing.T) {
	p, err := LoadPolicy(writePolicy(t, `{"slots":{"heavy":1,"browser":2},"worker":{"min_free_mib":1024,"display":false}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(slices.Sorted(maps.Keys(p.Slots)), []string{"browser", "heavy"}) || p.Slots["heavy"] != 1 || p.Slots["browser"] != 2 {
		t.Fatalf("slots = %v", p.Slots)
	}
	if p.Worker.MinFreeMiB != 1024 || p.Worker.Display == nil || *p.Worker.Display {
		t.Fatalf("worker = %+v", p.Worker)
	}
	def, err := LoadPolicy(writePolicy(t, `{}`))
	if err != nil {
		t.Fatal(err)
	}
	if def.Slots != nil || def.Worker.MinFreeMiB != 0 || def.Worker.Display != nil {
		t.Fatalf("default policy = %+v", def)
	}
	on, err := LoadPolicy(writePolicy(t, `{"worker":{"display":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if on.Worker.Display == nil || !*on.Worker.Display {
		t.Fatalf("display true = %v", on.Worker.Display)
	}
}

func TestStarterPolicyIsWrittenOnce(t *testing.T) {
	home := t.TempDir()
	if created, err := WriteStarterPolicy(home); err != nil || !created {
		t.Fatalf("first write = %v, %v", created, err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, PolicyFile)); string(b) != "{}\n" {
		t.Fatalf("starter = %q", b)
	}
	if _, err := LoadPolicy(home); err != nil {
		t.Fatal(err)
	}
	edited := `{"notify":["mine"]}`
	if err := os.WriteFile(filepath.Join(home, PolicyFile), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if created, err := WriteStarterPolicy(home); err != nil || created {
		t.Fatalf("second write = %v, %v", created, err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, PolicyFile)); string(b) != edited {
		t.Fatalf("edited policy overwritten: %s", b)
	}
}

func TestPolicyAcceptsTheSupervisorBlock(t *testing.T) {
	if p, err := LoadPolicy(writePolicy(t, `{"supervisor":{"autoresume":true}}`)); err != nil || !p.Supervisor.Autoresume {
		t.Fatalf("policy = %+v, %v", p, err)
	}
	if p, err := LoadPolicy(writePolicy(t, `{}`)); err != nil || p.Supervisor.Autoresume {
		t.Fatalf("default policy = %+v, %v", p, err)
	}
	if _, err := LoadPolicy(writePolicy(t, `{"supervisor":{"x":1}}`)); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("unknown supervisor field err = %v", err)
	}
}

func TestPolicyAcceptsANotifyCommand(t *testing.T) {
	if p, err := LoadPolicy(writePolicy(t, `{"notify":["ntfy","publish","topic"]}`)); err != nil || !slices.Equal(p.Notify, []string{"ntfy", "publish", "topic"}) {
		t.Fatalf("policy = %+v, %v", p, err)
	}
	if p, err := LoadPolicy(writePolicy(t, `{}`)); err != nil || p.Notify != nil {
		t.Fatalf("default policy = %+v, %v", p, err)
	}
	if _, err := LoadPolicy(writePolicy(t, `{"notify":"ntfy publish topic"}`)); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("string notify err = %v", err)
	}
}

func TestPolicyReadsTheStallSetting(t *testing.T) {
	for body, want := range map[string]Stall{
		`{}`:                                     DefaultStall,
		`{"stall":"off"}`:                        {Off: true},
		`{"stall":{"after":"10m"}}`:              {After: 10 * time.Minute, Every: time.Hour},
		`{"stall":{"after":"5m","every":"30m"}}`: {After: 5 * time.Minute, Every: 30 * time.Minute},
		`{"stall":{"every":"2h","after":"1h30m"}}`: {After: 90 * time.Minute, Every: 2 * time.Hour},
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); err != nil || p.Stall != want {
			t.Fatalf("policy %s: stall = %+v, %v; want %+v", body, p.Stall, err, want)
		}
	}
	for body, want := range map[string]string{
		`"on"`:                         `stall must be "off" or {"after": "20m", "every": "60m"}`,
		`null`:                         `stall must be "off"`,
		`5`:                            `stall must be "off"`,
		`{"after":20}`:                 `stall must be "off"`,
		`{"after":"20m","when":"now"}`: `unknown field "when"`,
		`{"after":"soon"}`:             `stall.after is "soon"; give a duration from 1m to 24h, like "20m"`,
		`{"after":"30s"}`:              `stall.after is "30s"`,
		`{"every":"25h"}`:              `stall.every is "25h"`,
		`{"every":""}`:                 `stall.every is ""`,
	} {
		_, err := LoadPolicy(writePolicy(t, `{"stall":`+body+`}`))
		if !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), PolicyFile) || !strings.Contains(err.Error(), want) {
			t.Fatalf("stall %s err = %v, want %q", body, err, want)
		}
	}
}

func TestStallDelaysDoubleUpToEvery(t *testing.T) {
	for _, c := range []struct {
		stall Stall
		want  []time.Duration
	}{
		{DefaultStall, []time.Duration{20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour}},
		{Stall{After: 5 * time.Minute, Every: 30 * time.Minute}, []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute, 30 * time.Minute}},
		{Stall{After: 2 * time.Hour, Every: time.Hour}, []time.Duration{2 * time.Hour, time.Hour, time.Hour}},
	} {
		for n, want := range c.want {
			if got := c.stall.Delay(n); got != want {
				t.Fatalf("%+v Delay(%d) = %v, want %v", c.stall, n, got, want)
			}
		}
	}
	if got := (Stall{After: 24 * time.Hour, Every: 24 * time.Hour}).Delay(500); got != 24*time.Hour {
		t.Fatalf("Delay after many wakes = %v", got)
	}
}

func TestPolicyReadsTheInboxSetting(t *testing.T) {
	for body, want := range map[string]time.Duration{
		`{}`:                        0,
		`{"inbox":"off"}`:           0,
		`{"inbox":{}}`:              0,
		`{"inbox":{"keep":"off"}}`:  0,
		`{"inbox":{"keep":"30d"}}`:  30 * 24 * time.Hour,
		`{"inbox":{"keep":"1d"}}`:   24 * time.Hour,
		`{"inbox":{"keep":"365d"}}`: 365 * 24 * time.Hour,
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); err != nil || p.Inbox.Keep != want {
			t.Fatalf("policy %s: inbox = %+v, %v; want keep %v", body, p.Inbox, err, want)
		}
	}
	for body, want := range map[string]string{
		`"on"`:                        `inbox must be "off" or {"keep": "30d"}`,
		`null`:                        `inbox must be "off"`,
		`30`:                          `inbox must be "off"`,
		`{"keep":30}`:                 `inbox must be "off"`,
		`{"keep":"30d","every":"1d"}`: `unknown field "every"`,
		`{"keep":"30"}`:               `inbox.keep is "30"; give "off" or days from 1d to 9999d, like "30d"`,
		`{"keep":"0d"}`:               `inbox.keep is "0d"`,
		`{"keep":"12h"}`:              `inbox.keep is "12h"`,
		`{"keep":""}`:                 `inbox.keep is ""`,
	} {
		_, err := LoadPolicy(writePolicy(t, `{"inbox":`+body+`}`))
		if !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), PolicyFile) || !strings.Contains(err.Error(), want) {
			t.Fatalf("inbox %s err = %v, want %q", body, err, want)
		}
	}
}

func TestPolicyReadsTheRetentionSetting(t *testing.T) {
	day := 24 * time.Hour
	for body, want := range map[string]Retention{
		`{}`:                                  DefaultRetention,
		`{"retention":{}}`:                    DefaultRetention,
		`{"retention":"off"}`:                 {},
		`{"retention":{"worktrees":"off"}}`:   {0, 20 << 30, 30 * day},
		`{"retention":{"worktrees":"3d"}}`:    {3 * day, 20 << 30, 30 * day},
		`{"retention":{"warn_size":"500MB"}}`: {7 * day, 500 << 20, 30 * day},
		`{"retention":{"warn_size":"2TB"}}`:   {7 * day, 2 << 40, 30 * day},
		`{"retention":{"warn_size":"off"}}`:   {7 * day, 0, 30 * day},
		`{"retention":{"warn_days":"10d"}}`:   {7 * day, 20 << 30, 10 * day},
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); err != nil || p.Retention != want {
			t.Fatalf("policy %s: retention = %+v, %v; want %+v", body, p.Retention, err, want)
		}
	}
	for body, want := range map[string]string{
		`"on"`:                  `retention must be "off"`,
		`null`:                  `retention must be "off"`,
		`{"worktrees":"7"}`:     `retention.worktrees is "7"`,
		`{"worktrees":7}`:       `retention must be "off"`,
		`{"warn_days":"0d"}`:    `retention.warn_days is "0d"`,
		`{"warn_size":"20"}`:    `retention.warn_size is "20"`,
		`{"warn_size":"20 GB"}`: `retention.warn_size is "20 GB"`,
		`{"keep":"7d"}`:         `retention must be "off"`,
	} {
		_, err := LoadPolicy(writePolicy(t, `{"retention":`+body+`}`))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("retention %s: err = %v, want %q", body, err, want)
		}
	}
}

func TestPolicyReadsTheRolloverLimit(t *testing.T) {
	for body, want := range map[string]int64{
		`{}`:                                      DefaultRolloverTokens,
		`{"supervisor":{"autoresume":true}}`:      DefaultRolloverTokens,
		`{"supervisor":{"rollover_tokens":0}}`:    0,
		`{"supervisor":{"rollover_tokens":1000}}`: 1000,
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); err != nil || p.Supervisor.RolloverTokens != want {
			t.Fatalf("policy %s: rollover_tokens = %d, %v; want %d", body, p.Supervisor.RolloverTokens, err, want)
		}
	}
	for _, body := range []string{`{"supervisor":{"rollover_tokens":-1}}`, `{"supervisor":{"rollover_tokens":"300k"}}`} {
		if _, err := LoadPolicy(writePolicy(t, body)); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("policy %s err = %v", body, err)
		}
	}
}

func TestPolicyReadsTheAnswerWithin(t *testing.T) {
	for body, want := range map[string]time.Duration{
		`{}`:                                    DefaultAnswerWithin,
		`{"supervisor":{"autoresume":true}}`:    DefaultAnswerWithin,
		`{"supervisor":{"answer_within":"5s"}}`: 5 * time.Second,
		`{"supervisor":{"answer_within":"2m"}}`: 2 * time.Minute,
		`{"supervisor":{"answer_within":"1h"}}`: time.Hour,
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); err != nil || time.Duration(p.Supervisor.AnswerWithin) != want {
			t.Fatalf("policy %s: answer_within = %v, %v; want %v", body, time.Duration(p.Supervisor.AnswerWithin), err, want)
		}
	}
	for _, body := range []string{`{"supervisor":{"answer_within":60}}`, `{"supervisor":{"answer_within":"soon"}}`, `{"supervisor":{"answer_within":"4s"}}`, `{"supervisor":{"answer_within":"2h"}}`, `{"supervisor":{"answer_within":"off"}}`} {
		if _, err := LoadPolicy(writePolicy(t, body)); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "answer_within") {
			t.Fatalf("policy %s err = %v", body, err)
		}
	}
}

func TestAPolicyWithoutAnAnswerWithinSurvivesAJSONRoundTrip(t *testing.T) {
	p := StarterPolicy
	p.Supervisor.Autoresume = true
	b, err := json.Marshal(p)
	if err != nil || strings.Contains(string(b), "answer_within") {
		t.Fatalf("marshal = %s, %v", b, err)
	}
	if got, err := LoadPolicy(writePolicy(t, string(b))); err != nil || time.Duration(got.Supervisor.AnswerWithin) != DefaultAnswerWithin {
		t.Fatalf("policy = %+v, %v", got, err)
	}
	p.Supervisor.AnswerWithin = Span(2 * time.Minute)
	if b, err = json.Marshal(p); err != nil || !strings.Contains(string(b), `"answer_within":"2m0s"`) {
		t.Fatalf("marshal = %s, %v", b, err)
	}
	if got, err := LoadPolicy(writePolicy(t, string(b))); err != nil || time.Duration(got.Supervisor.AnswerWithin) != 2*time.Minute {
		t.Fatalf("policy = %+v, %v", got, err)
	}
}

func TestPolicyReadsTheInterruptSettingAndDefaultsItOff(t *testing.T) {
	for body, want := range map[string]bool{
		`{}`:                                 false,
		`{"supervisor":{"autoresume":true}}`: false,
		`{"supervisor":{"interrupt":true}}`:  true,
		`{"supervisor":{"interrupt":false}}`: false,
		`{"supervisor":{"interrupt":true,"answer_within":"2m"}}`: true,
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); err != nil || p.Supervisor.Interrupt != want {
			t.Fatalf("policy %s: interrupt = %v, %v; want %v", body, p.Supervisor.Interrupt, err, want)
		}
	}
	for _, body := range []string{`{"supervisor":{"interrupt":"off"}}`, `{"supervisor":{"interrupt":0}}`} {
		if _, err := LoadPolicy(writePolicy(t, body)); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "interrupt") {
			t.Fatalf("policy %s err = %v", body, err)
		}
	}
}

func TestPolicyReadsTheWorkerCompactPercent(t *testing.T) {
	for body, want := range map[string]int{
		`{}`:                                 0,
		`{"worker":{}}`:                      0,
		`{"worker":{"compact_percent":0}}`:   0,
		`{"worker":{"compact_percent":1}}`:   1,
		`{"worker":{"compact_percent":60}}`:  60,
		`{"worker":{"compact_percent":100}}`: 100,
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); err != nil || p.Worker.CompactPercent != want {
			t.Fatalf("policy %s: compact_percent = %d, %v; want %d", body, p.Worker.CompactPercent, err, want)
		}
	}
	for _, body := range []string{
		`{"worker":{"compact_percent":-1}}`,
		`{"worker":{"compact_percent":101}}`,
		`{"worker":{"compact_percent":"60"}}`,
		`{"worker":{"compact_percent":50.5}}`,
		`{"worker":{"compact":60}}`,
	} {
		if _, err := LoadPolicy(writePolicy(t, body)); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("policy %s err = %v", body, err)
		}
	}
	if b, err := json.Marshal(Policy{}); err != nil || strings.Contains(string(b), "worker") {
		t.Fatalf("an empty policy marshals as %s, %v; want no worker key", b, err)
	}
}

func TestPolicyReadsTheWorkerCompactTokens(t *testing.T) {
	for body, want := range map[string]int64{
		`{}`:                                   0,
		`{"worker":{"compact_tokens":0}}`:      0,
		`{"worker":{"compact_tokens":120000}}`: 120000,
		`{"worker":{"compact_tokens":200000}}`: 200000,
		`{"worker":{"compact_percent":0,"compact_tokens":200000}}`: 200000,
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); err != nil || p.Worker.CompactTokens != want {
			t.Fatalf("policy %s: compact_tokens = %d, %v; want %d", body, p.Worker.CompactTokens, err, want)
		}
	}
	for _, body := range []string{
		`{"worker":{"compact_tokens":119999}}`,
		`{"worker":{"compact_tokens":1}}`,
		`{"worker":{"compact_tokens":-1}}`,
		`{"worker":{"compact_tokens":"200000"}}`,
		`{"worker":{"compact_tokens":200000.5}}`,
	} {
		if _, err := LoadPolicy(writePolicy(t, body)); !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "compact_tokens") {
			t.Fatalf("policy %s err = %v", body, err)
		}
	}
}

func TestPolicyRefusesBothCompactKeys(t *testing.T) {
	_, err := LoadPolicy(writePolicy(t, `{"worker":{"compact_percent":20,"compact_tokens":200000}}`))
	if !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "compact_percent and worker.compact_tokens") {
		t.Fatalf("err = %v; want both keys refused", err)
	}
}
