package board

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

type APIMCP struct {
	Default  string          `json:"default"`
	Projects []APIMCPProject `json:"projects"`
	Sets     []APIMCPSet     `json:"sets"`
	Findings []APIMCPFinding `json:"findings"`
	Services []APIMCPService `json:"services"`
}

type APIMCPService struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Port     int    `json:"port"`
	Since    string `json:"since"`
	Restarts int    `json:"restarts"`
	Attempts int    `json:"attempts"`
}

type APIMCPSet struct {
	Name    string         `json:"name"`
	Servers []APIMCPServer `json:"servers"`
	State   string         `json:"state"`
	Error   string         `json:"error"`
}

type APIMCPServer struct {
	Name   string `json:"name"`
	Shared bool   `json:"shared"`
}

type APIMCPFinding struct {
	Path string `json:"path"`
}

type APIMCPProject struct {
	Name string `json:"name"`
	Set  string `json:"set"`
}

type apiMCPBody struct {
	Project string  `json:"project"`
	Set     *string `json:"set"`
}

func (b *Board) apiMCPData(ctx context.Context) (APIMCP, error) {
	d, err := b.st.MCPDefaults(ctx)
	if err != nil {
		return APIMCP{}, err
	}
	sets, err := harness.ReadMCPSets(b.o.Home)
	if err != nil {
		return APIMCP{}, err
	}
	out := APIMCP{Default: harness.MCPShown(sets, d.Fleet), Projects: make([]APIMCPProject, 0, len(d.Projects)), Sets: make([]APIMCPSet, 0, len(sets)), Findings: []APIMCPFinding{}, Services: []APIMCPService{}}
	for _, p := range d.Projects {
		out.Projects = append(out.Projects, APIMCPProject{Name: p.Name, Set: harness.MCPShown(sets, p.Set)})
	}
	for _, s := range sets {
		set := APIMCPSet{Name: s.Name, Servers: make([]APIMCPServer, 0, len(s.Servers)), State: "ok", Error: s.Error}
		if s.Error != "" {
			set.State = "invalid"
		}
		for _, name := range s.Servers {
			set.Servers = append(set.Servers, APIMCPServer{Name: name, Shared: slices.Contains(s.Shared, name)})
		}
		for _, f := range s.Findings {
			out.Findings = append(out.Findings, APIMCPFinding{Path: f})
		}
		out.Sets = append(out.Sets, set)
	}
	services, err := harness.ReadMCPServices(ctx, b.st, b.o.Home, b.now())
	if err != nil {
		return APIMCP{}, err
	}
	for _, s := range services {
		out.Services = append(out.Services, APIMCPService{Name: s.Shown, State: s.State, Port: s.Port, Since: apiAlertTime(s.Since), Restarts: s.Restarts, Attempts: s.Attempts})
	}
	return out, nil
}

func (b *Board) apiMCP(w http.ResponseWriter, r *http.Request) {
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	data, err := b.apiMCPData(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, since, data)
}

func (b *Board) apiMCPDefault(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	if s, _ := ctx.Value(sessionKey{}).(session); s.Device != nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "a paired Companion cannot change MCP defaults; use the Hand window on the host")
		return
	}
	if b.o.Control == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return
	}
	var in apiMCPBody
	if !b.apiObject(w, r, &in, `send one JSON object like {"set": "browser"}, with "project" for a project's default and "" as the set to clear it`) {
		return
	}
	if in.Set == nil {
		b.apiFail(w, http.StatusBadRequest, "bad_request", `send "set": a set name, "none", or "" to clear`)
		return
	}
	set, project := strings.TrimSpace(*in.Set), strings.TrimSpace(in.Project)
	if set != "" {
		if _, err := harness.MCPDefault(b.o.Home, set); err != nil {
			if errors.Is(err, harness.ErrNoSet) {
				err = fmt.Errorf("%w: no set mcp/%s.json in the fleet home", state.ErrInvalid, set)
			}
			b.apiRejected(w, err)
			return
		}
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	old, err := b.st.SetMCPDefault(ctx, project, set)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	sets, _ := harness.ReadMCPSets(b.o.Home)
	shown := harness.MCPShown(sets, set)
	scope := "Fleet"
	if project != "" {
		scope = "Project " + project
	}
	receipt := scope + " MCP default set to " + shown
	switch {
	case set == "" && old == "":
		receipt = scope + " MCP default already clear"
	case set == "":
		receipt = scope + " MCP default cleared"
	case old == set:
		receipt = scope + " MCP default already " + shown
	}
	b.apiMutationOK(w, f, ctx, apiReply{receipt: receipt}, "the default was saved, but could not be read back", func() (any, error) { return b.apiMCPData(ctx) })
}
