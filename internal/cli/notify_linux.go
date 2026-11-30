package cli

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/desktopasset"
	"github.com/atqamz/hand/internal/proc"
)

const clickAction = "default"

var (
	clickTimeout = 10 * time.Minute
	clickLimit   = 8
)

func notifyArgv(fleet, text string) (string, []string) {
	return "notify-send", []string{"--app-name=hand", "--", fleet, text}
}

func notifyClickArgv(fleet, text string) []string {
	return []string{"--app-name=hand", "--action=default=Open", "--wait", "--", fleet, text}
}

func (w *watcher) notifyClick(ctx context.Context, bin, fleet, text, ref string) bool {
	if !w.clickSupport(bin) || !w.reserveClick() {
		return false
	}
	var once sync.Once
	release := func() { once.Do(func() { w.clicks.Add(-1) }) }
	defer release()
	link := w.appURL(ctx, ref)
	desktop := w.desktopBin()
	if link == "" || desktop == "" {
		return false
	}
	nctx, cancel := context.WithTimeout(w.clickCtx, clickTimeout)
	defer cancel()
	cmd := exec.CommandContext(nctx, bin, notifyClickArgv(fleet, text)...)
	cmd.Env = w.r.env.Environ()
	proc.KillGroupOnCancel(cmd)
	proc.NoWindow(cmd)
	out, err := cmd.Output()
	if strings.TrimSpace(string(out)) == clickAction {
		release()
		w.openDesktop(desktop, link)
		return true
	}
	return err == nil || nctx.Err() != nil
}

func (w *watcher) clickSupport(bin string) bool {
	w.clickOnce.Do(func() {
		ctx, cancel := context.WithTimeout(w.clickCtx, notifyTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, "--help")
		cmd.Env = w.r.env.Environ()
		proc.KillGroupOnCancel(cmd)
		proc.NoWindow(cmd)
		out, err := cmd.Output()
		w.clickOK = err == nil && strings.Contains(string(out), "--action") && strings.Contains(string(out), "--wait")
	})
	return w.clickOK
}

func (w *watcher) reserveClick() bool {
	for {
		n := w.clicks.Load()
		if n >= int32(clickLimit) {
			return false
		}
		if w.clicks.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

func (w *watcher) desktopBin() string {
	self, _ := os.Executable()
	bin, _ := desktopasset.Locate(self, w.r.env.Getenv("PATH"), "linux", "")
	return bin
}

func (w *watcher) openDesktop(bin, link string) {
	cmd := exec.Command(bin, "--open", link)
	cmd.Env = w.r.env.Environ()
	proc.Detach(cmd)
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}
