package state

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	optionLine   = regexp.MustCompile(`^\s*(\d+|[A-Z])[.)]\s+(.+)$`)
	recommended  = regexp.MustCompile(`(?i)\s*\(recommended\)`)
	consequence  = regexp.MustCompile(`\s+[—–-]\s+`)
	bareKey      = regexp.MustCompile(`^([0-9]+|[A-Z])[.)]?$`)
	choicePrefix = regexp.MustCompile(`^\s*([0-9]+|[A-Z])[.)]\s`)
)

type Option struct {
	Key, Label, Note string
	Recommended      bool
	Line             int
}

func (o Option) Value() string { return o.Key + ". " + o.Label }

func Options(body string) []Option {
	var opts []Option
	fenced := false
	for i, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		m := optionLine.FindStringSubmatch(line)
		if m == nil || fenced {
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

func (d Decision) ChosenKey() string {
	if m := choicePrefix.FindStringSubmatch(d.Answer); m != nil {
		return m[1]
	}
	return ""
}

func (d Decision) ApprovalMiss() string {
	if !d.PR.Set() || d.Status != DecisionAnswered || d.ChosenKey() == d.PR.Approve {
		return ""
	}
	would := fmt.Sprintf("an answer that starts %q", d.PR.Approve+". ")
	if o, ok := d.option(d.PR.Approve); ok {
		would = fmt.Sprintf("the answer %q", o.Value())
	}
	return fmt.Sprintf("this answer approves no merge: only %s would; ask the question again", would)
}
