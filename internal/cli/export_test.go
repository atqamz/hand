package cli

import (
	"context"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

var ErrUpdateSteps = errSteps

func NoteUpdate(env Env, root string, rep update.Report, err error) {
	(&runner{env: env}).noteUpdate(root, true, rep, err)
}

func backOff(last, connected time.Duration) time.Duration {
	now := time.Now()
	o := outage{wait: last}
	if connected > 0 {
		o.reached = now.Add(-connected)
	}
	o.backOff(now)
	return o.wait
}

var (
	WakeDigest         = wakeDigest
	CheckReader        = &checkReader
	ReaderLimit        = &readerLimit
	SecretWaitDelay    = &secretWaitDelay
	CardBody           = cardBody
	SkillsLogin        = login
	TrustWait          = &trustWait
	WatcherStartWait   = &watcherStartWait
	TrustConfirm       = &trustConfirm
	TrustGrace         = &trustGrace
	QuietGrace         = &quietGrace
	ScreenWait         = &screenWait
	PrefillWait        = &prefillWait
	SubmitCheck        = &submitCheck
	SendToSupervisor   = sendToSupervisor
	SubmitConfirm      = &submitConfirm
	APICheckWait       = &apiCheckWait
	NoteWait           = &noteWait
	NotifyArgv         = notifyArgv
	WatchExe           = &watchExecutable
	DesktopUnsupported = &desktopUnsupported
	WatcherSweep       = &watcherSweep
	ServePeer          = &servePeer
	RunnerDial         = &runnerDial
	RunnerReport       = &runnerReport
	BuildID            = buildID
	BoardWait          = &boardStartWait
	Reconnect          = &reconnectDelay
	BackOff            = backOff
	LuvusTimeout       = &luvusTimeout
	ModesEnforced      = &modesEnforced
	UpdateMin          = &updateMin
	UpdateHooks        = &updateHooks
	UninstallHooks     = &uninstallHooks
	UnitOS             = &unitOS
	DoctorOS           = &doctorOS
	BoardHint          = boardHint
	RemoveIfSame       = removeIfSame
	AppLink            = appLink
	AcceptTrust        = acceptTrust
	PollEvery          = &pollEvery
	SettleQuiet        = &settleQuiet
	EscGap             = &escGap
	SubmitPoll         = &submitPoll
	LaunchWait         = &launchWait
	ExitWait           = &exitWait
	KillGrace          = &killGrace
	StopGrace          = &stopGrace
	ImportWrite        = &importWriteFile
	RolloverWait       = &rolloverWait
	RolloverPoll       = &rolloverPoll
	RolloverStill      = &rolloverStill
	EventHandled       = &eventHandled
	RunnersLooked      = &runnersLooked
	RunnerWatchEvery   = &runnerWatchEvery
	OrderWait          = &orderWait
	ReapRemoved        = &reapRemoved
	ModelsDue          = &modelsDue
	PreemptEvery       = &preemptEvery
	InterruptSettle    = &interruptSettle
	InterruptPoll      = &interruptPoll
	MCPBackoff         = &mcpBackoff
	MCPIdleTick        = &mcpIdleTick
	MCPReadyWait       = &mcpReadyWait
	MCPAfter           = &mcpAfter
	MCPPortHeld        = &mcpPortHeld
	MCPNextBackoff     = mcpNextBackoff
	CodexListWait      = &codexListWait
	SignInWait         = &signInWait
	SignInStopWait     = &signInStopWait
	MCPOtherAddrs      = mcpOtherAddrs
	MCPAnyAnswers      = mcpAnyAnswers
	AvailableMemory    = &availableMemory
	SlotPoll           = &slotPoll
	SlotNotice         = &slotNotice
)

type SignIns struct{ *signIns }

type SignInTerminal = board.SignInTerminal

func NewSignIns(env Env, home, id string) SignIns { return SignIns{newSignIns(env, "", home, id)} }

func (s SignIns) Start(ctx context.Context, a harness.Account) (SignInTerminal, error) {
	return s.start(ctx, a)
}

func MCPScrub(home, fleetID, name string, err error) error {
	r := &runner{home: home, fleet: state.Fleet{ID: fleetID}}
	return r.mcpScrub(harness.MCPService{Name: name}, err)
}

func Control(env Env, home string) func(context.Context, ...string) (string, error) {
	return control(env, home, "")
}

func EnsureWatcher(ctx context.Context, env Env, home, root, generation string) (bool, error) {
	r := &runner{env: env, home: home, root: root, generation: generation}
	st, err := r.store()
	if err != nil {
		return false, err
	}
	st.Close()
	return r.ensureWatcher(ctx)
}

func Force(ctx context.Context, env Env, home string) error {
	r := &runner{env: env, home: home}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	c, caps, err := r.luvus(context.Background())
	if err != nil {
		return err
	}
	_, _, err = r.force(ctx, st, c, caps, "")
	return err
}

var (
	HostIdentity     = &hostIdentity
	HostName         = hostName
	RealIdentity     = hostIdentity
	HostBeat         = &hostBeatEvery
	HostReleaseWait  = &hostReleaseWait
	HostReleaseEvery = &hostReleaseEvery
	ErrHostLost      = errHostLost
)

func BeatHost(env Env, home string) error { return (&runner{env: env, home: home}).beatHost() }

func ReleaseHost(env Env, home string) error { return (&runner{env: env, home: home}).releaseHost() }

func WritePin(env Env, home string) { (&runner{env: env, home: home}).writePin(home) }

func TakeOver(env Env, home string, stale fleet.HostMarker) error {
	r := &runner{env: env, home: home}
	st, err := state.Open(r.dbPath(), env.Now)
	if err != nil {
		return err
	}
	defer st.Close()
	return r.takeOver(st, stale, r.selfHost())
}

func SkillsHooks(env Env, home, generation string, st *state.Store) (func(context.Context, board.SkillsQuery) (board.APISkills, error), func(context.Context, board.SkillsAction) (board.APISkillsRun, error)) {
	return skillsRead(env, home, generation, st), skillsAct(env, home, generation)
}

func CleanHooks(env Env, home, generation string, st *state.Store) (func(context.Context, ...string) (string, error), func(context.Context, int64) ([]string, error)) {
	return control(env, home, generation), worktreeDirty(st)
}

var Arguments = arguments
