package board

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/taskscope"
)

const (
	apiVersion = 1
	apiPrefix  = "/api/v1"
)

var denyIn = regexp.MustCompile(`^(\d{1,3}):(\d{2})$`)

var supervisorRef = regexp.MustCompile(`^s[1-9][0-9]*$`)

type apiRoute struct {
	method string
	path   string
	handle func(*Board) http.HandlerFunc // nil where apiServe answers the path before the mux
}

var apiRoutes = []apiRoute{
	{http.MethodGet, "", func(b *Board) http.HandlerFunc { return b.apiUnknown }},
	{http.MethodGet, "/session", func(b *Board) http.HandlerFunc { return b.apiSession }},
	{http.MethodGet, "/events", func(b *Board) http.HandlerFunc { return b.apiEvents }},
	{http.MethodGet, "/runners", func(b *Board) http.HandlerFunc { return b.apiRunners }},
	{http.MethodGet, "/runner/orders", func(b *Board) http.HandlerFunc { return b.apiRunnerOrders }},
	{http.MethodGet, "/runner/orders/{id}/files/{n}", func(b *Board) http.HandlerFunc { return b.apiRunnerAttached }},
	{http.MethodGet, "/status", func(b *Board) http.HandlerFunc { return b.apiStatus }},
	{http.MethodGet, "/models", func(b *Board) http.HandlerFunc { return b.apiModels }},
	{http.MethodGet, "/timeline", func(b *Board) http.HandlerFunc { return b.apiTimeline }},
	{http.MethodGet, "/tasks", func(b *Board) http.HandlerFunc { return b.apiTasks }},
	{http.MethodGet, "/tasks/search", func(b *Board) http.HandlerFunc { return b.apiTaskSearch }},
	{http.MethodGet, "/history/search", func(b *Board) http.HandlerFunc { return b.apiHistorySearch }},
	{http.MethodGet, "/history/{ref}", func(b *Board) http.HandlerFunc { return b.apiHistoryEntry }},
	{http.MethodGet, "/links", func(b *Board) http.HandlerFunc { return b.apiLinks }},
	{http.MethodGet, "/doc/{path...}", func(b *Board) http.HandlerFunc { return b.apiDoc }},
	{http.MethodGet, "/inbox/{name}", func(b *Board) http.HandlerFunc { return b.apiInbox }},
	{http.MethodGet, "/alerts", func(b *Board) http.HandlerFunc { return b.apiAlerts }},
	{http.MethodGet, "/phone", func(b *Board) http.HandlerFunc { return b.apiPhone }},
	{http.MethodGet, "/projects", func(b *Board) http.HandlerFunc { return b.apiProjects }},
	{http.MethodGet, "/skills", func(b *Board) http.HandlerFunc { return b.apiSkills }},
	{http.MethodGet, "/gc", func(b *Board) http.HandlerFunc { return b.apiGC }},
	{http.MethodGet, "/accounts", func(b *Board) http.HandlerFunc { return b.apiAccounts }},
	{http.MethodGet, "/accounts/logins", func(b *Board) http.HandlerFunc { return b.apiLogins }},
	{http.MethodGet, "/accounts/sign-in", func(b *Board) http.HandlerFunc { return b.apiSignIn }},
	{http.MethodGet, "/mcp", func(b *Board) http.HandlerFunc { return b.apiMCP }},
	{http.MethodGet, "/secrets", func(b *Board) http.HandlerFunc { return b.apiSecrets }},
	{http.MethodGet, "/secret/{name}/history", func(b *Board) http.HandlerFunc { return b.apiSecretHistory }},
	{http.MethodGet, "/task/{id}", func(b *Board) http.HandlerFunc { return b.apiTask }},
	{http.MethodGet, "/attempt/{id}", func(b *Board) http.HandlerFunc { return b.apiAttempt }},
	{http.MethodGet, "/decision/{id}", func(b *Board) http.HandlerFunc { return b.apiDecision }},
	{http.MethodGet, "/report/{id}", func(b *Board) http.HandlerFunc { return b.apiReport }},
	{http.MethodPost, "/pair", nil},
	{http.MethodPost, "/runner/pair", nil},
	{http.MethodPost, "/runner/batch", func(b *Board) http.HandlerFunc { return b.apiRunnerBatch }},
	{http.MethodPost, "/runner/file", func(b *Board) http.HandlerFunc { return b.apiRunnerFile }},
	{http.MethodPost, "/runner/orders/{id}/result", func(b *Board) http.HandlerFunc { return b.apiRunnerResult }},
	{http.MethodPost, "/runner/sign-in/open", func(b *Board) http.HandlerFunc { return b.apiRunnerSignInOpen }},
	{http.MethodPost, "/runner/sign-in/screen", func(b *Board) http.HandlerFunc { return b.apiRunnerSignInScreen }},
	{http.MethodPost, "/runner/sign-in/input", func(b *Board) http.HandlerFunc { return b.apiRunnerSignInInput }},
	{http.MethodPost, "/runners/link", func(b *Board) http.HandlerFunc { return b.apiRunnersLink }},
	{http.MethodPost, "/inbox", func(b *Board) http.HandlerFunc { return b.apiInboxUpload }},
	{http.MethodPost, "/phone/app", func(b *Board) http.HandlerFunc { return b.apiPhoneApp }},
	{http.MethodPost, "/phone/revoke", func(b *Board) http.HandlerFunc { return b.apiPhoneRevoke }},
	{http.MethodPost, "/accounts/share", func(b *Board) http.HandlerFunc { return b.apiAccountShare }},
	{http.MethodPost, "/accounts/spare", func(b *Board) http.HandlerFunc { return b.apiAccountSpare }},
	{http.MethodPost, "/accounts/check", func(b *Board) http.HandlerFunc { return b.apiMachineCheck }},
	{http.MethodPost, "/accounts/add", func(b *Board) http.HandlerFunc { return b.apiLoginAdd }},
	{http.MethodPost, "/accounts/remove", func(b *Board) http.HandlerFunc { return b.apiLoginRemove }},
	{http.MethodPost, "/accounts/default", func(b *Board) http.HandlerFunc { return b.apiLoginDefault }},
	{http.MethodPost, "/accounts/fill", func(b *Board) http.HandlerFunc { return b.apiAccountFill }},
	{http.MethodPost, "/accounts/sign-in", func(b *Board) http.HandlerFunc { return b.apiSignInStart }},
	{http.MethodPost, "/accounts/sign-in/input", func(b *Board) http.HandlerFunc { return b.apiSignInInput }},
	{http.MethodPost, "/accounts/sign-in/stop", func(b *Board) http.HandlerFunc { return b.apiSignInStop }},
	{http.MethodPost, "/secrets", func(b *Board) http.HandlerFunc { return b.apiSecretAdd }},
	{http.MethodPost, "/secret/{name}/value", func(b *Board) http.HandlerFunc { return b.apiSecretValue }},
	{http.MethodPost, "/secret/{name}/allow", func(b *Board) http.HandlerFunc { return b.apiSecretAllow }},
	{http.MethodPost, "/secret/{name}/remove", func(b *Board) http.HandlerFunc { return b.apiSecretRemove }},
	{http.MethodPost, "/use/{id}/output", func(b *Board) http.HandlerFunc { return b.apiSecretOutput }},
	{http.MethodPost, "/decision/{id}/secret", func(b *Board) http.HandlerFunc { return b.apiSecretCard }},
	{http.MethodPost, "/session/revoke", func(b *Board) http.HandlerFunc { return b.apiSessionRevoke }},
	{http.MethodPost, "/message", func(b *Board) http.HandlerFunc { return b.apiMessage }},
	{http.MethodPost, "/supervisor/start", func(b *Board) http.HandlerFunc { return b.apiStart }},
	{http.MethodPost, "/supervisor/resume", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiControl(w, r, "resume") }
	}},
	{http.MethodPost, "/supervisor/stop", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiControl(w, r, "stop") }
	}},
	{http.MethodPost, "/supervisor/interrupt", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiControl(w, r, "interrupt") }
	}},
	{http.MethodPost, "/supervisor/force", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiControl(w, r, "force") }
	}},
	{http.MethodPost, "/supervisor/switch", func(b *Board) http.HandlerFunc { return b.apiSwitch }},
	{http.MethodPost, "/models/refresh", func(b *Board) http.HandlerFunc { return b.apiRefreshModels }},
	{http.MethodPost, "/supervisor/keys", func(b *Board) http.HandlerFunc { return b.apiKeys }},
	{http.MethodPost, "/skills/sync", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiSkillsAction(w, r, "sync") }
	}},
	{http.MethodPost, "/skills/update", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiSkillsAction(w, r, "update") }
	}},
	{http.MethodPost, "/skills/propose", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiSkillsAction(w, r, "propose") }
	}},
	{http.MethodPost, "/skills/add", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiSkillsAction(w, r, "add") }
	}},
	{http.MethodPost, "/skills/remove", func(b *Board) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { b.apiSkillsAction(w, r, "remove") }
	}},
	{http.MethodPost, "/gc", func(b *Board) http.HandlerFunc { return b.apiGCRemove }},
	{http.MethodPost, "/mcp/default", func(b *Board) http.HandlerFunc { return b.apiMCPDefault }},
	{http.MethodPost, "/attempt/{id}/keys", func(b *Board) http.HandlerFunc { return b.apiAttemptKeys }},
	{http.MethodPost, "/attempt/{id}/clean", func(b *Board) http.HandlerFunc { return b.apiAttemptClean }},
	{http.MethodPost, "/decision/{id}/answer", func(b *Board) http.HandlerFunc { return b.apiAnswer }},
	{http.MethodPost, "/report/{id}/ack", func(b *Board) http.HandlerFunc { return b.apiAck }},
}

var apiFallbacks = []apiRoute{
	{http.MethodPost, "/phone/code", func(b *Board) http.HandlerFunc { return b.apiUnknown }},
	{http.MethodGet, "/", func(b *Board) http.HandlerFunc { return b.apiUnknown }},
	{http.MethodPost, "/", func(b *Board) http.HandlerFunc { return b.apiMethod }},
	{http.MethodPost, "", func(b *Board) http.HandlerFunc { return b.apiMethod }},
}

func (b *Board) APIPatterns() []string { return slices.Clone(b.mux.patterns) }

type APIFleet struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type APIEnvelope struct {
	Version     int      `json:"version"`
	Fleet       APIFleet `json:"fleet"`
	Cursor      string   `json:"cursor"`
	GeneratedAt string   `json:"generated_at"`
	Receipt     string   `json:"receipt,omitempty"`
	Warn        string   `json:"warn,omitempty"`
	Data        any      `json:"data"`
}

type APIError struct {
	Status  int    `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Warn    string `json:"warn,omitempty"`
}

type APIErrorResponse struct {
	Error APIError `json:"error"`
}

type APISession struct {
	CSRF string `json:"csrf"`
}

type APIGauge struct {
	Text  string `json:"text"`
	Level string `json:"level"`
	Pct   int    `json:"pct"`
}

type APISupervisor struct {
	Ref        string   `json:"ref"`
	Harness    string   `json:"harness"`
	Account    string   `json:"account,omitempty"`
	Model      string   `json:"model,omitempty"`
	Effort     string   `json:"effort,omitempty"`
	Status     string   `json:"status"`
	EndedAt    string   `json:"ended_at,omitempty"`
	Live       bool     `json:"live"`
	Pending    int      `json:"pending"`
	Resumable  bool     `json:"resumable"`
	Blocked    bool     `json:"blocked,omitempty"`
	Keys       *APIKeys `json:"keys,omitempty"`
	Ask        *APIAsk  `json:"ask,omitempty"`
	Held       bool     `json:"held,omitempty"`
	ResumeHold string   `json:"resume_hold,omitempty"`
	Switching  string   `json:"switching,omitempty"`
	Reason     string   `json:"reason,omitempty"`
}

type APIKeys struct {
	Revision int64  `json:"revision"`
	Digest   string `json:"digest"`
	Pressed  int64  `json:"pressed"`
}

type APIAsk struct {
	Question string         `json:"question"`
	Options  []APIAskOption `json:"options"`
}

type APIAskOption struct {
	Label string   `json:"label"`
	Keys  []string `json:"keys"`
}

type APITaskCounts struct {
	Active    int `json:"active"`
	Inbox     int `json:"inbox"`
	Done      int `json:"done"`
	Abandoned int `json:"abandoned"`
}

type APINeed struct {
	Kind        string          `json:"kind"`
	Ref         string          `json:"ref,omitempty"`
	Title       string          `json:"title,omitempty"`
	Word        string          `json:"word"`
	Tone        string          `json:"tone"`
	Task        string          `json:"task,omitempty"`
	Project     string          `json:"project,omitempty"`
	Decision    string          `json:"decision,omitempty"`
	Report      string          `json:"report,omitempty"`
	Attempt     string          `json:"attempt,omitempty"`
	AttemptMeta *APINeedAttempt `json:"attempt_meta,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	Next        string          `json:"next,omitempty"`
	Headline    string          `json:"headline,omitempty"`
	Status      string          `json:"status,omitempty"`
	CreatedAt   string          `json:"created_at,omitempty"`
	Excerpt     string          `json:"excerpt,omitempty"`
	Cut         bool            `json:"cut,omitempty"`
	DenyAt      string          `json:"deny_at,omitempty"`
	Options     []APIAskOption  `json:"options,omitempty"`
	Keys        *APINeedKeys    `json:"keys,omitempty"`
}

type APINeedAttempt struct {
	Ref     string `json:"ref"`
	Harness string `json:"harness"`
	Account string `json:"account,omitempty"`
	Model   string `json:"model,omitempty"`
	Status  string `json:"status"`
	EndedAt string `json:"ended_at,omitempty"`
}

type APINeedKeys struct {
	Options  []APIAskOption `json:"options"`
	Revision int64          `json:"revision"`
	Digest   string         `json:"digest"`
	Pressed  int64          `json:"pressed"`
}

type APINeeds struct {
	Waiting      int       `json:"waiting"`
	More         int       `json:"more"`
	Worst        string    `json:"worst,omitempty"`
	WorstWord    string    `json:"worst_word,omitempty"`
	WorstCount   int       `json:"worst_count"`
	Cleared      string    `json:"cleared,omitempty"`
	Summary      string    `json:"summary,omitempty"`
	ClearedToday int       `json:"cleared_today,omitempty"`
	Items        []APINeed `json:"items"`
}

type APIStatus struct {
	Supervisor   *APISupervisor `json:"supervisor,omitempty"`
	AgentState   string         `json:"agent_state"`
	ComposerHint string         `json:"composer_hint"`
	Pill         string         `json:"pill"`
	Line         string         `json:"line"`
	Gauge        APIGauge       `json:"gauge"`
	Compactions  int            `json:"compactions"`
	Needs        APINeeds       `json:"needs"`
	Tasks        APITaskCounts  `json:"tasks"`
	Projects     int            `json:"projects"`
	Limits       []APILimit     `json:"limits"`
	Shares       []APIShare     `json:"shares"`
	ShareFault   string         `json:"share_fault,omitempty"`
	Screens      bool           `json:"screens_in_cursor"`
	Machines     []APIMachine   `json:"machines,omitempty"`
	workerSum    uint64
}

type APILimit struct {
	Harness  string   `json:"harness"`
	Account  string   `json:"account,omitempty"`
	Provider string   `json:"provider"`
	Since    string   `json:"since"`
	Until    string   `json:"until,omitempty"`
	Stopped  []string `json:"stopped"`
}

type APIShot struct {
	N       int    `json:"n"`
	Name    string `json:"name"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Size    string `json:"size,omitempty"`
	Href    string `json:"href,omitempty"`
	Image   bool   `json:"image,omitempty"`
	Missing bool   `json:"missing,omitempty"`
}

type APIEntry struct {
	Role      string     `json:"role"`
	At        string     `json:"at,omitempty"`
	Text      string     `json:"text,omitempty"`
	No        int        `json:"no,omitempty"`
	Ref       string     `json:"ref,omitempty"`
	Model     string     `json:"model,omitempty"`
	Delivery  string     `json:"delivery,omitempty"`
	Delivered string     `json:"delivered,omitempty"`
	Input     int64      `json:"input,omitempty"`
	Queued    bool       `json:"queued,omitempty"`
	Wakes     []APIEntry `json:"wakes,omitempty"`
	Shots     []APIShot  `json:"shots,omitempty"`

	Status       string   `json:"status,omitempty"`
	AnsweredAt   string   `json:"answered_at,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	ReasonDetail string   `json:"reason_detail,omitempty"`
	ReasonKeys   []string `json:"reason_keys,omitempty"`
}

type APIWorking struct {
	Ref   string `json:"ref"`
	Since string `json:"since"`
	On    string `json:"on"`
	From  string `json:"from,omitempty"`
	Last  string `json:"last,omitempty"`
	Input int64  `json:"input,omitempty"`
}

type APITimeline struct {
	Live    bool        `json:"live"`
	Older   int         `json:"older"`
	Note    string      `json:"note,omitempty"`
	Working *APIWorking `json:"working,omitempty"`
	Entries []APIEntry  `json:"entries"`
}

type APIDeliverable struct {
	Ref  string `json:"ref"`
	Kind string `json:"kind"`
	Href string `json:"href,omitempty"`
}

type APIWaits struct {
	Ref    string `json:"ref"`
	Due    string `json:"due"`
	Every  string `json:"every,omitempty"`
	Note   string `json:"note,omitempty"`
	Status string `json:"status"`
	Waits  bool   `json:"waits"`
}

type APIAttempt struct {
	Ref       string `json:"ref"`
	Task      string `json:"task"`
	Harness   string `json:"harness"`
	Account   string `json:"account,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Continues string `json:"continues,omitempty"`
	CreatedAt string `json:"created_at"`
	EndedAt   string `json:"ended_at,omitempty"`
	CleanedAt string `json:"cleaned_at,omitempty"`
	Kept      string `json:"kept,omitempty"`
	Machine   string `json:"machine,omitempty"`
}

type APITaskRow struct {
	Ref        string          `json:"ref"`
	Title      string          `json:"title"`
	Project    string          `json:"project"`
	Status     string          `json:"status"`
	State      string          `json:"state"`
	Agent      string          `json:"agent,omitempty"`
	Attempt    *APIAttempt     `json:"attempt,omitempty"`
	Delivered  *APIDeliverable `json:"delivered,omitempty"`
	Waits      *APIWaits       `json:"waits,omitempty"`
	FinishedAt string          `json:"finished_at,omitempty"`
	Parent     string          `json:"parent,omitempty"`
	Children   int             `json:"children,omitempty"`
}

type APIAttemptRow struct {
	APIAttempt
	State string `json:"state"`
}

type APITaskGroup struct {
	Name  string       `json:"name"`
	Count int          `json:"count"`
	Tasks []APITaskRow `json:"tasks"`
}

type APITasks struct {
	All           bool           `json:"all"`
	Hidden        int            `json:"hidden"`
	FinishedCount int            `json:"finished_count"`
	Groups        []APITaskGroup `json:"groups"`
}

type APITaskSearchRow struct {
	APITaskRow
	UpdatedAt     string `json:"updated_at"`
	OpenDecisions int    `json:"open_decisions,omitempty"`
}

type APITaskSearchGroup struct {
	Day   string             `json:"day"`
	Name  string             `json:"name"`
	Count int                `json:"count"`
	Tasks []APITaskSearchRow `json:"tasks"`
}

type APITaskSearch struct {
	Q        string               `json:"q"`
	Status   string               `json:"status"`
	Project  string               `json:"project"`
	Since    string               `json:"since"`
	Until    string               `json:"until"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
	Total    int                  `json:"total"`
	Pages    int                  `json:"pages"`
	Groups   []APITaskSearchGroup `json:"groups"`
}

type APIHistoryNear struct {
	Ref        string `json:"ref"`
	Who        string `json:"who"`
	At         string `json:"at"`
	Supervisor string `json:"supervisor,omitempty"`
	Text       string `json:"text"`
}

type APIHistoryHit struct {
	APIHistoryNear
	Task    string           `json:"task,omitempty"`
	Context []APIHistoryNear `json:"context"`
}

type APIHistorySearch struct {
	Q       string          `json:"q"`
	Who     string          `json:"who"`
	Since   string          `json:"since"`
	Task    string          `json:"task"`
	Limit   int             `json:"limit"`
	Context int             `json:"context"`
	Total   int             `json:"total"`
	More    bool            `json:"more"`
	Hits    []APIHistoryHit `json:"hits"`
}

type APIHistoryEntry struct {
	Ref        string `json:"ref"`
	Who        string `json:"who"`
	At         string `json:"at"`
	Supervisor string `json:"supervisor,omitempty"`
	Task       string `json:"task,omitempty"`
	Text       string `json:"text"`
	Truncated  bool   `json:"truncated"`
}

type APIProjects struct {
	Projects []string `json:"projects"`
}

type APITask struct {
	Ref        string `json:"ref"`
	Title      string `json:"title"`
	Goal       string `json:"goal,omitempty"`
	Project    string `json:"project"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	Parent     string `json:"parent,omitempty"`
}

type APIDecision struct {
	Ref        string `json:"ref"`
	Task       string `json:"task"`
	Status     string `json:"status"`
	Pill       string `json:"pill,omitempty"`
	Headline   string `json:"headline"`
	Question   string `json:"question"`
	Answer     string `json:"answer,omitempty"`
	AnsweredBy string `json:"answered_by,omitempty"`
	CreatedAt  string `json:"created_at"`
	ClosedAt   string `json:"closed_at,omitempty"`
	Multi      bool   `json:"multi"`
	PR         *APIPR `json:"pr,omitempty"`
}

type APIPR struct {
	URL       string `json:"url"`
	Commit    string `json:"commit"`
	Checks    string `json:"checks"`
	Approve   string `json:"approve"`
	Override  bool   `json:"override,omitempty"`
	NoteBelow bool   `json:"note_below,omitempty"`
}

type APIReport struct {
	Ref       string `json:"ref"`
	Task      string `json:"task"`
	Attempt   string `json:"attempt"`
	Status    string `json:"status"`
	Summary   string `json:"summary"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	AckedAt   string `json:"acked_at,omitempty"`
	AckedBy   string `json:"acked_by,omitempty"`
}

type APIEvent struct {
	Seq    int64  `json:"seq"`
	At     string `json:"at"`
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
	Task   string `json:"task,omitempty"`
}

type APITaskDetail struct {
	Task          APITask          `json:"task"`
	Pill          string           `json:"pill"`
	Delivered     []APIDeliverable `json:"delivered"`
	Waits         *APIWaits        `json:"waits,omitempty"`
	OpenDecisions []APIDecision    `json:"open_decisions"`
	Decisions     []APIDecision    `json:"decisions"`
	Unread        []APIReport      `json:"unread"`
	Reports       []APIReport      `json:"reports"`
	MoreReports   bool             `json:"more_reports"`
	Attempts      []APIAttemptRow  `json:"attempts"`
	Events        []APIEvent       `json:"events"`
	MoreEvents    bool             `json:"more_events"`
	Usage         *APIUsage        `json:"usage,omitempty"`
	Children      []APITaskRow     `json:"children,omitempty"`
	Attachments   []APITaskFile    `json:"attachments,omitempty"`
}

type APIUsage struct {
	Known      bool  `json:"known"`
	Input      int64 `json:"input,omitempty"`
	CacheWrite int64 `json:"cache_write,omitempty"`
	CacheRead  int64 `json:"cache_read,omitempty"`
	Output     int64 `json:"output,omitempty"`
	Total      int64 `json:"total,omitempty"`
}

type APITurn struct {
	Role   string `json:"role"`
	Text   string `json:"text"`
	At     string `json:"at"`
	Queued bool   `json:"queued,omitempty"`
}

type APITranscript struct {
	Shown    bool      `json:"shown"`
	More     bool      `json:"more"`
	Note     string    `json:"note,omitempty"`
	Model    string    `json:"model,omitempty"`
	Answered string    `json:"answered,omitempty"`
	Turns    []APITurn `json:"turns"`
}

type APIDoing struct {
	Text string `json:"text"`
	At   string `json:"at,omitempty"`
}

type APIAttemptDetail struct {
	Attempt     APIAttempt       `json:"attempt"`
	Task        APITask          `json:"task"`
	State       string           `json:"state"`
	Brief       string           `json:"brief,omitempty"`
	ModelNote   string           `json:"model_note,omitempty"`
	Duration    string           `json:"duration"`
	Reports     []APIReport      `json:"reports"`
	MoreReports bool             `json:"more_reports"`
	Events      []APIEvent       `json:"events"`
	MoreEvents  bool             `json:"more_events"`
	Delivered   []APIDeliverable `json:"delivered"`
	Transcript  APITranscript    `json:"transcript"`
	Doing       *APIDoing        `json:"doing,omitempty"`
	Dirty       *APIDirty        `json:"dirty,omitempty"`
}

type APIDirty struct {
	Paths  []string `json:"paths"`
	Total  int      `json:"total"`
	Digest string   `json:"digest"`
}

type APIOption struct {
	Key         string      `json:"key"`
	Label       string      `json:"label"`
	Note        string      `json:"note,omitempty"`
	Value       string      `json:"value"`
	Recommended bool        `json:"recommended,omitempty"`
	Other       bool        `json:"other,omitempty"`
	Long        bool        `json:"long,omitempty"`
	Picture     *APIPicture `json:"picture,omitempty"`
}

type APIPicture struct {
	Caption string `json:"caption"`
	Path    string `json:"path"`
}

type APIDecisionDetail struct {
	Decision APIDecision   `json:"decision"`
	Task     APITask       `json:"task"`
	Body     string        `json:"body"`
	Options  []APIOption   `json:"options"`
	Secret   *APISecretAsk `json:"secret,omitempty"`
}

type APIReportDetail struct {
	Report    APIReport        `json:"report"`
	Task      APITask          `json:"task"`
	Delivered []APIDeliverable `json:"delivered"`
}

type APIModel struct {
	Name       string   `json:"name"`
	Text       string   `json:"text"`
	Efforts    []string `json:"efforts,omitempty"`
	Unverified bool     `json:"unverified,omitempty"`
	Selected   bool     `json:"selected,omitempty"`
}

type APIModelGroup struct {
	Label  string     `json:"label"`
	Models []APIModel `json:"models"`
}

type APIHarness struct {
	Name     string          `json:"name"`
	Groups   []APIModelGroup `json:"groups"`
	Efforts  []string        `json:"efforts,omitempty"`
	Note     string          `json:"note,omitempty"`
	Missing  string          `json:"missing,omitempty"`
	Model    string          `json:"model,omitempty"`
	Effort   string          `json:"effort,omitempty"`
	Accounts []string        `json:"accounts,omitempty"`
}

type APIModels struct {
	Harnesses  []APIHarness `json:"harnesses"`
	Current    string       `json:"current,omitempty"`
	Model      string       `json:"model,omitempty"`
	Effort     string       `json:"effort,omitempty"`
	ModelNote  string       `json:"model_note,omitempty"`
	Switching  string       `json:"switching,omitempty"`
	Drop       string       `json:"drop,omitempty"`
	DropRef    string       `json:"drop_ref,omitempty"`
	Switchable bool         `json:"switchable,omitempty"`
	Resumable  bool         `json:"resumable,omitempty"`
}

func apiPath(path string) bool {
	return path == apiPrefix || strings.HasPrefix(path, apiPrefix+"/")
}

func (b *Board) apiServe(w http.ResponseWriter, r *http.Request) {
	if !b.o.Controls || proxied(r) {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the API answers only on a loopback board or to a paired Companion")
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == apiPrefix+"/pair" {
		if deviceLogin(r) == "" {
			b.apiFail(w, http.StatusForbidden, "forbidden", "a Companion pairs through the API only from a peer with its own key")
			return
		}
		b.apiPair(w, r)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == runnerPrefix+"/pair" {
		if deviceLogin(r) == "" {
			b.apiFail(w, http.StatusForbidden, "forbidden", "a runner pairs through the API only from a peer with its own key")
			return
		}
		b.apiRunnerPair(w, r)
		return
	}
	if runnerPath(r.URL.Path) {
		b.apiServeRunner(w, r)
		return
	}
	s, fault := b.session(r)
	if fault != signedIn {
		b.apiFail(w, http.StatusUnauthorized, "unauthorized", "this request needs the board's session cookie")
		return
	}
	if peerOf(r) != nil && (s.Device == nil || !strings.HasPrefix(s.Device.Login, "iroh:")) {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the API answers on the peer listener only to a Companion paired with its own key")
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), sessionKey{}, s))
	markAuthed(w)
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost:
	default:
		w.Header().Set("Allow", apiAllow(r))
		b.apiFail(w, http.StatusMethodNotAllowed, "method_not_allowed", "the v1 API takes GET and HEAD, and POST on its action paths")
		return
	}
	b.mux.ServeHTTP(w, r)
}

func actor(ctx context.Context, host string) string {
	s, _ := ctx.Value(sessionKey{}).(session)
	if s.Device == nil {
		return host
	}
	name := strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsGraphic(r) || r == '(' || r == ')' {
			return -1
		}
		return r
	}, s.Device.Name))
	if name == "" {
		return "phone"
	}
	return "phone (" + name + ")"
}

func apiAllow(r *http.Request) string {
	p := strings.TrimPrefix(r.URL.Path, apiPrefix)
	get, post := false, false
	for _, rt := range apiRoutes {
		if !apiRouteMatch(rt.path, p) {
			continue
		}
		if rt.method == http.MethodPost {
			post = true
		} else {
			get = true
		}
	}
	switch {
	case get && post:
		return "GET, HEAD, POST"
	case post:
		return "POST"
	}
	return "GET, HEAD"
}

func apiRouteMatch(pattern, path string) bool {
	if pattern == "" {
		return path == ""
	}
	ps, qs := strings.Split(pattern, "/"), strings.Split(path, "/")
	if rest := strings.HasSuffix(pattern, "...}"); rest && len(qs) >= len(ps) {
		qs = append(qs[:len(ps)-1], "x")
	} else if len(ps) != len(qs) {
		return false
	}
	for i, s := range ps {
		if s != qs[i] && !(strings.HasPrefix(s, "{") && qs[i] != "") {
			return false
		}
	}
	return true
}

func (b *Board) apiSession(w http.ResponseWriter, r *http.Request) {
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	b.apiOK(w, f, since, APISession{CSRF: b.csrf(r.Context())})
}

func (b *Board) apiCSRF(w http.ResponseWriter, r *http.Request) bool {
	s, _ := r.Context().Value(sessionKey{}).(session)
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Hand-CSRF")), []byte(s.CSRF)) != 1 {
		b.apiFail(w, http.StatusForbidden, "csrf_required", "the X-Hand-CSRF header is missing or wrong; read the session's token first")
		return false
	}
	return true
}

type apiAnswerBody struct {
	Choice      string   `json:"choice"`
	Choices     []string `json:"choices"`
	Note        string   `json:"note"`
	Attachments []string `json:"attachments"`
}

type apiMessageBody struct {
	Text        json.RawMessage `json:"text"`
	Attachments []string        `json:"attachments"`
}

type apiKeysBody struct {
	Keys     []string `json:"keys"`
	Revision *int64   `json:"revision"`
	Digest   string   `json:"digest"`
	After    *int64   `json:"after"`
	Ref      string   `json:"ref"`
}

type apiAttemptCleanBody struct {
	Discard bool   `json:"discard"`
	Digest  string `json:"digest"`
}

type apiAttemptKeysBody struct {
	Key      string `json:"key"`
	Revision *int64 `json:"revision"`
	After    *int64 `json:"after"`
	Screen   string `json:"screen"`
}

type APIPairedFleet struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	CookieName  string `json:"cookie_name"`
	CookieValue string `json:"cookie_value"`
}

type APIPaired struct {
	Fleets []APIPairedFleet `json:"fleets"`
	Missed int              `json:"missed"`
}

type apiControlBody struct {
	Ref string `json:"ref"`
}

type apiStartBody struct {
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Account string `json:"account"`
}

type apiSwitchBody struct {
	Ref     string `json:"ref"`
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Cancel  bool   `json:"cancel"`
}

type apiHarnessBody struct {
	Harness string `json:"harness"`
}

// APIAccepted is an action's answer when it went through but its result could
// not be read back; the answer's warn says so and the client refreshes.
type APIAccepted struct {
	Accepted bool `json:"accepted"`
}

const (
	apiStatusUnread       = "the action went through, but the status could not be read"
	apiConversationUnread = "the message was sent, but the conversation could not be read"
	apiAnswerUnread       = "the answer was saved, but its decision could not be read"
	apiAckUnread          = "the report was marked read, but its detail could not be read"
	apiPressUnread        = "the press went through, but the attempt could not be read"
	apiCleanUnread        = "the worktree was cleaned, but the attempt could not be read"
	apiModelsUnread       = "the refresh started, but the model lists could not be read"
)

const startingAnyway = "; starting anyway"

// apiReply is what an action's answer says next to its data: the Board's own
// words for a receipt and for a warning, carried as the X-Hand-Receipt and
// X-Hand-Warn headers the page's toast reads and as the same fields in JSON.
type apiReply struct {
	receipt string
	warn    string
}

func (r apiReply) send(w http.ResponseWriter) {
	if r.receipt != "" {
		w.Header().Set("X-Hand-Receipt", url.PathEscape(r.receipt))
	}
	if r.warn != "" {
		w.Header().Set("X-Hand-Warn", url.PathEscape(r.warn))
	}
}

func (r apiReply) and(warn string) apiReply {
	switch {
	case warn == "":
	case r.warn == "":
		r.warn = warn
	default:
		r.warn += "; " + warn
	}
	return r
}

func (r apiReply) unread(what string, err error) apiReply {
	return r.and(what + ": " + Scrub(err.Error()) + "; refresh to see it")
}

func apiReplyOf(w http.ResponseWriter) (receipt, warn string) {
	un := func(name string) string {
		v := w.Header().Get(name)
		if v == "" {
			return ""
		}
		if u, err := url.PathUnescape(v); err == nil {
			return u
		}
		return v
	}
	return un("X-Hand-Receipt"), un("X-Hand-Warn")
}

func (b *Board) apiAnswer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	id, err := pathID(r, "d")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
	if err != nil || len(raw) > 64<<10 {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object under 64 KiB")
		return
	}
	var in apiAnswerBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send a JSON object with choice and note")
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with choice and note")
		return
	}
	d, err := b.st.Decision(ctx, id)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	choice, note := strings.TrimSpace(in.Choice), strings.TrimSpace(in.Note)
	opts := options(d.Body())
	valid := map[string]bool{}
	for _, o := range opts {
		valid[o.Value] = true
	}
	var chosen []string
	if d.Multi {
		if choice != "" {
			in.Choices = append([]string{choice}, in.Choices...)
		}
		seen := map[string]bool{}
		for _, raw := range in.Choices {
			value := strings.TrimSpace(raw)
			if !valid[value] {
				b.apiFail(w, http.StatusBadRequest, "bad_request", "choices must be options of this decision")
				return
			}
			if !seen[value] {
				seen[value] = true
				chosen = append(chosen, value)
			}
		}
	} else {
		if len(in.Choices) > 1 {
			b.apiFail(w, http.StatusBadRequest, "bad_request", "this decision takes one choice")
			return
		}
		if len(in.Choices) == 1 {
			other := strings.TrimSpace(in.Choices[0])
			if !valid[other] {
				b.apiFail(w, http.StatusBadRequest, "bad_request", "choices must be options of this decision")
				return
			}
			if choice != "" && choice != other {
				b.apiFail(w, http.StatusBadRequest, "bad_request", "this decision takes one choice")
				return
			}
			choice = other
		}
		if choice != "" {
			chosen = []string{choice}
		}
	}
	if len(chosen) == 0 && note == "" && len(in.Attachments) == 0 {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "pick an option or write an answer")
		return
	}
	if note == "" && asksForANote(opts, chosen) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "write your answer: that option asks for one")
		return
	}
	if len(in.Attachments) > 0 && d.Status != state.DecisionOpen {
		b.apiFailErr(w, fmt.Errorf("%w: decision %s is %s", state.ErrConflict, state.DecisionRef(id), d.Status))
		return
	}
	filesOnly := len(in.Attachments) > 0 && note == "" && !strings.Contains(strings.Join(chosen, "; "), "\n")
	note, ok := b.apiAttach(w, note, in.Attachments)
	if !ok {
		return
	}
	answer := strings.TrimSpace(strings.Join(chosen, "; ") + "\n\n" + strings.TrimSpace(note))
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	card, isCard, err := b.st.SecretCard(ctx, id)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	var to int64
	undelivered := ""
	if isCard {
		grant := state.ChosenGrant(card, strings.Join(chosen, "; "))
		if s, _ := ctx.Value(sessionKey{}).(session); grant == state.GrantAlways && s.Device != nil {
			b.apiFail(w, http.StatusForbidden, "forbidden", "a paired Companion cannot choose Always for this secret; choose it in the Hand window on the host or in a terminal there")
			return
		}
		d, err = b.st.AnswerSecret(ctx, id, answer, actor(ctx, "operator (desktop)"), grant)
	} else if filesOnly {
		d, err = b.st.AnswerFilesOnly(ctx, id, answer, actor(ctx, "operator (desktop)"))
	} else if len(chosen) == 0 {
		d, err = b.st.Answer(ctx, id, answer, actor(ctx, "operator (desktop)"))
	} else {
		held, heldErr := flock.Held(filepath.Join(b.o.Home, "watch.lock"))
		d, to, undelivered, err = b.st.AnswerRouted(ctx, id, answer, actor(ctx, "operator (desktop)"), heldErr == nil && held)
	}
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	receipt := state.DecisionRef(id) + " answered · no supervisor is running; it waits"
	if ref, running := b.supRef(ctx); running {
		receipt = state.DecisionRef(id) + " answered · " + ref + " reads it now"
	}
	if to != 0 && undelivered == "" {
		receipt = state.DecisionRef(id) + " answered · Hand sends it to " + state.AttemptRef(to)
	}
	reply := apiReply{receipt: receipt}.and(d.ApprovalMiss())
	b.apiMutationOK(w, f, ctx, reply, apiAnswerUnread, func() (any, error) { return b.apiDecisionData(ctx, id) })
}

func (b *Board) apiPair(w http.ResponseWriter, r *http.Request) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send the pairing request as application/json")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4096+1))
	if err != nil || len(raw) > 4096 {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object under 4 KiB")
		return
	}
	var in map[string]*string
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil || len(in) != 2 || in["code"] == nil || in["name"] == nil {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send a JSON object with exactly code and name, both strings")
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with code and name")
		return
	}
	code := *in["code"]
	name := *in["name"]
	if strings.ContainsFunc(name, unicode.IsControl) || utf8.RuneCountInString(strings.TrimSpace(name)) > state.MaxDeviceName {
		b.apiFail(w, http.StatusBadRequest, "bad_name", fmt.Sprintf("a Companion's name is at most %d characters and has no control character", state.MaxDeviceName))
		return
	}
	f, err := b.st.Fleet(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	res, set := b.redeem(remote(r), code, b.now())
	if res != pairOK {
		x := pairFailure[res]
		b.apiFail(w, x.status, x.code, x.text)
		return
	}
	rd, paired, failed := b.pairSet(r, set, name)
	if len(paired) == 0 {
		if len(set) == 1 {
			b.apiFailErr(w, failed)
			return
		}
		b.apiFail(w, http.StatusInternalServerError, "internal", "No fleet could be paired, and the code is spent. Show a new link in the Hand window on the host.")
		return
	}
	out := APIPaired{Fleets: make([]APIPairedFleet, len(paired)), Missed: len(set) - len(paired)}
	for i, p := range paired {
		out.Fleets[i] = APIPairedFleet{ID: p.ID, Name: p.Name, CookieName: companionCookieName(p.ID, false), CookieValue: strconv.FormatInt(p.Device, 10) + "." + rd.secret}
	}
	b.apiOK(w, f, "", out)
}

func (b *Board) apiAck(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	id, err := pathID(r, "r")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if _, err := b.st.AckReport(ctx, id, actor(ctx, "operator (desktop)")); err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiMutationOK(w, f, ctx, apiReply{receipt: state.ReportRef(id) + " marked read"}, apiAckUnread, func() (any, error) { return b.apiReportData(ctx, id) })
}

func (b *Board) apiMessage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	if b.o.Control == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
	if err != nil || len(raw) > 64<<10 {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object under 64 KiB")
		return
	}
	var in apiMessageBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send a JSON object with text")
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with text")
		return
	}
	var text string
	if len(in.Text) > 0 || len(in.Attachments) == 0 {
		if text, err = apiMessageText(in.Text); err != nil {
			b.apiFail(w, http.StatusBadRequest, "bad_request", "send a JSON object with text")
			return
		}
	}
	text, ok := b.apiAttach(w, text, in.Attachments)
	if !ok {
		return
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if err := state.CheckMessage(text); err != nil {
		b.apiFailErr(w, err)
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	warn, err := b.o.Control(ctx, "supervisor", "send", "--text", text)
	reply := apiReply{warn: warn}
	if err != nil {
		reply.send(w)
		b.apiFailErr(w, err)
		return
	}
	tl, err := b.apiTimelineData(ctx, url.Values{})
	if err != nil {
		reply.unread(apiConversationUnread, err).send(w)
		b.apiOK(w, f, "", APIAccepted{Accepted: true})
		return
	}
	reply.send(w)
	b.apiOK(w, f, "", tl)
}

// apiObject reads one JSON object under the same limit and shape every action
// body keeps; an empty body leaves v at its zero value.
func (b *Board) apiObject(w http.ResponseWriter, r *http.Request, v any, bad string) bool {
	return b.apiObjectStrict(w, r, v, bad, false)
}

func (b *Board) apiObjectStrict(w http.ResponseWriter, r *http.Request, v any, bad string, strict bool) bool {
	return b.apiObjectUnder(w, r, v, bad, strict, 64<<10)
}

func (b *Board) apiObjectUnder(w http.ResponseWriter, r *http.Request, v any, bad string, strict bool, most int) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(most)+1))
	if err != nil || len(raw) > most {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	if strict && bytes.TrimSpace(raw)[0] != '{' {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(v); err != nil {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return false
	}
	return true
}

// apiRejected answers the sentence the board's own banner prints for an
// invalid harness, model or effort, without the error's kind in front of it.
func (b *Board) apiRejected(w http.ResponseWriter, err error) {
	b.apiFail(w, http.StatusBadRequest, "bad_request", strings.TrimPrefix(err.Error(), state.ErrInvalid.Error()+": "))
}

func (b *Board) apiStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	if b.o.Control == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return
	}
	var in apiStartBody
	if !b.apiObjectStrict(w, r, &in, "send one JSON object with harness, model, effort and account", true) {
		return
	}
	h, m, e := strings.TrimSpace(in.Harness), strings.TrimSpace(in.Model), strings.TrimSpace(in.Effort)
	args, warn := []string{"supervisor", "start"}, ""
	switch {
	case h == "":
		if m != "" || e != "" {
			b.apiFail(w, http.StatusBadRequest, "bad_request", "give a harness to start with a model or an effort")
			return
		}
		if _, ok, err := b.st.LatestSupervisor(ctx); err != nil {
			b.apiFailErr(w, err)
			return
		} else if !ok {
			b.apiFail(w, http.StatusConflict, "conflict", "there is no earlier supervisor to copy; give a harness, model and effort")
			return
		}
	default:
		spec := harness.Spec{Harness: h, Model: m, Effort: e}
		if !slices.Contains(state.Harnesses, h) {
			b.apiRejected(w, fmt.Errorf("%w: harness %q must be one of %s", state.ErrInvalid, h, strings.Join(state.Harnesses, ", ")))
			return
		}
		if err := harness.CheckSupervisor(spec); err != nil {
			b.apiRejected(w, err)
			return
		}
		why, err := harness.Check(spec, b.o.Harness)
		if err != nil {
			b.apiRejected(w, err)
			return
		}
		if why.Text != "" && !why.Unread {
			b.apiFail(w, http.StatusBadRequest, "bad_request", strings.TrimSuffix(why.Text, startingAnyway))
			return
		}
		warn = why.Text
		args = append(args, "--harness", h)
		if m != "" {
			args = append(args, "--model", m)
		}
		if e != "" {
			args = append(args, "--effort", e)
		}
	}
	if account := strings.TrimSpace(in.Account); account != "" {
		args = append(args, "--account", account)
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	why, err := b.o.Control(ctx, args...)
	reply := apiReply{receipt: "Starting the supervisor…", warn: warn}
	if err != nil {
		reply.and(why).send(w)
		b.apiFailErr(w, err)
		return
	}
	b.apiControlOK(w, f, ctx, reply.and(why))
}

func (b *Board) apiSwitch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	if b.o.Control == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return
	}
	var in apiSwitchBody
	if !b.apiObject(w, r, &in, "send one JSON object with ref, harness, model, effort and cancel") {
		return
	}
	ref := strings.TrimSpace(in.Ref)
	if !supervisorRef.MatchString(ref) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "give the supervisor the status showed, as ref")
		return
	}
	h, m, e := strings.TrimSpace(in.Harness), strings.TrimSpace(in.Model), strings.TrimSpace(in.Effort)
	args, receipt := []string{"supervisor", "switch", "--expect", ref}, "Switch applied"
	switch {
	case in.Cancel:
		args, receipt = append(args, "--cancel"), "Switch canceled"
	case h == "" && m == "" && e == "":
		b.apiFail(w, http.StatusBadRequest, "bad_request", "give a model or effort")
		return
	default:
		if h != "" {
			if !slices.Contains(state.Harnesses, h) {
				b.apiRejected(w, fmt.Errorf("%w: harness %q must be one of %s", state.ErrInvalid, h, strings.Join(state.Harnesses, ", ")))
				return
			}
			if err := harness.CheckSupervisor(harness.Spec{Harness: h}); err != nil {
				b.apiRejected(w, err)
				return
			}
			args, receipt = append(args, "--harness", h), "Switching to "+h+"…"
		}
		if m != "" {
			args = append(args, "--model", m)
		}
		if e != "" {
			args = append(args, "--effort", e)
		}
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	warn, err := b.o.Control(ctx, args...)
	if err != nil {
		apiReply{warn: warn}.send(w)
		b.apiFailErr(w, err)
		return
	}
	if !in.Cancel && h == "" {
		sup, ok, _ := b.st.LatestSupervisor(ctx)
		switch {
		case ok && sup.Switching():
			receipt = "Switch set for after this turn"
		case strings.Contains(warn, state.NoteLost):
			receipt = "Switch applied, not answered"
		}
	}
	b.apiControlOK(w, f, ctx, apiReply{receipt: receipt, warn: warn})
}

func (b *Board) apiRefreshModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	if s, _ := ctx.Value(sessionKey{}).(session); s.Device != nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "a paired Companion cannot refresh model lists; use the Hand window on the host")
		return
	}
	var in apiHarnessBody
	if !b.apiObject(w, r, &in, "send one JSON object with a harness, or no body to refresh every list") {
		return
	}
	names := refreshable
	if h := strings.TrimSpace(in.Harness); h != "" {
		if !slices.Contains(refreshable, h) {
			b.apiFail(w, http.StatusBadRequest, "bad_request", "refresh the models of claude, codex, agy, copilot, omp or commandcode")
			return
		}
		names = []string{h}
	}
	started, refused := b.beginRefresh(names)
	if started == 0 {
		b.apiFail(w, http.StatusTooManyRequests, "rate_limited", refused)
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiMutationOK(w, f, ctx, apiReply{receipt: "Refreshing models…"}, apiModelsUnread, func() (any, error) { return b.apiModelsData(ctx) })
}

func (b *Board) apiControl(w http.ResponseWriter, r *http.Request, action string) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	if b.o.Control == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return
	}
	args := []string{"supervisor", action}
	if action == "stop" || action == "interrupt" || action == "force" {
		ref, ok := b.apiControlRef(w, r)
		if !ok {
			return
		}
		args = append(args, "--expect", ref)
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	receipt := "Starting the supervisor…"
	sup, _ := b.supRef(ctx)
	switch action {
	case "stop":
		receipt = sup + " stopping"
	case "interrupt":
		receipt = "Interrupt sent to " + sup
	case "force":
		receipt = "Typed into " + sup
	}
	warn, err := b.o.Control(ctx, args...)
	if err != nil {
		apiReply{warn: warn}.send(w)
		b.apiFailErr(w, err)
		return
	}
	b.apiControlOK(w, f, ctx, apiReply{receipt: receipt, warn: warn})
}

func (b *Board) apiControlRef(w http.ResponseWriter, r *http.Request) (string, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
	if err != nil || len(raw) > 64<<10 {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with the supervisor the status showed")
		return "", false
	}
	var in apiControlBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with the supervisor the status showed")
		return "", false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with the supervisor the status showed")
		return "", false
	}
	if !supervisorRef.MatchString(in.Ref) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with the supervisor the status showed")
		return "", false
	}
	return in.Ref, true
}

func (b *Board) apiControlOK(w http.ResponseWriter, f state.Fleet, ctx context.Context, reply apiReply) {
	out, err := b.apiStatusData(ctx)
	if err != nil {
		reply.unread(apiStatusUnread, err).send(w)
		b.apiOK(w, f, "", APIAccepted{Accepted: true})
		return
	}
	reply.send(w)
	b.apiOK(w, f, "", out)
}

func (b *Board) apiKeys(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	if b.o.Control == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
	if err != nil || len(raw) > 64<<10 {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object under 64 KiB")
		return
	}
	var in apiKeysBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with keys, revision, digest, after and ref")
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with keys, revision, digest, after and ref")
		return
	}
	if len(in.Keys) == 0 || in.Revision == nil || *in.Revision < 0 || in.After == nil || *in.After < 0 || !digest.MatchString(in.Digest) || !supervisorRef.MatchString(in.Ref) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with keys, revision, digest, after and ref")
		return
	}
	for _, k := range in.Keys {
		if !slices.Contains(state.SupervisorKeys, k) {
			b.apiFail(w, http.StatusBadRequest, "bad_request", "use one of the board's supervisor keys")
			return
		}
	}
	args := []string{"supervisor", "keys", "--revision", strconv.FormatInt(*in.Revision, 10), "--screen", in.Digest, "--after", strconv.FormatInt(*in.After, 10), "--expect", in.Ref}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	sup, _ := b.supRef(ctx)
	warn, err := b.o.Control(ctx, append(args, in.Keys...)...)
	if err != nil {
		apiReply{warn: warn}.send(w)
		b.apiFailErr(w, err)
		return
	}
	b.apiControlOK(w, f, ctx, apiReply{receipt: "Sent " + strings.Join(in.Keys, " ") + " to " + sup, warn: warn})
}

func (b *Board) apiAttemptKeys(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	id, err := pathID(r, "a")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if _, err := b.st.Attempt(ctx, id); err != nil {
		b.apiFailErr(w, err)
		return
	}
	const bad = "send one JSON object with key, revision, after and screen"
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
	if err != nil || len(raw) > 64<<10 {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	var in apiAttemptKeysBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	keys := strings.Fields(in.Key)
	if len(keys) == 0 || in.Revision == nil || *in.Revision < 0 || in.After == nil || *in.After < 0 || (in.Screen != "" && !digest.MatchString(in.Screen)) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	for _, k := range keys {
		if !slices.Contains(state.SupervisorKeys, k) && !(len(k) == 1 && k[0] >= '4' && k[0] <= '9') {
			b.apiFail(w, http.StatusBadRequest, "bad_request", "use one of the board's keys")
			return
		}
	}
	args := []string{"attempt", "keys", "--revision", strconv.FormatInt(*in.Revision, 10)}
	if in.Screen != "" {
		args = append(args, "--screen", in.Screen)
	}
	args = append(args, "--after", strconv.FormatInt(*in.After, 10), state.AttemptRef(id))
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	warn, err := b.o.Control(ctx, append(args, keys...)...)
	if err != nil {
		apiReply{warn: warn}.send(w)
		b.apiFailErr(w, err)
		return
	}
	b.apiMutationOK(w, f, ctx, apiReply{receipt: "Sent " + strings.Join(keys, " ") + " to " + state.AttemptRef(id), warn: warn}, apiPressUnread, func() (any, error) { return b.apiAttemptData(ctx, id) })
}

func (b *Board) apiAttemptClean(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.apiCSRF(w, r) {
		return
	}
	if b.o.Control == nil || b.o.Dirty == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the board's controls are off")
		return
	}
	id, err := pathID(r, "a")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if _, err := b.st.Attempt(ctx, id); err != nil {
		b.apiFailErr(w, err)
		return
	}
	const bad = "send one JSON object with discard and digest, the digest of the dirty list the attempt showed"
	var in apiAttemptCleanBody
	if !b.apiObjectStrict(w, r, &in, bad, true) {
		return
	}
	if (in.Digest != "" && !digest.MatchString(in.Digest)) || (in.Discard && in.Digest == "") {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	ref := state.AttemptRef(id)
	if in.Digest != "" {
		lines, err := b.o.Dirty(ctx, id)
		if err != nil {
			b.apiFailErr(w, err)
			return
		}
		if dirtyDigest(lines) != in.Digest {
			b.apiFail(w, http.StatusConflict, "conflict", "the worktree of "+ref+" changed since you read it; read it again")
			return
		}
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	args := []string{"attempt", "clean"}
	if in.Discard {
		args = append(args, "--discard")
	}
	warn, err := b.o.Control(ctx, append(args, ref)...)
	if err != nil {
		apiReply{warn: warn}.send(w)
		b.apiFailErr(w, err)
		return
	}
	b.apiMutationOK(w, f, ctx, apiReply{receipt: "Cleaned " + ref, warn: warn}, apiCleanUnread, func() (any, error) { return b.apiAttemptData(ctx, id) })
}

// apiMessageText rejects the text a JSON decoder would quietly change: invalid
// UTF-8 bytes and unpaired surrogate escapes both become U+FFFD.
func apiMessageText(raw json.RawMessage) (string, error) {
	if len(raw) < 2 || raw[0] != '"' || !utf8.Valid(raw) || !surrogatesPaired(raw) {
		return "", errors.New("the text is not a JSON string the board can keep")
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return "", err
	}
	return text, nil
}

func surrogatesPaired(raw []byte) bool {
	for i := 0; i < len(raw); {
		if raw[i] != '\\' {
			i++
			continue
		}
		if i+1 >= len(raw) {
			return false
		}
		if raw[i+1] != 'u' {
			i += 2
			continue
		}
		if i+6 > len(raw) {
			return false
		}
		v, err := strconv.ParseUint(string(raw[i+2:i+6]), 16, 16)
		if err != nil {
			return false
		}
		switch {
		case v < 0xD800 || v > 0xDFFF:
			i += 6
		case v > 0xDBFF || i+12 > len(raw) || raw[i+6] != '\\' || raw[i+7] != 'u':
			return false
		default:
			lo, err := strconv.ParseUint(string(raw[i+8:i+12]), 16, 16)
			if err != nil || lo < 0xDC00 || lo > 0xDFFF {
				return false
			}
			i += 12
		}
	}
	return true
}

func (b *Board) apiMutationOK(w http.ResponseWriter, f state.Fleet, ctx context.Context, reply apiReply, unread string, data func() (any, error)) {
	out, err := data()
	if err != nil {
		reply.unread(unread, err).send(w)
		b.apiOK(w, f, "", APIAccepted{Accepted: true})
		return
	}
	reply.send(w)
	b.apiOK(w, f, "", out)
}

func (b *Board) apiMethod(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "GET, HEAD")
	b.apiFail(w, http.StatusMethodNotAllowed, "method_not_allowed", "only an action path takes POST")
}

func (b *Board) apiStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, cursor, seen, ok := b.apiReadVersion(w, r, func(ctx context.Context, read versionRead) (uint64, error) {
		return b.sharedScreens(ctx, read.workers)
	})
	if !ok {
		return
	}
	data, err := b.apiStatusData(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if data.workerSum != seen {
		cursor = b.apiEncodeCursor(f.ID, 0)
	}
	b.apiRespond(w, f, cursor, data)
}

func (b *Board) apiTimeline(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), r.URL.Query()
	if s := q.Get("before"); s != "" {
		if n, err := strconv.Atoi(s); err != nil || n < 0 {
			b.apiFail(w, http.StatusBadRequest, "bad_request", "before must be a message number")
			return
		}
	}
	f, cursor, ok := b.apiRead(w, r)
	if !ok {
		return
	}
	data, err := b.apiTimelineData(ctx, q)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiRespond(w, f, cursor, data)
}

func (b *Board) apiTasks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, cursor, ok := b.apiRead(w, r)
	if !ok {
		return
	}
	data, err := b.apiTasksData(ctx, r.URL.Query())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiRespond(w, f, cursor, data)
}

func (b *Board) apiTaskSearch(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), r.URL.Query()
	if !b.apiTaskSearchQuery(w, q) {
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	data, err := b.apiTaskSearchData(ctx, q)
	if err != nil {
		if errors.Is(err, state.ErrInvalid) {
			b.apiRejected(w, err)
		} else {
			b.apiFailErr(w, err)
		}
		return
	}
	b.apiOK(w, f, "", data)
}

func (b *Board) apiTaskSearchQuery(w http.ResponseWriter, q url.Values) bool {
	if s := q.Get("status"); s != "" {
		names := make([]string, 0, len(taskscope.Scopes)-1)
		for _, o := range taskscope.Scopes[1:] {
			names = append(names, o.Value)
		}
		if !slices.Contains(names, s) {
			b.apiFail(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("status %q must be one of %s", s, strings.Join(names, ", ")))
			return false
		}
	}
	if s := q.Get("page"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxArchivePage {
			b.apiFail(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("page must be a number from 1 to %d", maxArchivePage))
			return false
		}
	}
	return true
}

var historyTask = regexp.MustCompile(`^t[1-9][0-9]*$`)

func historyNumber(q url.Values, name string, def, lo, hi int) (int, error) {
	v := q.Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%w: %s must be a number from %d to %d", state.ErrInvalid, name, lo, hi)
	}
	return n, nil
}

func (b *Board) apiHistoryQuery(q url.Values) (state.HistoryQuery, error) {
	hq := state.HistoryQuery{Q: q.Get("q"), Who: q.Get("who")}
	var err error
	if hq.Limit, err = historyNumber(q, "limit", 5, 1, state.MaxHistoryLimit); err != nil {
		return hq, err
	}
	if hq.Context, err = historyNumber(q, "context", 0, 0, state.MaxHistoryNear); err != nil {
		return hq, err
	}
	if hq.Since, err = state.ParseSince(q.Get("since"), b.now()); err != nil {
		return hq, err
	}
	if t := q.Get("task"); t != "" {
		if !historyTask.MatchString(t) {
			return hq, fmt.Errorf("%w: task %q must be a task ref like t12", state.ErrInvalid, t)
		}
		if hq.TaskID, err = strconv.ParseInt(t[1:], 10, 64); err != nil {
			return hq, fmt.Errorf("%w: task %q must be a task ref like t12", state.ErrInvalid, t)
		}
	}
	return hq, nil
}

func (b *Board) apiHistorySearch(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), r.URL.Query()
	hq, err := b.apiHistoryQuery(q)
	if err != nil {
		b.apiRejected(w, err)
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	res, err := b.st.SearchHistory(ctx, hq)
	if err != nil {
		if errors.Is(err, state.ErrInvalid) {
			b.apiRejected(w, err)
		} else {
			b.apiFailErr(w, err)
		}
		return
	}
	near := func(e state.HistoryEntry) APIHistoryNear {
		return APIHistoryNear{Ref: e.Ref, Who: e.Who, At: e.At, Supervisor: e.Supervisor, Text: e.Text}
	}
	out := APIHistorySearch{Q: hq.Q, Who: hq.Who, Since: q.Get("since"), Task: q.Get("task"), Limit: hq.Limit, Context: hq.Context, Total: res.Total, More: res.Total > len(res.Hits), Hits: make([]APIHistoryHit, 0, len(res.Hits))}
	for _, h := range res.Hits {
		hit := APIHistoryHit{APIHistoryNear: near(h.HistoryEntry), Task: h.Task, Context: make([]APIHistoryNear, 0, len(h.Context))}
		for _, c := range h.Context {
			hit.Context = append(hit.Context, near(c))
		}
		out.Hits = append(out.Hits, hit)
	}
	b.apiOK(w, f, "", out)
}

func (b *Board) apiHistoryEntry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	e, err := b.st.HistoryEntry(ctx, r.PathValue("ref"))
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, "", APIHistoryEntry{Ref: e.Ref, Who: e.Who, At: e.At, Supervisor: e.Supervisor, Task: e.Task, Text: e.Text, Truncated: e.Truncated})
}

func (b *Board) apiProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, cursor, ok := b.apiRead(w, r)
	if !ok {
		return
	}
	projects, err := b.st.Projects(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	names := make([]string, 0, len(projects))
	for _, p := range projects {
		names = append(names, p.Name)
	}
	b.apiRespond(w, f, cursor, APIProjects{Projects: names})
}

func (b *Board) apiTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "t")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if _, err := b.st.Task(ctx, id); err != nil {
		b.apiFailErr(w, err)
		return
	}
	var usage state.Usage
	f, cursor, _, ok := b.apiReadVersion(w, r, func(ctx context.Context, _ versionRead) (uint64, error) {
		var err error
		usage, err = b.taskUsage(ctx, id)
		if err != nil {
			return 0, err
		}
		sum := fnv.New64a()
		_, _ = fmt.Fprintf(sum, "%d\x00%d\x00%d\x00%d", usage.Input, usage.CacheWrite, usage.CacheRead, usage.Output)
		return sum.Sum64(), nil
	})
	if !ok {
		return
	}
	data, err := b.apiTaskData(ctx, id, usage)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiRespond(w, f, cursor, data)
}

func (b *Board) apiAttempt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "a")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	seq, err := b.st.LastEventSeq(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	a, err := b.st.Attempt(ctx, id)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	live, err := b.attemptLive(ctx, a)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	parts := []any{live.Duration, apiDeliverables(live.Delivered), apiTranscript(live.Transcript)}
	if d := apiDoing(live.Doing); d != nil {
		parts = append(parts, d)
	}
	parts = append(parts, live.Dirty)
	raw, err := json.Marshal(parts)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	sum := fnv.New64a()
	_, _ = fmt.Fprintf(sum, "%s\x00%s\x00%d\x00%d\x00%s", f.Name, r.URL.Path, b.boot, seq, raw)
	cursor := b.apiEncodeCursor(f.ID, sum.Sum64())
	if since == cursor {
		w.Header().Set("X-Hand-Cursor", cursor)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	data, err := b.apiAttemptDetail(ctx, a, live)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiRespond(w, f, cursor, data)
}

func (b *Board) apiDecision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "d")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if _, err := b.st.Decision(ctx, id); err != nil {
		b.apiFailErr(w, err)
		return
	}
	f, cursor, ok := b.apiRead(w, r)
	if !ok {
		return
	}
	data, err := b.apiDecisionData(ctx, id)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiRespond(w, f, cursor, data)
}

func (b *Board) apiReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "r")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if _, err := b.st.Report(ctx, id); err != nil {
		b.apiFailErr(w, err)
		return
	}
	f, cursor, ok := b.apiRead(w, r)
	if !ok {
		return
	}
	data, err := b.apiReportData(ctx, id)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiRespond(w, f, cursor, data)
}

func (b *Board) apiModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	data, err := b.apiModelsData(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, since, data)
}

func (b *Board) apiUnknown(w http.ResponseWriter, r *http.Request) {
	b.apiFail(w, http.StatusNotFound, "not_found", "there is no such API route")
}

func (b *Board) apiSince(w http.ResponseWriter, r *http.Request) (state.Fleet, string, bool) {
	f, err := b.st.Fleet(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return state.Fleet{}, "", false
	}
	since := strings.TrimSpace(r.URL.Query().Get("since"))
	if since == "" {
		return f, "", true
	}
	if !b.apiDecodeCursor(f.ID, since) {
		b.apiFail(w, http.StatusBadRequest, "bad_cursor", "the change cursor is not one this board issued")
		return state.Fleet{}, "", false
	}
	return f, since, true
}

func (b *Board) apiOK(w http.ResponseWriter, f state.Fleet, since string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	sum := fnv.New64a()
	_, _ = sum.Write([]byte(f.Name + "\x00"))
	_, _ = sum.Write(raw)
	b.apiSend(w, f, since, b.apiEncodeCursor(f.ID, sum.Sum64()), raw)
}

func (b *Board) apiRead(w http.ResponseWriter, r *http.Request) (state.Fleet, string, bool) {
	f, cursor, _, ok := b.apiReadVersion(w, r, nil)
	return f, cursor, ok
}

func (b *Board) apiReadVersion(w http.ResponseWriter, r *http.Request, own func(context.Context, versionRead) (uint64, error)) (state.Fleet, string, uint64, bool) {
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return f, "", 0, false
	}
	read, err := b.sharedVersion(r.Context())
	var seen uint64
	if err == nil && own != nil {
		seen, err = own(r.Context(), read)
	}
	if err != nil {
		b.apiFailErr(w, err)
		return f, "", 0, false
	}
	q := r.URL.Query()
	q.Del("since")
	sum := fnv.New64a()
	_, _ = fmt.Fprintf(sum, "%s\x00%s\x00%s\x00%#v\x00%d", f.Name, r.URL.Path, q.Encode(), read.version, seen)
	cursor := b.apiEncodeCursor(f.ID, sum.Sum64())
	if since == cursor {
		w.Header().Set("X-Hand-Cursor", cursor)
		w.WriteHeader(http.StatusNotModified)
		return f, "", 0, false
	}
	return f, cursor, seen, true
}

func (b *Board) apiRespond(w http.ResponseWriter, f state.Fleet, cursor string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiSend(w, f, "", cursor, raw)
}

func (b *Board) apiSend(w http.ResponseWriter, f state.Fleet, since, cursor string, raw []byte) {
	w.Header().Set("X-Hand-Cursor", cursor)
	if since != "" && since == cursor {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	receipt, warn := apiReplyOf(w)
	_ = json.NewEncoder(w).Encode(APIEnvelope{
		Version:     apiVersion,
		Fleet:       APIFleet{ID: f.ID, Name: f.Name},
		Cursor:      cursor,
		GeneratedAt: b.now().UTC().Format(time.RFC3339Nano),
		Receipt:     receipt,
		Warn:        warn,
		Data:        json.RawMessage(raw),
	})
}

func (b *Board) apiFail(w http.ResponseWriter, status int, code, msg string) {
	_, warn := apiReplyOf(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(APIErrorResponse{Error: APIError{Status: status, Code: code, Message: Scrub(msg), Warn: warn}})
}

func (b *Board) apiFailErr(w http.ResponseWriter, err error) {
	status, msg := failure(err)
	b.apiFail(w, status, apiCode(status), msg)
}

func apiCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusConflict:
		return "conflict"
	case http.StatusRequestEntityTooLarge:
		return "too_large"
	case http.StatusInsufficientStorage:
		return "no_space"
	}
	return "internal"
}

func (b *Board) apiCursorTag(payload string) []byte {
	mac := hmac.New(sha256.New, []byte(b.token))
	_, _ = mac.Write([]byte(payload))
	return mac.Sum(nil)[:16]
}

func (b *Board) apiEncodeCursor(fleet string, sum uint64) string {
	payload := fleet + "\x00" + strconv.FormatUint(sum, 16)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(b.apiCursorTag(payload))
}

func (b *Board) apiDecodeCursor(fleet, cursor string) bool {
	head, tag, ok := strings.Cut(cursor, ".")
	if !ok {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil || base64.RawURLEncoding.EncodeToString(raw) != head {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(tag)
	if err != nil || base64.RawURLEncoding.EncodeToString(got) != tag || !hmac.Equal(got, b.apiCursorTag(string(raw))) {
		return false
	}
	id, text, ok := strings.Cut(string(raw), "\x00")
	if !ok || id != fleet {
		return false
	}
	n, err := strconv.ParseUint(text, 16, 64)
	return err == nil && strconv.FormatUint(n, 16) == text
}

func (b *Board) apiStatusData(ctx context.Context) (APIStatus, error) {
	projects, err := b.st.Projects(ctx)
	if err != nil {
		return APIStatus{}, err
	}
	sv, err := b.buildSupervisor(ctx, url.Values{})
	if err != nil {
		return APIStatus{}, err
	}
	needs, err := b.buildNeeds(ctx, sv)
	if err != nil {
		return APIStatus{}, err
	}
	var pressed int64
	if sv.Sup != nil && sv.Blocked {
		pressed, err = b.st.LastKeys(ctx, state.SupervisorRef(sv.Sup.ID))
		if err != nil {
			return APIStatus{}, err
		}
	}
	status := b.buildStatus(ctx, sv)
	counts, err := b.st.CountTasks(ctx)
	if err != nil {
		return APIStatus{}, err
	}
	limits, err := b.apiLimits(ctx)
	if err != nil {
		return APIStatus{}, err
	}
	shares, fault, err := b.apiShares(ctx)
	if err != nil {
		return APIStatus{}, err
	}
	machines, err := b.apiMachines(ctx)
	if err != nil {
		return APIStatus{}, err
	}
	out := APIStatus{
		Machines:     machines,
		Screens:      !slices.ContainsFunc(needs.Waits, func(w waiting) bool { return w.Kind == "worker" && w.Digest == "" }),
		workerSum:    needs.workerSum,
		Supervisor:   apiSupervisor(sv, pressed),
		AgentState:   sv.AgentState,
		ComposerHint: sv.ComposerHint,
		Pill:         sv.Pill,
		Line:         sv.Line,
		Gauge:        APIGauge{Text: status.Gauge.Text, Level: status.Gauge.Level, Pct: status.Gauge.Pct},
		Compactions:  status.Compactions,
		Needs:        apiNeeds(needs, b.now()),
		Tasks: APITaskCounts{
			Active:    counts[state.StatusActive],
			Inbox:     counts[state.StatusInbox],
			Done:      counts[state.StatusDone],
			Abandoned: counts[state.StatusAbandoned],
		},
		Projects:   len(projects),
		Limits:     limits,
		Shares:     shares,
		ShareFault: fault,
	}
	return out, nil
}

func (b *Board) apiLimits(ctx context.Context) ([]APILimit, error) {
	rows, err := b.st.Limits(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]APILimit, 0, len(rows))
	for _, l := range rows {
		item := APILimit{Harness: l.Harness, Account: l.Account, Provider: l.Provider, Since: l.Since.UTC().Format(time.RFC3339), Stopped: append([]string{}, l.Stopped...)}
		if l.Known() {
			item.Until = l.Until.UTC().Format(time.RFC3339)
		}
		out = append(out, item)
	}
	return out, nil
}

func (b *Board) accountOffers(ctx context.Context) (map[string][]string, error) {
	getenv := b.o.Harness.Getenv
	if getenv == nil {
		return nil, nil
	}
	accounts, err := harness.LoadAccounts(getenv)
	if err != nil || len(accounts) == 0 {
		return nil, nil
	}
	defaults, err := b.st.AccountDefaults(ctx)
	if err != nil {
		return nil, err
	}
	byHarness := map[string][]string{}
	for _, a := range accounts {
		byHarness[a.Harness] = append(byHarness[a.Harness], a.Name)
	}
	out := make(map[string][]string, len(byHarness))
	for name, listed := range byHarness {
		if len(listed) == 0 {
			continue
		}
		slices.Sort(listed)
		choice := defaults.Named("", name)
		if !slices.Contains(listed, choice) {
			choice = state.DefaultAccount
		}
		offered := []string{choice}
		if choice != state.DefaultAccount {
			offered = append(offered, state.DefaultAccount)
		}
		for _, n := range listed {
			if n != choice {
				offered = append(offered, n)
			}
		}
		out[name] = offered
	}
	return out, nil
}

func (b *Board) apiModelsData(ctx context.Context) (APIModels, error) {
	sv, err := b.buildSupervisor(ctx, url.Values{"pick": {"1"}})
	if err != nil {
		return APIModels{}, err
	}
	out := APIModels{
		Harnesses:  make([]APIHarness, 0, len(sv.StartHarnesses)),
		Switchable: sv.Switchable,
		Drop:       sv.Drop,
		DropRef:    sv.DropRef,
		Resumable:  sv.Resumable,
		ModelNote:  sv.ModelNote,
	}
	if sv.Sup != nil {
		out.Current, out.Model, out.Effort = sv.Sup.Harness, sv.Sup.Model, sv.Sup.Effort
		out.Switching = sv.Sup.SwitchText()
	}
	offers, err := b.accountOffers(ctx)
	if err != nil {
		return APIModels{}, err
	}
	for _, c := range sv.StartHarnesses {
		h := APIHarness{
			Name:     c.Name,
			Groups:   make([]APIModelGroup, 0, len(c.Groups)),
			Efforts:  c.Efforts,
			Note:     Scrub(c.Note),
			Missing:  Scrub(c.Missing),
			Model:    c.Model,
			Effort:   c.Effort,
			Accounts: offers[c.Name],
		}
		for _, g := range c.Groups {
			group := APIModelGroup{Label: g.Label, Models: make([]APIModel, 0, len(g.Models))}
			for _, m := range g.Models {
				group.Models = append(group.Models, APIModel{
					Name:       m.Name,
					Text:       m.Text,
					Efforts:    strings.Fields(m.Efforts),
					Unverified: m.Unverified,
					Selected:   m.Selected,
				})
			}
			h.Groups = append(h.Groups, group)
		}
		out.Harnesses = append(out.Harnesses, h)
	}
	return out, nil
}

func (b *Board) apiTimelineData(ctx context.Context, q url.Values) (APITimeline, error) {
	sv, err := b.buildSupervisor(ctx, url.Values{})
	if err != nil {
		return APITimeline{}, err
	}
	v, err := b.buildTimeline(ctx, q, sv)
	if err != nil {
		return APITimeline{}, err
	}
	out := APITimeline{Live: true, Older: v.Older, Note: v.Note, Entries: make([]APIEntry, 0, len(v.Entries))}
	if v.Working != nil {
		w := APIWorking{Ref: v.Working.Ref, Since: v.Working.Since, On: v.Working.On, From: v.Working.From, Last: v.Working.Last, Input: v.Working.Input}
		out.Working = &w
	}
	for _, e := range v.Entries {
		out.Entries = append(out.Entries, apiEntry(e))
	}
	return out, nil
}

func (b *Board) apiTasksData(ctx context.Context, q url.Values) (APITasks, error) {
	v, err := b.buildTasks(ctx, q)
	if err != nil {
		return APITasks{}, err
	}
	names, err := b.machineNames(ctx)
	if err != nil {
		return APITasks{}, err
	}
	out := APITasks{All: v.All, Hidden: v.Hidden, FinishedCount: v.FinishedCount, Groups: make([]APITaskGroup, 0, len(v.Groups))}
	for _, g := range v.Groups {
		group := APITaskGroup{Name: g.Name, Count: g.Count, Tasks: make([]APITaskRow, 0, len(g.Checks))}
		for _, c := range g.Checks {
			group.Tasks = append(group.Tasks, apiRow(c, names))
		}
		out.Groups = append(out.Groups, group)
	}
	return out, nil
}

func (b *Board) apiTaskSearchData(ctx context.Context, q url.Values) (APITaskSearch, error) {
	v, err := b.buildArchive(ctx, q)
	if err != nil {
		return APITaskSearch{}, err
	}
	subs, err := b.st.ChildCounts(ctx)
	if err != nil {
		return APITaskSearch{}, err
	}
	names, err := b.machineNames(ctx)
	if err != nil {
		return APITaskSearch{}, err
	}
	out := APITaskSearch{
		Q:        v.Q,
		Status:   q.Get("status"),
		Project:  v.Project,
		Since:    v.Since,
		Until:    v.Until,
		Page:     v.Page,
		PageSize: archivePage,
		Total:    v.Total,
		Pages:    (v.Total + archivePage - 1) / archivePage,
		Groups:   make([]APITaskSearchGroup, 0, len(v.Groups)),
	}
	for _, g := range v.Groups {
		group := APITaskSearchGroup{Day: g.Day, Name: g.Name, Count: g.Count, Tasks: make([]APITaskSearchRow, 0, len(g.Checks))}
		for _, c := range g.Checks {
			c.Subs = subs[c.Task.ID]
			group.Tasks = append(group.Tasks, APITaskSearchRow{
				APITaskRow:    apiRow(c, names),
				UpdatedAt:     c.Task.UpdatedAt,
				OpenDecisions: c.Asked,
			})
		}
		out.Groups = append(out.Groups, group)
	}
	return out, nil
}

func (b *Board) taskUsage(ctx context.Context, id int64) (state.Usage, error) {
	u, err := b.st.TaskUsage(ctx, id)
	if err != nil || b.o.Transcript == nil {
		return u, err
	}
	live, err := b.st.LiveAttempts(ctx)
	if err != nil {
		return u, err
	}
	uctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, a := range live {
		if a.TaskID != id {
			continue
		}
		if lu := b.attemptUsage(uctx, a); lu.Known() {
			u.Input += lu.Input
			u.CacheWrite += lu.CacheWrite
			u.CacheRead += lu.CacheRead
			u.Output += lu.Output
		}
	}
	return u, nil
}

func (b *Board) apiTaskData(ctx context.Context, id int64, u state.Usage) (APITaskDetail, error) {
	t, err := b.st.Task(ctx, id)
	if err != nil {
		return APITaskDetail{}, err
	}
	v, err := b.buildTask(ctx, t)
	if err != nil {
		return APITaskDetail{}, err
	}
	names, err := b.machineNames(ctx)
	if err != nil {
		return APITaskDetail{}, err
	}
	out := APITaskDetail{
		Task:          apiTask(t),
		Pill:          v.Pill,
		Delivered:     make([]APIDeliverable, 0, len(v.Card.Delivered)),
		OpenDecisions: make([]APIDecision, 0, len(v.Card.Decisions)),
		Decisions:     make([]APIDecision, 0, len(v.Decisions)),
		Unread:        make([]APIReport, 0, len(v.Unread)),
		Reports:       make([]APIReport, 0, len(v.Reports)),
		Attempts:      make([]APIAttemptRow, 0, len(v.Attempts)),
		Events:        make([]APIEvent, 0, len(v.Events)),
		MoreReports:   v.MoreReports,
		MoreEvents:    v.MoreEvents,
	}
	if v.Card.Waits != nil {
		w := apiWaits(*v.Card.Waits)
		out.Waits = &w
	}
	for _, d := range v.Card.Delivered {
		out.Delivered = append(out.Delivered, apiDeliverable(d))
	}
	for _, d := range v.Card.Decisions {
		out.OpenDecisions = append(out.OpenDecisions, apiDecision(d, decisionPill[d.Status]))
	}
	for _, d := range v.Decisions {
		out.Decisions = append(out.Decisions, apiDecision(d, decisionPill[d.Status]))
	}
	for _, r := range v.Unread {
		out.Unread = append(out.Unread, apiReport(r))
	}
	for _, r := range v.Reports {
		out.Reports = append(out.Reports, apiReport(r))
	}
	for _, c := range v.Attempts {
		out.Attempts = append(out.Attempts, apiAttemptRow(c, names))
	}
	for _, c := range v.Children {
		out.Children = append(out.Children, apiRow(c, names))
	}
	for _, e := range v.Events {
		out.Events = append(out.Events, apiEvent(e))
	}
	if len(v.Attempts) > 0 {
		out.Usage = &APIUsage{Known: u.Known(), Input: u.Input, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead, Output: u.Output, Total: u.Total()}
	}
	out.Attachments, err = b.apiTaskFiles(ctx, id)
	return out, err
}

func (b *Board) apiAttemptData(ctx context.Context, id int64) (APIAttemptDetail, error) {
	a, err := b.st.Attempt(ctx, id)
	if err != nil {
		return APIAttemptDetail{}, err
	}
	live, err := b.attemptLive(ctx, a)
	if err != nil {
		return APIAttemptDetail{}, err
	}
	return b.apiAttemptDetail(ctx, a, live)
}

func (b *Board) apiAttemptDetail(ctx context.Context, a state.Attempt, live attemptLive) (APIAttemptDetail, error) {
	v, err := b.buildAttempt(ctx, a, live)
	if err != nil {
		return APIAttemptDetail{}, err
	}
	names, err := b.machineNames(ctx)
	if err != nil {
		return APIAttemptDetail{}, err
	}
	out := APIAttemptDetail{
		Attempt:     apiAttempt(v.Attempt, names),
		Task:        apiTask(v.Task),
		State:       v.State,
		Brief:       v.Brief,
		ModelNote:   v.ModelNote,
		Duration:    v.Duration,
		Reports:     make([]APIReport, 0, len(v.Reports)),
		Events:      make([]APIEvent, 0, len(v.Events)),
		Delivered:   apiDeliverables(v.Delivered),
		MoreReports: v.MoreReports,
		MoreEvents:  v.MoreEvents,
		Transcript:  apiTranscript(v.Transcript),
		Doing:       apiDoing(v.Doing),
		Dirty:       live.Dirty,
	}
	for _, r := range v.Reports {
		out.Reports = append(out.Reports, apiReport(r))
	}
	for _, e := range v.Events {
		out.Events = append(out.Events, apiEvent(e))
	}
	return out, nil
}

const maxDirtyPaths = 50

func dirtyDigest(lines []string) string {
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:16])
}

func apiDirty(lines []string) *APIDirty {
	paths := make([]string, min(len(lines), maxDirtyPaths))
	copy(paths, lines)
	return &APIDirty{Paths: paths, Total: len(lines), Digest: dirtyDigest(lines)}
}

func (b *Board) apiDecisionData(ctx context.Context, id int64) (APIDecisionDetail, error) {
	v, err := b.buildDecision(ctx, id)
	if err != nil {
		return APIDecisionDetail{}, err
	}
	opts := options(v.Decision.Body())
	out := APIDecisionDetail{
		Decision: apiDecision(v.Decision, v.Pill),
		Task:     apiTask(v.Task),
		Body:     v.Decision.Body(),
		Options:  make([]APIOption, 0, len(opts)),
	}
	if v.Decision.Status == state.DecisionOpen {
		name, err := b.secretAsked(ctx, id)
		if err != nil {
			return APIDecisionDetail{}, err
		}
		if name != "" {
			out.Secret = &APISecretAsk{Name: name}
		}
	}
	for _, o := range opts {
		ao := APIOption{Key: o.Key, Label: o.Label, Note: o.Note, Value: o.Value, Recommended: o.Recommended, Other: o.Other, Long: o.Long}
		if o.Picture != nil {
			ao.Picture = &APIPicture{Caption: o.Picture.Caption, Path: o.Picture.Path}
		}
		out.Options = append(out.Options, ao)
	}
	return out, nil
}

func (b *Board) apiReportData(ctx context.Context, id int64) (APIReportDetail, error) {
	r, err := b.st.Report(ctx, id)
	if err != nil {
		return APIReportDetail{}, err
	}
	t, err := b.st.Task(ctx, r.TaskID)
	if err != nil {
		return APIReportDetail{}, err
	}
	out := APIReportDetail{Report: apiReport(r), Task: apiTask(t), Delivered: []APIDeliverable{}}
	for _, d := range b.linked(reportDeliverables(r)) {
		out.Delivered = append(out.Delivered, apiDeliverable(d))
	}
	return out, nil
}

func apiSupervisor(v supervisorView, pressed int64) *APISupervisor {
	if v.Sup == nil {
		return nil
	}
	out := &APISupervisor{
		Ref:       v.Ref,
		Harness:   v.Sup.Harness,
		Account:   namedAccount(v.Sup.Account),
		Model:     v.Sup.Model,
		Effort:    v.Sup.Effort,
		Status:    v.Sup.Status,
		EndedAt:   v.Sup.EndedAt,
		Live:      v.Sup.Live(),
		Pending:   v.Pending,
		Resumable: v.Resumable,
		Blocked:   v.Blocked,
		Held:      v.Held,
		Reason:    Scrub(v.Sup.Reason),
	}
	if !v.Sup.Live() {
		out.ResumeHold = v.Sup.ResumeHold
	}
	if v.Blocked {
		out.Keys = &APIKeys{Revision: v.Revision, Digest: v.Digest, Pressed: pressed}
		if v.Stale == "" {
			out.Ask = apiAsk(ask(v.Screen, v.Agent))
		}
	}
	if out.Ref == "" {
		out.Ref = state.SupervisorRef(v.Sup.ID)
	}
	if v.Sup.Switching() {
		out.Switching = v.Sup.SwitchText()
	}
	return out
}

var askSecret = regexp.MustCompile(`(?i)\b(bearer|basic)\s+\S{6,}|\b(sk|pk|ghp|gho|ghs|xox[bap]|AKIA)[-_][A-Za-z0-9_-]{8,}|\b(api[_-]?key|token|secret|passw(or)?d|pwd|authorization)\b\s*[:=]|[A-Za-z0-9+/_-]{32,}`)

const (
	askQuestionMax = 200
	askLabelMax    = 60
	askOptionsMax  = 8
)

func askClip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func apiAsk(card *askCard) *APIAsk {
	if card == nil || !strings.HasSuffix(card.Question, "?") || len(card.Options) > askOptionsMax || askSecret.MatchString(card.Question) {
		return nil
	}
	out := &APIAsk{Question: askClip(Scrub(card.Question), askQuestionMax), Options: make([]APIAskOption, 0, len(card.Options))}
	for _, o := range card.Options {
		keys := strings.Fields(o.Value)
		if len(keys) == 0 || askSecret.MatchString(o.Label) || slices.ContainsFunc(keys, func(k string) bool { return !slices.Contains(state.SupervisorKeys, k) }) {
			return nil
		}
		out.Options = append(out.Options, APIAskOption{Label: askClip(Scrub(o.Label), askLabelMax), Keys: keys})
	}
	return out
}

func apiNeeds(v needsView, now time.Time) APINeeds {
	out := APINeeds{
		Waiting:      v.Waiting,
		More:         v.More,
		Worst:        v.Worst,
		WorstWord:    v.WorstWord,
		WorstCount:   v.WorstCount,
		Cleared:      v.Cleared,
		Summary:      v.Summary,
		ClearedToday: v.ClearedToday,
		Items:        make([]APINeed, 0, len(v.Waits)),
	}
	for _, w := range v.Waits {
		n := apiNeed(w)
		if m := denyIn.FindStringSubmatch(w.Prompt.Deadline); m != nil {
			left, _ := strconv.Atoi(m[1])
			rest, _ := strconv.Atoi(m[2])
			n.DenyAt = now.Add(time.Duration(left*60+rest) * time.Second).UTC().Format(time.RFC3339)
		}
		out.Items = append(out.Items, n)
	}
	return out
}

var idleFor = regexp.MustCompile(`^Supervisor idle for \S+ `)

func apiNeed(w waiting) APINeed {
	out := APINeed{Kind: w.Kind, Ref: w.Ref, Word: w.Word(), Tone: w.Tone()}
	switch w.Kind {
	case "blocked", "worker":
		out.Title = Scrub(w.Title)
		out.Excerpt = w.Screen
		if options, ok := apiNeedOptions(w.Prompt.Options); ok {
			out.Options = options
		}
		if w.Kind == "blocked" || w.Screen != "" {
			out.Keys = apiNeedKeys(w)
		}
	case "limited":
	case "stalled":
		out.Title = idleFor.ReplaceAllString(w.Title, "Supervisor idle ")
	default:
		out.Title = w.Title
	}
	if w.Task.ID != 0 {
		out.Task = state.TaskRef(w.Task.ID)
		out.Project = w.Task.Project
	}
	if w.Decision != nil {
		out.Decision = state.DecisionRef(w.Decision.ID)
		out.Headline = w.Decision.Headline()
		out.Status = w.Decision.Status
		out.CreatedAt = w.Decision.CreatedAt
	}
	if w.Report != nil {
		out.Report = state.ReportRef(w.Report.ID)
		if w.Report.AttemptID != 0 {
			out.Attempt = state.AttemptRef(w.Report.AttemptID)
		}
		out.Status = w.Report.Status
		out.CreatedAt = w.Report.CreatedAt
		out.Excerpt, out.Cut = w.Excerpt, w.Cut
	} else if w.Attempt != nil {
		out.Attempt = state.AttemptRef(w.Attempt.ID)
	}
	if w.Attempt != nil {
		out.AttemptMeta = &APINeedAttempt{
			Ref:     state.AttemptRef(w.Attempt.ID),
			Harness: w.Attempt.Harness,
			Account: namedAccount(w.Attempt.Account),
			Model:   w.Attempt.Model,
			Status:  w.Attempt.Status,
			EndedAt: w.Attempt.EndedAt,
		}
		out.Reason = Scrub(w.Attempt.Reason)
		if w.Kind == "failure" {
			out.CreatedAt = w.Attempt.EndedAt
			out.Next = Scrub(w.Next)
		}
	}
	return out
}

func apiNeedKeys(w waiting) *APINeedKeys {
	options, ok := apiNeedOptions(w.Prompt.Options)
	if !ok || len(options) == 0 {
		options, _ = apiNeedOptions(keyButtons())
	}
	return &APINeedKeys{Options: options, Revision: w.Revision, Digest: w.Digest, Pressed: w.Pressed}
}

func apiNeedOptions(buttons []key) ([]APIAskOption, bool) {
	if len(buttons) > askOptionsMax {
		return nil, false
	}
	out := make([]APIAskOption, 0, len(buttons))
	for _, k := range buttons {
		out = append(out, APIAskOption{Label: askClip(k.Label, askLabelMax), Keys: strings.Fields(k.Name)})
	}
	return out, true
}

func apiWakeText(text string) string {
	const prefix = "wake: "
	if !strings.HasPrefix(text, prefix) {
		return text
	}
	split := strings.Split(strings.TrimPrefix(text, prefix), "; ")
	parts := make([]string, 0, len(split))
	for _, p := range split {
		if n := len(parts); n > 0 && strings.HasPrefix(p, "reported r") && strings.HasSuffix(parts[n-1], "turn ended") {
			parts[n-1] += "; " + p
			continue
		}
		parts = append(parts, p)
	}
	out := make([]string, 0, len(parts))
	drop := false
	for _, line := range parts {
		kind := eventKind.FindString(line)
		if kind == "" || !strings.HasPrefix(line, kind) {
			if !drop {
				out = append(out, line)
			}
			continue
		}
		rest := strings.TrimLeft(strings.TrimPrefix(line, kind), " \t")
		end := strings.IndexAny(rest, " \t:")
		if end < 0 {
			end = len(rest)
		}
		ref := rest[:end]
		detail := strings.TrimLeft(rest[end:], " \t:")
		drop = screenKinds[kind] || fromScreen(detail)
		if drop {
			out = append(out, strings.TrimSpace(kind+" "+ref))
		} else {
			out = append(out, line)
		}
	}
	return prefix + strings.Join(out, "; ")
}

func apiEntry(c chatItem) APIEntry {
	text := c.Text
	switch {
	case c.Role == "hand" && strings.HasPrefix(text, "wake: "):
		text = Scrub(apiWakeText(text))
	case c.Kind != "":
		if screenKinds[c.Kind] || fromScreen(text) {
			text = ""
		} else {
			text = Scrub(text)
		}
	}
	out := APIEntry{
		Role:      c.Role,
		At:        c.At,
		Text:      text,
		No:        c.No,
		Ref:       c.Ref,
		Model:     c.Model,
		Delivery:  c.Delivery,
		Delivered: c.Delivered,
		Input:     c.Input,
		Queued:    c.Queued,

		Status:       c.Status,
		AnsweredAt:   c.Answered,
		Reason:       c.Reason,
		ReasonDetail: c.Detail,
		ReasonKeys:   c.Keys,
	}
	if c.Reason == state.ReasonBlocked || c.Reason == state.ReasonLimited {
		out.ReasonDetail = ""
	}
	for _, w := range c.Wakes {
		out.Wakes = append(out.Wakes, apiEntry(w))
	}
	for _, s := range c.Shots {
		out.Shots = append(out.Shots, APIShot{N: s.N, Name: s.Name, Label: s.Label, Kind: s.Kind, Size: s.Size, Href: s.Href, Image: s.Image, Missing: s.Missing})
	}
	return out
}

func apiRow(c check, machines map[int64]string) APITaskRow {
	out := APITaskRow{
		Ref:        state.TaskRef(c.Task.ID),
		Title:      c.Task.Title,
		Project:    c.Task.Project,
		Status:     c.Task.Status,
		State:      c.State,
		Agent:      c.Agent,
		FinishedAt: c.FinishedAt,
		Parent:     parentRef(c.Task),
		Children:   c.Subs,
	}
	if c.Attempt != nil {
		a := apiAttempt(*c.Attempt, machines)
		out.Attempt = &a
	}
	if c.Delivered != nil {
		d := apiDeliverable(*c.Delivered)
		out.Delivered = &d
	}
	if c.Waits != nil {
		w := apiWaits(*c.Waits)
		out.Waits = &w
	}
	return out
}

func apiAttemptRow(c check, machines map[int64]string) APIAttemptRow {
	out := APIAttemptRow{State: c.State}
	if c.Attempt != nil {
		out.APIAttempt = apiAttempt(*c.Attempt, machines)
	}
	return out
}

func parentRef(t state.Task) string {
	if t.ParentID == 0 {
		return ""
	}
	return state.TaskRef(t.ParentID)
}

func apiTask(t state.Task) APITask {
	return APITask{
		Parent:     parentRef(t),
		Ref:        state.TaskRef(t.ID),
		Title:      t.Title,
		Goal:       t.Goal,
		Project:    t.Project,
		Status:     t.Status,
		CreatedAt:  t.CreatedAt,
		UpdatedAt:  t.UpdatedAt,
		FinishedAt: t.FinishedAt,
	}
}

func namedAccount(account string) string {
	if account == state.DefaultAccount {
		return ""
	}
	return account
}

func apiAttempt(a state.Attempt, machines map[int64]string) APIAttempt {
	out := APIAttempt{
		Ref:       state.AttemptRef(a.ID),
		Task:      state.TaskRef(a.TaskID),
		Harness:   a.Harness,
		Account:   namedAccount(a.Account),
		Model:     a.Model,
		Effort:    a.Effort,
		Status:    a.Status,
		Reason:    Scrub(a.Reason),
		Branch:    a.Branch,
		CreatedAt: a.CreatedAt,
		EndedAt:   a.EndedAt,
		CleanedAt: a.CleanedAt,
		Machine:   machines[a.RunnerID],
	}
	if a.CleanedAt == "" {
		out.Kept = a.Kept
	}
	if a.Continues != 0 {
		out.Continues = state.AttemptRef(a.Continues)
	}
	return out
}

func apiDecision(d state.Decision, pill string) APIDecision {
	var pr *APIPR
	if d.PR.Set() {
		pr = &APIPR{URL: d.PR.URL, Commit: d.PR.Short(), Checks: d.PR.Checks, Approve: d.PR.Approve, Override: d.PR.Override, NoteBelow: d.NoteBelow()}
	}
	return APIDecision{
		PR:         pr,
		Ref:        state.DecisionRef(d.ID),
		Task:       state.TaskRef(d.TaskID),
		Status:     d.Status,
		Pill:       pill,
		Headline:   d.Headline(),
		Question:   d.Question,
		Answer:     d.Answer,
		AnsweredBy: d.AnsweredBy,
		CreatedAt:  d.CreatedAt,
		ClosedAt:   d.ClosedAt,
		Multi:      d.Multi,
	}
}

func apiReport(r state.Report) APIReport {
	attempt := ""
	if r.AttemptID != 0 {
		attempt = state.AttemptRef(r.AttemptID)
	}
	return APIReport{
		Ref:       state.ReportRef(r.ID),
		Task:      state.TaskRef(r.TaskID),
		Attempt:   attempt,
		Status:    r.Status,
		Summary:   r.Summary(),
		Body:      r.Body,
		CreatedAt: r.CreatedAt,
		AckedAt:   r.AckedAt,
		AckedBy:   r.AckedBy,
	}
}

var screenKinds = map[string]bool{
	"attempt.blocked":          true,
	"attempt.limited":          true,
	"supervisor.blocked":       true,
	"supervisor.limited":       true,
	"supervisor.limit_cleared": true,
}

func fromScreen(detail string) bool {
	return strings.Contains(detail, "api error: ") || strings.Contains(detail, "turn ended") && strings.Contains(detail, ": "+state.Refused)
}

func apiEvent(e state.Event) APIEvent {
	out := APIEvent{Seq: e.Seq, At: e.At, Kind: e.Kind}
	if !screenKinds[e.Kind] && !fromScreen(e.Detail) {
		out.Detail = Scrub(e.Detail)
	}
	if e.TaskID != 0 {
		out.Task = state.TaskRef(e.TaskID)
	}
	return out
}

func apiDeliverable(d Deliverable) APIDeliverable {
	if d.Kind == "file" {
		d.Ref = base(d.Ref)
	}
	return APIDeliverable{Ref: d.Ref, Kind: d.Kind, Href: d.Href}
}

func apiDeliverables(ds []Deliverable) []APIDeliverable {
	out := make([]APIDeliverable, 0, len(ds))
	for _, d := range ds {
		out = append(out, apiDeliverable(d))
	}
	return out
}

func apiWaits(t state.Timer) APIWaits {
	out := APIWaits{Ref: state.TimerRef(t.ID), Due: t.Due.UTC().Format(time.RFC3339Nano), Note: t.Note, Status: t.Status, Waits: t.Waits}
	if t.Every > 0 {
		out.Every = t.Every.String()
	}
	return out
}

func apiDoing(d *workerDoing) *APIDoing {
	if d == nil {
		return nil
	}
	return &APIDoing{Text: d.Text, At: d.At}
}

func apiTranscript(v workerView) APITranscript {
	out := APITranscript{
		Shown:    v.Shown,
		More:     v.More,
		Note:     v.Note,
		Model:    v.Model,
		Answered: v.Answered,
		Turns:    make([]APITurn, 0, len(v.Turns)),
	}
	for _, t := range v.Turns {
		out.Turns = append(out.Turns, APITurn{Role: t.Role, Text: t.Text, At: t.At, Queued: t.Queued})
	}
	return out
}
