package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/secret"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/vault"
)

var errMCPSecret = errors.New("secret")

var mcpSecretHelps = map[string]string{
	"literal-secret": "something in the entry looks like a secret; leave values out and write `${secret:NAME}` in env",
	"on-runner":      "secrets stay on the host; the supervisor starts this task on the host",
	"too-long":       "its command or its card is over the size limit; put the arguments in a script file",
	"variable":       "programs read that env name on their own: a secret needs a name such as API_TOKEN, and `env` sets no `PATH`, on which Hand finds the files it checks",
	"program":        "its command or bridge is no program file at that path or on PATH; Hand does not start batch files",
	"shell-text":     "Hand runs no command text, no `env` wrapper and no shell option; name a program or a script file",
	"task-closed":    "the task is closed",
	"needs-answer":   "no consent covers this entry and the files it names; `hand attempt start` makes the card",
}

type mcpUnread struct{ error }

func (e mcpUnread) Unwrap() error { return e.error }

func init() {
	mcpCommands["_run"] = cmdMCPRun
}

func mcpArgv(srv harness.MCPSecretServer) []string {
	if srv.Shared != nil {
		return append([]string{srv.Command}, srv.Shared.Args...)
	}
	return append([]string{srv.Command}, srv.Args...)
}

func mcpBridge(srv harness.MCPSecretServer) []string {
	if srv.Shared == nil {
		return nil
	}
	return srv.Shared.Bridge
}

func (r *runner) mcpFiles(srv harness.MCPSecretServer, folder, search string) ([]secret.File, error) {
	argv := mcpArgv(srv)
	for _, kv := range srv.Literal() {
		_, value, _ := strings.Cut(kv, "=")
		argv = append(argv, value)
	}
	files, err := secretFiles(findProgram(argv[0], folder, search), folder, search, argv)
	if bridge := mcpBridge(srv); err == nil && bridge != nil {
		var more []secret.File
		more, err = secretFiles(findProgram(bridge[0], folder, search), folder, search, bridge)
		for _, f := range more {
			if !slices.ContainsFunc(files, func(g secret.File) bool { return g.Path == f.Path }) {
				files = append(files, f)
			}
		}
	}
	return files, err
}

func (r *runner) mcpSecretUse(ctx context.Context, st *state.Store, srv harness.MCPSecretServer, search string, values []string) (state.SecretUse, error, error) {
	argv := mcpArgv(srv)
	u := state.SecretUse{Secrets: slices.Clone(srv.Secrets), Command: slices.Clone(argv), Folder: mcpNeutralDir(), SearchPath: search, Checked: state.SecretChecked{Entry: srv.Entry()}}
	shown := slices.Concat(srv.Literal(), mcpBridge(srv), []string{srv.Name})
	for _, kv := range srv.Literal() {
		_, value, _ := strings.Cut(kv, "=")
		shown = append(shown, value)
	}
	if srv.Shared != nil {
		shown = append(shown, srv.Shared.Path)
	}
	for _, ref := range srv.Secrets {
		if !slices.Contains(u.Checked.Asked, ref.Name) {
			u.Checked.Asked = append(u.Checked.Asked, ref.Name)
		}
	}
	hidden := func() {
		u.Command, u.SearchPath, u.Checked.Files, u.Reason = []string{"[redacted]"}, "[redacted]", nil, "literal-secret"
		for i, ref := range u.Secrets {
			if vault.Literal(ref.Env, values) || vault.Literal(ref.Name, values) {
				u.Secrets[i], u.Checked.Asked = state.SecretRef{Env: "[redacted]", Name: "[redacted]"}, nil
			}
		}
	}
	if vault.Holds(search, values) || slices.ContainsFunc(shown, func(s string) bool { return vault.Literal(s, values) }) {
		hidden()
		return u, nil, nil
	}
	reason, err := r.refuseSecretRun(ctx, st, &u, findProgram(argv[0], u.Folder, search), values)
	if err != nil {
		return u, nil, err
	}
	if reason == "literal-secret" {
		hidden()
		return u, nil, nil
	}
	if bridge := mcpBridge(srv); reason == "" && bridge != nil {
		switch through := findProgram(bridge[0], u.Folder, search); {
		case through == "":
			reason = "program"
		case shellText(bridge, through):
			reason = "shell-text"
		}
	}
	if reason == "" && slices.ContainsFunc(srv.Literal(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.EqualFold(name, "PATH")
	}) {
		reason = "variable"
	}
	if u.Reason = reason; reason != "" {
		return u, nil, nil
	}
	var unchecked error
	u.Checked.Files, unchecked = r.mcpFiles(srv, u.Folder, search)
	if slices.ContainsFunc(u.Checked.Files, func(f secret.File) bool { return vault.Holds(f.Path, values) || vault.Holds(f.Real, values) }) {
		hidden()
		return u, nil, nil
	}
	var script secret.Unnamed
	if errors.As(unchecked, &script) && !vault.Holds(string(script), values) {
		unchecked = fmt.Errorf("%w; it stopped at the `#!` line of %s", unchecked, visible(string(script)))
	}
	if unchecked != nil && vault.Holds(unchecked.Error(), values) {
		unchecked = errors.New("a file it names cannot be read")
	}
	if unchecked != nil {
		unchecked = mcpUnread{unchecked}
	}
	return u, unchecked, nil
}

func (r *runner) mcpMatched(ctx context.Context, st *state.Store, srv harness.MCPSecretServer) ([]state.SecretUse, error) {
	cards, err := st.ServerUses(ctx, srv.Entry())
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(cards, func(p state.SecretUse) bool {
		files, err := r.mcpFiles(srv, mcpNeutralDir(), p.SearchPath)
		return err != nil || !slices.Equal(p.Secrets, srv.Secrets) || !slices.Equal(files, p.Checked.Files)
	}), nil
}

func mcpSecretName(name string, values []string) string {
	if vault.Holds(name, values) {
		return "[redacted]"
	}
	return name
}

func useIDs(uses []state.SecretUse) []int64 {
	var out []int64
	for _, u := range uses {
		out = append(out, u.ID)
	}
	return out
}

func (r *runner) mcpAsk(ctx context.Context, v *fleetVault, srv harness.MCPSecretServer, task int64, values []string, dry bool) (state.SecretUse, error) {
	u, unchecked, err := r.mcpSecretUse(ctx, v.st, srv, absoluteSearch(r.env.Getenv("PATH")), values)
	if err != nil {
		return u, err
	}
	caller, err := r.secretCaller(ctx, v.st, 0, "", state.ErrInvalid)
	if err != nil {
		return u, err
	}
	u.TaskID, u.Who = task, caller.Who
	var matched []state.SecretUse
	if u.Reason == "" {
		if matched, err = r.mcpMatched(ctx, v.st, srv); err != nil {
			return u, err
		}
	}
	return v.st.RequestServerUse(ctx, u, useIDs(matched), state.SecretRequest{Open: v.Open, Card: mcpCard(srv), Unchecked: unchecked, DryRun: dry})
}

func (r *runner) mcpProblem(ctx context.Context, v *fleetVault, u state.SecretUse) (string, error) {
	switch {
	case u.Answer == state.GrantAllow && u.State == state.UseFinished:
		return "", nil
	case u.State == state.UseWaiting && u.DecisionID == 0:
		return "no consent yet: the first `hand attempt start` with it makes the card", nil
	case u.State == state.UseWaiting:
		return "waits for the operator's answer: decision " + state.DecisionRef(u.DecisionID) + " on task " + state.TaskRef(u.TaskID) + "; never answer it yourself, and start again after the answer", nil
	case u.Reason != "unknown-name" && u.Reason != "no-value" && u.Reason != "never":
		return mcpSecretHelps[u.Reason], nil
	}
	secrets, err := v.st.Secrets(ctx)
	if err != nil {
		return "", err
	}
	var out []string
	for _, name := range u.Checked.Asked {
		i := slices.IndexFunc(secrets, func(s state.Secret) bool { return s.Name == name })
		switch {
		case i < 0:
			out = append(out, "there is no secret "+name+"; the operator adds it with `hand secret add "+name+"`")
		case secrets[i].Permission == state.SecretNever:
			out = append(out, "secret "+name+" is at never; the operator changes that with `hand secret allow "+name+" ask`")
		case secrets[i].Value == nil:
			out = append(out, "secret "+name+" has no value; the operator adds it with `hand secret add "+name+"`")
		default:
			if _, err := v.Open(name, secrets[i].Value); err != nil {
				out = append(out, "the value of secret "+name+" cannot be read ("+err.Error()+"); the operator adds it with `hand secret add "+name+"`")
			}
		}
	}
	return strings.Join(out, "; "), nil
}

func (r *runner) mcpConsent(ctx context.Context, st *state.Store, servers []harness.MCPSecretServer, task int64) (map[string]string, error) {
	hashes := map[string]string{}
	if len(servers) == 0 {
		return hashes, nil
	}
	v, err := r.vaultOn(ctx, st)
	if err != nil {
		return nil, err
	}
	values, err := v.Values(ctx)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, srv := range servers {
		u, err := r.mcpAsk(ctx, v, srv, task, values, false)
		if err != nil {
			return nil, err
		}
		problem, err := r.mcpProblem(ctx, v, u)
		if err != nil {
			return nil, err
		}
		switch {
		case problem != "":
			problems = append(problems, "MCP server "+mcpSecretName(srv.Name, values)+": "+problem)
		case srv.Shared != nil:
			if hashes[srv.Name], err = mcpSecretHash(ctx, st, *srv.Shared, u); err != nil {
				return nil, err
			}
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%w: attempt start: nothing started; %s", state.ErrConflict, strings.Join(problems, ". "))
	}
	return hashes, nil
}

func mcpSecretHash(ctx context.Context, st *state.Store, svc harness.MCPService, u state.SecretUse) (string, error) {
	secrets, err := st.Secrets(ctx)
	if err != nil {
		return "", err
	}
	var sealed [][]byte
	for _, s := range secrets {
		if slices.Contains(u.Checked.Asked, s.Name) {
			sealed = append(sealed, s.Value)
		}
	}
	b, err := json.Marshal([]any{u.Checked.Files, u.SearchPath, sealed})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return svc.Hash() + hex.EncodeToString(sum[:8]), nil
}

func (r *runner) mcpStart(ctx context.Context, v *fleetVault, srv harness.MCPSecretServer, caller state.SecretUse) (state.SecretUse, []string, []string, error) {
	fail := func(err error) (state.SecretUse, []string, []string, error) {
		return state.SecretUse{}, nil, nil, err
	}
	values, err := v.Values(ctx)
	if err != nil {
		return fail(err)
	}
	cards, err := r.mcpMatched(ctx, v.st, srv)
	if err != nil {
		return fail(err)
	}
	search := absoluteSearch(r.env.Getenv("PATH"))
	allowed := slices.DeleteFunc(cards, func(p state.SecretUse) bool { return p.Answer != state.GrantAllow })
	if len(allowed) > 0 {
		search = allowed[0].SearchPath
		allowed = slices.DeleteFunc(allowed, func(p state.SecretUse) bool { return p.SearchPath != search })
	}
	u, _, err := r.mcpSecretUse(ctx, v.st, srv, search, values)
	if err != nil {
		return fail(err)
	}
	u.Who, u.TaskID, u.AttemptID = caller.Who, caller.TaskID, caller.AttemptID
	u, given, err := v.st.StartServerUse(ctx, u, useIDs(allowed), state.SecretRequest{Open: v.Open})
	if err != nil {
		return fail(fmt.Errorf("the start could not be recorded, so nothing started: %w", err))
	}
	if u.State != state.UseFinished {
		problem, err := r.mcpProblem(ctx, v, u)
		if err != nil {
			return fail(err)
		}
		return fail(fmt.Errorf("%w: MCP server %s does not start: %s", state.ErrConflict, mcpSecretName(srv.Name, values), problem))
	}
	env := slices.DeleteFunc(shortEnviron(r.environ()), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return sameEnvName(name, "PATH")
	})
	env = withEnv(env, append([]string{"PATH=" + u.SearchPath}, srv.Literal()...)...)
	for i, ref := range u.Secrets {
		env = withEnv(env, ref.Env+"="+given[i])
	}
	return u, env, append(values, given...), nil
}

func (r *runner) mcpWatchSecrets(ctx context.Context, cancel context.CancelCauseFunc, st *state.Store, refs []state.SecretRef) {
	tick := time.NewTicker(mcpIdleTick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		secrets, err := st.Secrets(ctx)
		if err != nil {
			continue
		}
		for _, ref := range refs {
			if !slices.ContainsFunc(secrets, func(s state.Secret) bool {
				return s.Name == ref.Name && s.Value != nil && s.Permission != state.SecretNever
			}) {
				cancel(errMCPSecret)
				return
			}
		}
	}
}

func cmdMCPRun(r *runner, args []string) error {
	fs := flags("mcp _run")
	file := fs.String("file", "", "the set file that declares the server")
	root := fs.String("root", "", "the Hand root that holds the secret key")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	if err := r.needHome(); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.ctx())
	attempt, top, hereErr := r.attemptHere(ctx)
	if errors.Is(hereErr, state.ErrConflict) {
		return hereErr
	}
	if hereErr != nil && *root != "" {
		r.root = filepath.Clean(*root)
	}
	f, err := harness.ReadMCPFile(*file)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(f.Secrets, func(s harness.MCPSecretServer) bool { return s.Name == pos[0] && s.Shared == nil })
	if i < 0 {
		return fmt.Errorf("%w: the set declares no server %s with a secret that a worker starts", state.ErrConflict, harness.MCPName(pos[0], "server"))
	}
	v, err := r.vault(ctx)
	if err != nil {
		return err
	}
	defer v.st.Close()
	caller, err := r.secretCaller(ctx, v.st, attempt, top, hereErr)
	if err != nil {
		return err
	}
	u, env, _, err := r.mcpStart(ctx, v, f.Secrets[i], caller)
	if err != nil {
		return err
	}
	if err := v.st.Close(); err != nil {
		return err
	}
	err = runMCPServer(findProgram(u.Command[0], u.Folder, u.SearchPath), u.Command, u.Folder, env)
	if code, ok := processExitCode(err); ok {
		return exitStatus{code}
	}
	if err != nil {
		return fmt.Errorf("MCP server %s could not be started; does its file have a `#!` line, and may you run it?", f.Secrets[i].Name)
	}
	return nil
}

func mcpCard(srv harness.MCPSecretServer) func(state.SecretUse) string {
	return func(u state.SecretUse) string {
		task := state.TaskRef(u.TaskID)
		var given []string
		for _, ref := range u.Secrets {
			given = append(given, ref.Name+", as "+ref.Env)
		}
		words := func(argv []string) string {
			out := make([]string, len(argv))
			for i, a := range argv {
				out[i] = visibleWord(a)
			}
			return strings.Join(out, " ")
		}
		label, names := "Secret", strings.Join(u.Checked.Asked, ", ")
		if len(given) > 1 {
			label = "Secrets"
		}
		kind := "each worker starts its own"
		if srv.Shared != nil {
			kind = "one for all workers"
		}
		fields := [][2]string{{label, strings.Join(given, "; ")}, {"Server", srv.Name + " (" + kind + ")"}, {"Command", words(u.Command)}}
		if bridge := mcpBridge(srv); bridge != nil {
			fields = append(fields, [2]string{"Through", words(bridge)})
		}
		if literal := srv.Literal(); len(literal) > 0 {
			fields = append(fields, [2]string{"Env", words(literal)})
		}
		fields = append(fields, [2]string{"Folder", visible(u.Folder)},
			[2]string{"Checked", checkedFiles(u.Checked.Files) + ". Files the program opens or downloads are not checked."},
			[2]string{"Use", state.SecretUseRef(u.ID)})
		notes := map[string]string{
			state.GrantAllow:  "every task's workers get this exact server until the entry or a checked file changes",
			state.GrantNotNow: "no worker starts with this server",
			state.GrantNever:  "nothing gets " + names + " until you change this on the host",
		}
		var options []string
		if len(u.Checked.Asked) > 1 {
			options = append(options, "Never takes one secret at a time: set each on the Secrets page of the Hand window on the host or with `hand secret allow` in a terminal there.", "")
		}
		for _, c := range state.OfferedChoices(u) {
			options = append(options, c.Key+". "+c.Label+" — "+notes[c.Grant])
		}
		return cardBody(task+" asks to allow MCP server "+clipRunes(srv.Name, 40)+" with "+clipRunes(names, 40), fields, options...)
	}
}

func mcpCheckSecrets(r *runner, sets []harness.MCPSetInfo) ([][]string, error) {
	var rows [][]string
	var v *fleetVault
	var values []string
	ctx := r.ctx()
	for _, s := range sets {
		if s.Error != "" {
			continue
		}
		path, err := harness.MCPPath(r.home, filepath.Join("mcp", s.File+".json"))
		if err != nil {
			continue
		}
		f, err := harness.ReadMCPFile(path)
		if err != nil {
			return nil, err
		}
		for _, srv := range f.Secrets {
			if v == nil {
				if v, err = r.vault(ctx); err != nil {
					return nil, err
				}
				defer v.st.Close()
				if values, err = v.Values(ctx); err != nil {
					return nil, err
				}
			}
			u, err := r.mcpAsk(ctx, v, srv, 0, values, true)
			problem := ""
			var unread mcpUnread
			if err == nil {
				problem, err = r.mcpProblem(ctx, v, u)
			} else if errors.As(err, &unread) {
				problem, err = unread.Error(), nil
			}
			if err != nil {
				return nil, err
			}
			if problem != "" {
				rows = append(rows, []string{s.Name, "mcpServers." + mcpSecretName(srv.Name, values), problem})
			}
		}
	}
	return rows, nil
}
