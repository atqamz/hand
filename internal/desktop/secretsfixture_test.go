package desktop_test

import (
	"context"
	"slices"

	"github.com/atqamz/hand/internal/desktop"
)

type secretFake struct {
	list    desktop.SecretList
	listErr error
	runErr  error
	cardErr error
	uses    map[string][]desktop.SecretUse
	output  map[string]string
	log     []desktop.SecretChange
	cards   [][2]string
}

func (f *fixture) Secrets(ctx context.Context, id string) (desktop.SecretList, error) {
	f.note("secrets")
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sec.list
	out.Secrets = slices.Clone(out.Secrets)
	return out, f.sec.listErr
}

func (f *fixture) SecretHistory(ctx context.Context, id, name string) ([]desktop.SecretUse, error) {
	f.note("secrets:history:" + name)
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sec.uses[name]), nil
}

func (f *fixture) SecretOutput(ctx context.Context, id, ref string) (string, error) {
	f.note("secrets:output:" + ref)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sec.output[ref], nil
}

func (f *fixture) SecretsRun(ctx context.Context, id string, ch desktop.SecretChange) (desktop.SecretList, error) {
	f.note("secrets:" + ch.Verb)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sec.log = append(f.sec.log, ch)
	if f.sec.runErr != nil {
		return desktop.SecretList{}, f.sec.runErr
	}
	i := slices.IndexFunc(f.sec.list.Secrets, func(s desktop.SecretEntry) bool { return s.Name == ch.Name })
	switch {
	case ch.Verb == "add":
		f.sec.list.Secrets = append(slices.Clone(f.sec.list.Secrets), desktop.SecretEntry{Name: ch.Name, Note: ch.Note, Value: "set", Permission: "ask"})
	case i < 0:
		return desktop.SecretList{}, &desktop.APIError{Status: 404, Code: "not_found", Message: "no secret of that name"}
	case ch.Verb == "value":
		f.sec.list.Secrets = slices.Clone(f.sec.list.Secrets)
		f.sec.list.Secrets[i].Value = "set"
	case ch.Verb == "allow":
		f.sec.list.Secrets = slices.Clone(f.sec.list.Secrets)
		f.sec.list.Secrets[i].Permission = ch.Permission
	case ch.Verb == "remove":
		f.sec.list.Secrets = slices.Delete(slices.Clone(f.sec.list.Secrets), i, i+1)
	}
	out := f.sec.list
	out.Secrets = slices.Clone(out.Secrets)
	out.Receipt = ch.Name + " done"
	return out, nil
}

func (f *fixture) SecretCard(ctx context.Context, id, ref string, value desktop.Secret) (desktop.Answered, error) {
	f.note("secrets:card:" + ref)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sec.cards = append(f.sec.cards, [2]string{ref, value.Reveal()})
	if f.sec.cardErr != nil {
		return desktop.Answered{}, f.sec.cardErr
	}
	d := f.decision[id]
	d.Decision.Status, d.Decision.Answer, d.Secret = "answered", "the value was added", nil
	f.decision[id] = d
	return desktop.Answered{DecisionDetail: d, Receipt: ref + " answered"}, nil
}
