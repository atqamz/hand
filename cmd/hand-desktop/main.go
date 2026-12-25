package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/atqamz/hand/internal/brand"
	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/desktop/webhost"
	"github.com/atqamz/hand/internal/desktopasset"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var gated = true

const notifyTimeout = 5 * time.Second

type options struct {
	version bool
	fleet   string
	open    string
}

func parseArgs(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("hand-desktop", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.version, "version", false, "print the version and commit, then exit")
	fs.StringVar(&o.fleet, "fleet", "", "fleet id or name to open")
	fs.StringVar(&o.open, "open", "", "open link: handboard://open/<fleet id>/[task/tN|decision/dN|attempt/aN] or handboard://view/<fleet id>/[PAGE]")
	if fs.Parse(args) != nil {
		return o, errors.New("unexpected flag; hand-desktop takes --open LINK, --fleet NAME and --version")
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %s", clip(fs.Arg(0)))
	}
	if o.open != "" {
		if err := desktop.ParseLink(o.open); err != nil {
			return o, fmt.Errorf("--open %s: %w", clip(o.open), err)
		}
	}
	return o, nil
}

func clip(s string) string {
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return strconv.Quote(s)
}

func startLink(app *desktop.App, openWeb func(desktop.DocFrame) (desktop.WebHandle, error), link string) error {
	app.OpenWeb = openWeb
	if link == "" {
		return nil
	}
	return app.OpenLink(link)
}

func handoff(app *desktop.App, args []string) {
	o, err := parseArgs(args)
	if err != nil {
		app.Fail(err.Error())
		return
	}
	if o.open != "" {
		_ = app.OpenLink(o.open)
	}
}

func holdHandoversUntilRun() {
	if runtime.GOOS == "linux" {
		mygo.App.SetLanguages()
	}
}

func refusal(goos, goarch string) string {
	if gated && !desktopasset.Supported(goos, goarch, desktopasset.Channel) {
		return desktopasset.Unsupported(goos, goarch)
	}
	return ""
}

type remoteDesk struct {
	desktop.RemoteStore
	desktop.RemoteClients
	desk desktop.RemoteDesk
	off  string
}

func remotes(getenv func(string) string, goos string, repaint func()) (remoteDesk, func()) {
	dir := remote.Dir(desktop.DraftDir(getenv))
	if goos == "windows" {
		return remoteDesk{off: "Remote fleets are not supported on Windows yet: the hand-iroh client they need does not ship with this window."}, func() {}
	}
	if dir == "" {
		return remoteDesk{off: "Remote fleets need a state folder; set HOME or XDG_STATE_HOME."}, func() {}
	}
	self, _ := os.Executable()
	store := remote.OpenStore(dir)
	sup, err := remote.NewSupervisor(remote.SupervisorOptions{Store: store, Resolve: sidecar.Resolve(self, getenv("PATH")), OnChange: func(string, sidecar.ClientStatus) { repaint() }})
	if err != nil {
		return remoteDesk{off: "Remote fleets could not start: " + err.Error()}, func() {}
	}
	return remoteDesk{RemoteStore: store, RemoteClients: sup, desk: &desktop.Remotes{Store: store, Clients: sup}}, sup.Close
}

var probe func()

func main() {
	if probe != nil {
		probe()
		return
	}
	opts, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "hand-desktop:", err)
		os.Exit(2)
	}
	if opts.version {
		fmt.Println(desktopasset.Stamp())
		return
	}
	if msg := refusal(runtime.GOOS, runtime.GOARCH); msg != "" {
		fmt.Fprintln(os.Stderr, "hand-desktop: "+msg)
		os.Exit(2)
	}
	holdHandoversUntilRun()
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	var repaint atomic.Pointer[func()]
	rd, closeRemote := remotes(os.Getenv, runtime.GOOS, func() {
		if f := repaint.Load(); f != nil {
			(*f)()
		}
	})
	app := desktop.New(desktop.Connect(os.Getenv, rd.RemoteStore, rd.RemoteClients, nil))
	self, _ := os.Executable()
	app.WatchExecutable(self)
	app.Remote, app.RemoteOff = rd.desk, rd.off
	app.Start = desktop.StartBoard(os.Getenv)
	app.NewFleet = desktop.NewFleet(os.Getenv)
	app.DraftDir = desktop.DraftDir(os.Getenv)
	app.Boot()
	if opts.fleet != "" {
		app.OpenFleet(opts.fleet)
	}
	var win *mygo.Window
	var early [][]string
	var earlyClicks []string
	var openAttention func(string)
	mygo.App.OnNotificationClick(func(id string) {
		if win == nil {
			earlyClicks = append(earlyClicks, id)
			return
		}
		openAttention(id)
	})
	mygo.App.OnSecondInstance(func(args []string, _ string) {
		if win == nil {
			early = append(early, args)
			return
		}
		win.Update(func() { handoff(app, args) })
		win.Restore()
		win.Focus()
	})
	mygo.App.WhenReady(func() {
		area := mygo.Screen.PrimaryDisplay().WorkArea
		width, height := app.WindowSize(int(area.Width), int(area.Height))
		win = mygo.NewWindow(mygo.WindowOptions{
			Title: app.Title(), Width: width, Height: height,
			MinWidth: desktop.MinWindowWidth, MinHeight: desktop.MinWindowHeight,
			Content: ui.View(app.View),
		})
		if runtime.GOOS == "windows" {
			_ = win.SetIcon(brand.Icon512)
		}
		app.Post = win.Update
		poke := func() { win.Update(func() {}) }
		repaint.Store(&poke)
		app.Pick = func() []string {
			paths, _ := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "Attach files", Multiple: true})
			return paths
		}
		app.PickFolder = func() string {
			paths, _ := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "Choose a folder for the fleet", Directory: true})
			if len(paths) == 0 {
				return ""
			}
			return paths[0]
		}
		app.SaveAs = func(name string) string {
			path, _ := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, Title: "Save the file", DefaultPath: name})
			return path
		}
		app.OpenFile = mygo.Shell.OpenPath
		app.ShowFile = mygo.Shell.ShowItemInFolder
		if runtime.GOOS == "linux" {
			app.VideoParts = videoParts
		}
		web := &webhost.Host{Engine: newMygoEngine(win)}
		app.OnTitle = win.SetTitle
		app.OnBadge = mygo.App.SetBadgeCount
		app.OnFlash = win.FlashFrame
		app.NotifyOK = mygo.NotificationsSupported
		app.OnNotify = func(al desktop.Alert) {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
				defer cancel()
				err := mygo.NewNotification(mygo.NotificationOptions{ID: al.ID, Title: al.Title, Body: al.Body}).ShowContext(ctx)
				if errors.Is(err, mygo.ErrNotificationsDenied) {
					win.Update(app.NotifyDenied)
				}
			}()
		}
		openAttention = func(id string) {
			win.Update(func() {
				if app.OpenAttention(id) {
					win.Restore()
					win.Focus()
				}
			})
		}
		win.OnFocus(func() {
			if app.Notify {
				mygo.ClearNotifications()
			}
			app.SetFocused(true)
		})
		win.OnBlur(func() { app.SetFocused(false) })
		win.OnMinimize(func() { app.SetMinimized(true) })
		win.OnRestore(func() { app.SetMinimized(false) })
		win.OnResize(func() {
			if win.IsMaximized() || win.IsFullScreen() {
				return
			}
			w, h := win.Size()
			app.SetWindowSize(w, h)
		})
		win.OnClosed(func() { app.Close() })
		if err := startLink(app, web.Open, opts.open); err != nil && app.Model != nil {
			fmt.Fprintln(os.Stderr, "hand-desktop:", err)
			os.Exit(2)
		}
		for _, args := range early {
			handoff(app, args)
		}
		for _, id := range earlyClicks {
			openAttention(id)
		}
		app.StartRefresh()
	})
	err = mygo.App.Run()
	closeRemote()
	app.FlushDrafts()
	if err != nil {
		log.Fatal(err)
	}
}
