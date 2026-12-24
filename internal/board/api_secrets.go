package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/secret"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/vault"
)

type APISecrets struct {
	Secrets []APISecret `json:"secrets"`
	Problem string      `json:"problem,omitempty"`
}

type APISecret struct {
	Name       string `json:"name"`
	Note       string `json:"note"`
	Value      string `json:"value"`
	Permission string `json:"permission"`
	LastUse    string `json:"last_use,omitempty"`
}

type APISecretUses struct {
	Uses []APISecretUse `json:"uses"`
}

type APISecretUse struct {
	Ref     string   `json:"ref"`
	Kind    string   `json:"kind"`
	Asked   string   `json:"asked"`
	Who     string   `json:"who"`
	Task    string   `json:"task,omitempty"`
	Secrets []string `json:"secrets"`
	Command string   `json:"command,omitempty"`
	Why     string   `json:"why,omitempty"`
	Answer  string   `json:"answer,omitempty"`
	State   string   `json:"state"`
	Reason  string   `json:"reason,omitempty"`
	Exit    *int     `json:"exit,omitempty"`
	Started string   `json:"started,omitempty"`
	Ended   string   `json:"ended,omitempty"`
	Output  bool     `json:"output,omitempty"`
}

type APISecretOutput struct {
	Use    string `json:"use"`
	Output string `json:"output"`
}

type APISecretAsk struct {
	Name string `json:"name"`
}

const secretBodyMax = 256 << 10

type apiSecretValueBody struct {
	Value string `json:"value"`
}

type apiSecretAddBody struct {
	Name  string `json:"name"`
	Note  string `json:"note"`
	Value string `json:"value"`
}

type apiSecretAllowBody struct {
	Permission string `json:"permission"`
}

func (b *Board) apiSecretHost(w http.ResponseWriter, r *http.Request, what string) bool {
	if !b.apiCSRF(w, r) {
		return false
	}
	if s, _ := r.Context().Value(sessionKey{}).(session); s.Device != nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "a paired Companion cannot "+what+"; use the Hand window on the host or a terminal there")
		return false
	}
	return true
}

func (b *Board) apiSecretBody(w http.ResponseWriter, r *http.Request, in any) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, secretBodyMax+1))
	if len(raw) > secretBodyMax {
		b.apiFail(w, http.StatusBadRequest, "bad_request", vault.ErrValue.Error())
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err != nil || !utf8.Valid(raw) || dec.Decode(in) != nil || !errors.Is(dec.Decode(&struct{}{}), io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object in UTF-8 with the fields this action takes")
		return false
	}
	return true
}

func (b *Board) setSecret(ctx context.Context, name string, note *string, value string, had ...bool) error {
	v, err := vault.On(ctx, b.st, b.o.Root)
	if err != nil {
		return err
	}
	return keptNote(name, note, v.Set(ctx, name, note, func() (string, error) { return vault.Value([]byte(value)) }, had...))
}

func keptNote(name string, note *string, err error) error {
	if note == nil && errors.Is(err, vault.ErrNote) {
		return fmt.Errorf("%w; the note of %s holds this value: remove the secret and add it with another note", err, name)
	}
	return err
}

func (b *Board) apiSecretsData(ctx context.Context) (APISecrets, error) {
	out := APISecrets{Secrets: []APISecret{}}
	v, err := vault.On(ctx, b.st, b.o.Root)
	if err != nil {
		return out, err
	}
	secrets, err := b.st.Secrets(ctx)
	if err != nil {
		return out, err
	}
	if v.KeyErr != nil && !errors.Is(v.KeyErr, secret.ErrNoKey) {
		out.Problem = v.KeyErr.Error()
	}
	for _, s := range secrets {
		word, err := v.State(s)
		if err != nil {
			out.Problem = err.Error() + "; restore the key, or add the value again"
		}
		out.Secrets = append(out.Secrets, APISecret{Name: s.Name, Note: s.Note, Value: word, Permission: s.Permission, LastUse: s.LastUsed})
	}
	out.Problem = Scrub(out.Problem)
	return out, nil
}

func (b *Board) apiSecrets(w http.ResponseWriter, r *http.Request) {
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	data, err := b.apiSecretsData(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, since, data)
}

func (b *Board) apiSecretsChanged(w http.ResponseWriter, ctx context.Context, receipt string) {
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiMutationOK(w, f, ctx, apiReply{receipt: receipt}, "the secrets could not be read again", func() (any, error) { return b.apiSecretsData(ctx) })
}

func (b *Board) apiSecretAdd(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in apiSecretAddBody
	if !b.apiSecretHost(w, r, "add a secret") || !b.apiSecretBody(w, r, &in) {
		return
	}
	if err := b.setSecret(ctx, in.Name, &in.Note, in.Value, false); err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiSecretsChanged(w, ctx, in.Name+" added")
}

func (b *Board) apiSecretValue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in apiSecretValueBody
	if !b.apiSecretHost(w, r, "set a secret's value") || !b.apiSecretBody(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	if err := b.setSecret(ctx, name, nil, in.Value, true); err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiSecretsChanged(w, ctx, name+" has a new value")
}

func (b *Board) apiSecretAllow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in apiSecretAllowBody
	if !b.apiSecretHost(w, r, "change a secret's permission") || !b.apiSecretBody(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	if err := b.st.AllowSecret(ctx, name, in.Permission); err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiSecretsChanged(w, ctx, name+" is at "+in.Permission)
}

func (b *Board) apiSecretRemove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiSecretHost(w, r, "remove a secret") {
		return
	}
	name := r.PathValue("name")
	if err := b.st.RemoveSecret(ctx, name); err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiSecretsChanged(w, ctx, name+" removed")
}

func (b *Board) apiSecretHistory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	uses, err := vault.Uses(ctx, b.st, b.o.Home, r.PathValue("name"))
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	out := APISecretUses{Uses: make([]APISecretUse, 0, len(uses))}
	for _, u := range uses {
		use := APISecretUse{Ref: state.SecretUseRef(u.ID), Kind: u.Kind, Asked: u.AskedAt, Who: u.Who, Command: vault.ShownCommand(u.Command),
			Why: u.Purpose, Answer: u.Answer, State: u.State, Reason: u.Reason, Exit: u.ExitCode, Started: u.StartedAt, Ended: u.EndedAt,
			Secrets: []string{}, Output: u.Kind == state.UseRun && u.Output != nil}
		if u.TaskID != 0 {
			use.Task = state.TaskRef(u.TaskID)
		}
		for _, ref := range u.Secrets {
			if ref.Env != "" {
				use.Secrets = append(use.Secrets, ref.Env+"="+ref.Name)
			} else {
				use.Secrets = append(use.Secrets, ref.Name)
			}
		}
		out.Uses = append(out.Uses, use)
	}
	b.apiOK(w, f, since, out)
}

func (b *Board) apiSecretOutput(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiSecretHost(w, r, "read the output of a use") {
		return
	}
	id, err := pathID(r, "u")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	v, err := vault.On(ctx, b.st, b.o.Root)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	out, err := v.Output(ctx, id)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, "", APISecretOutput{Use: state.SecretUseRef(id), Output: out})
}

func (b *Board) secretAsked(ctx context.Context, decision int64) (string, error) {
	u, isCard, err := b.st.SecretCard(ctx, decision)
	if err != nil || !isCard || u.Kind != state.UseAsk || u.State != state.UseWaiting || len(u.Secrets) != 1 {
		return "", err
	}
	return u.Secrets[0].Name, nil
}

func (b *Board) apiSecretCard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in apiSecretValueBody
	if !b.apiSecretHost(w, r, "set a secret's value") || !b.apiSecretBody(w, r, &in) {
		return
	}
	id, err := pathID(r, "d")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	d, err := b.st.Decision(ctx, id)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	name, err := b.secretAsked(ctx, id)
	if err == nil && (name == "" || d.Status != state.DecisionOpen) {
		err = state.ErrNotAsking(id)
	}
	if err == nil {
		var v vault.Vault
		if v, err = vault.On(ctx, b.st, b.o.Root); err == nil {
			err = keptNote(name, nil, v.SetAsked(ctx, id, name, func() (string, error) { return vault.Value([]byte(in.Value)) }))
		}
	}
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	receipt := state.DecisionRef(id) + " answered · no supervisor is running; it waits"
	if ref, running := b.supRef(ctx); running {
		receipt = state.DecisionRef(id) + " answered · " + ref + " reads it now"
	}
	b.apiMutationOK(w, f, ctx, apiReply{receipt: receipt}, apiAnswerUnread, func() (any, error) { return b.apiDecisionData(ctx, id) })
}
