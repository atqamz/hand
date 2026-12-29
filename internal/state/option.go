package state

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/markdown"
)

var (
	optionLine   = regexp.MustCompile(`^\s*(\d+|[A-Z])[.)]\s+(.+)$`)
	recommended  = regexp.MustCompile(`(?i)\s*\(recommended\)`)
	consequence  = regexp.MustCompile(`\s+[—–-]\s+`)
	bareKey      = regexp.MustCompile(`^([0-9]+|[A-Z])[.)]?$`)
	choicePrefix = regexp.MustCompile(`^\s*([0-9]+|[A-Z])[.)]\s`)
	otherLabel   = regexp.MustCompile(`(?i)^other\b`)
)

type Option struct {
	Key, Label, Note string
	Recommended      bool
	Line             int
}

func (o Option) Value() string { return o.Key + ". " + o.Label }

func (o Option) Other() bool { return otherLabel.MatchString(o.Label) }

func Options(body string) []Option {
	var opts []Option
	fence := ""
	for i, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if fence != "" {
			if markdown.ClosesFence(t, fence) {
				fence = ""
			}
			continue
		}
		if fence = markdown.OpensFence(t); fence != "" {
			continue
		}
		m := optionLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		text := strings.TrimSpace(m[2])
		o := Option{Key: m[1], Recommended: recommended.MatchString(text), Line: i}
		o.Label = strings.TrimSpace(recommended.ReplaceAllString(text, ""))
		if parts := consequence.Split(o.Label, 2); len(parts) == 2 {
			o.Label, o.Note = parts[0], parts[1]
		}
		if o.Label != "" {
			opts = append(opts, o)
		}
	}
	return opts
}

func (d Decision) option(key string) (Option, bool) {
	var found Option
	n := 0
	for _, o := range Options(d.Body()) {
		if o.Key == key {
			found, n = o, n+1
		}
	}
	return found, n == 1
}

func (d Decision) spellOut(answer string) string {
	if m := bareKey.FindStringSubmatch(strings.TrimSpace(answer)); m != nil {
		if o, ok := d.option(m[1]); ok {
			return o.Value()
		}
	}
	return answer
}

func (d Decision) plainChoice() bool {
	if d.PR.Set() {
		return false
	}
	options, rest, taken, listed := Options(d.Body()), d.Answer, map[string]bool{}, map[string]int{}
	for _, o := range options {
		listed[o.Key]++
	}
	for rest != "" {
		i := slices.IndexFunc(options, func(o Option) bool {
			after, ok := strings.CutPrefix(rest, o.Value())
			return ok && listed[o.Key] == 1 && !o.Other() && !taken[o.Key] && (after == "" || d.Multi && strings.HasPrefix(after, "; ") && after != "; ")
		})
		if i < 0 {
			return false
		}
		taken[options[i].Key] = true
		rest = strings.TrimPrefix(strings.TrimPrefix(rest, options[i].Value()), "; ")
	}
	return len(taken) > 0
}

func (d Decision) ChosenKey() string {
	if m := choicePrefix.FindStringSubmatch(d.Answer); m != nil {
		return m[1]
	}
	return ""
}

func (d Decision) ApprovingOption() (Option, bool) { return d.option(d.PR.Approve) }

func (d Decision) Approves() bool { return d.picksApproving() && !d.NoteBelow() }

func (d Decision) NoteBelow() bool {
	_, rest, _ := strings.Cut(d.Answer, "\n")
	return !d.FilesOnly && strings.TrimSpace(rest) != "" && d.picksApproving()
}

func (d Decision) picksApproving() bool {
	o, ok := d.ApprovingOption()
	if !ok {
		return false
	}
	first, _, _ := strings.Cut(d.Answer, "\n")
	first = strings.TrimSpace(first)
	return first == strings.TrimSpace(o.Value()) || first == strings.TrimSpace(strings.Split(d.Body(), "\n")[o.Line])
}

func (d Decision) ApprovalMiss() string {
	if !d.PR.Set() || d.Status != DecisionAnswered || d.Approves() {
		return ""
	}
	o, ok := d.ApprovingOption()
	if !ok {
		return fmt.Sprintf("this answer approves no merge: no answer would, because the question does not have exactly one option %s; ask the question again with each choice numbered once", d.PR.Approve)
	}
	if d.NoteBelow() {
		return fmt.Sprintf(`this answer approves no merge, because a note is below the picked option: the answer "%s" with no note would; ask the question again`, o.Value())
	}
	return fmt.Sprintf(`this answer approves no merge: the answer "%s" would; ask the question again`, o.Value())
}
