package desktop_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/qr"
)

const goldenQRLink = "https://host.example/f00000000e0aa/pair#K7QM3-XRD2P"

func phoneTester(t *testing.T, m *phoneModel, dark bool) (*desktop.App, *ui.Tester) {
	t.Helper()
	app := phoneApp(t, m)
	return app, sized(t, app, windowWidth, windowHeight, dark)
}

func mint(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "Pair the Hand app")
	tt.Frame()
}

func inkIn(t *testing.T, tt *ui.Tester, text string) int {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no %q in %q", text, tt.Texts())
	}
	img := tt.Image()
	bg := img.At(int(r.X)-2, int(r.Y)-2)
	n := 0
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if img.At(x, y) != bg {
				n++
			}
		}
	}
	return n
}

func mustInk(t *testing.T, tt *ui.Tester, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if n := inkIn(t, tt, s); n < 12 {
			t.Errorf("%q has %d painted pixels in its box, want it drawn", s, n)
		}
	}
}

func scrollToBottom(tt *ui.Tester) {
	tt.Frame()
	tt.Scroll(600, 400, 0, 4000)
	tt.Frame()
}

func pressBottom(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	scrollToBottom(tt)
	click(t, tt, label)
	scrollToBottom(tt)
}

func goldenQR(t *testing.T) [][]bool {
	t.Helper()
	b, err := os.ReadFile("testdata/phone-qr.txt")
	if err != nil {
		t.Fatal(err)
	}
	var out [][]bool
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		row := make([]bool, len(line))
		for i, c := range line {
			row[i] = c == '#'
		}
		out = append(out, row)
	}
	return out
}

func TestThePhonePageListsPairedCompanionsWithLastSeen(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			m.data.Devices[0].AlertsAt = "2026-11-24T09:40:00Z"
			_, tt := phoneTester(t, m, dark)
			mustText(t, tt, "Fleets / golden / companion", "Connect your Companion", "Paired Companions", "Pixel 8", "Old tablet",
				"Chrome · paired Nov 20, seen 09:41, alerts 09:40", "signed out after 90 days · this fleet only · paired Aug 2",
				"golden (this fleet)", "kiln", "Revoke Pixel 8 everywhere", "Revoke Pixel 8 in kiln", "Revoke Old tablet")
			mustNotText(t, tt, "No Companion is paired.")
			scrollToBottom(tt)
			mustInk(t, tt, "Pixel 8", "Old tablet")
		})
	}
}

func TestThePhonePageWithNoCompanionsSaysSo(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			m.data.Devices = nil
			_, tt := phoneTester(t, m, dark)
			scrollToBottom(tt)
			mustText(t, tt, "No Companion is paired.")
			mustInk(t, tt, "No Companion is paired.")
		})
	}
}

func TestAppLinkShowsWithCountdown(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			_, tt := phoneTester(t, m, dark)
			mint(t, tt)
			if len(m.appReqs) != 1 || len(m.appReqs[0].Fleets) != 0 {
				t.Fatalf("app requests = %+v", m.appReqs)
			}
			mustText(t, tt, appLink, "5:00 left", "Copy link", "New link")
			mustNotText(t, tt, "Copy code")
			if _, ok := tt.Find("QR code for the Hand app pairing link"); !ok {
				t.Fatalf("no QR in %q", tt.Texts())
			}
			tt.Scroll(600, 400, 0, 40)
			tt.Frame()
			mustInk(t, tt, "Copy link")
		})
	}
}

func TestAppLinkRequestNamesTheTickedFleets(t *testing.T) {
	m := phoneFixture(t)
	_, tt := phoneTester(t, m, false)
	click(t, tt, "kiln")
	mint(t, tt)
	if len(m.appReqs) != 1 || fmt.Sprint(m.appReqs[0].Fleets) != "["+secondID+"]" {
		t.Fatalf("app requests = %+v", m.appReqs)
	}
	mustText(t, tt, "It pairs the Companion with golden and kiln.")
	mustNotText(t, tt, "Pairing could not")
}

func TestAnAnsweredSetShorterThanTheTickedSetShowsTheOldHostSentenceNotTheLink(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			m.ignoreFleets = true
			app, tt := phoneTester(t, m, dark)
			click(t, tt, "kiln")
			mint(t, tt)
			mustText(t, tt, "Update hand on the host and restart its Board to pair and manage Companions here.")
			mustNotText(t, tt, appLink)
			if _, ok := tt.Find("QR code for the Hand app pairing link"); ok {
				t.Fatal("a QR for a link that pairs fewer fleets than ticked")
			}
			if desktop.PhoneHeld(app) {
				t.Fatal("the link is held after the answer was refused")
			}
			click(t, tt, "kiln")
			mint(t, tt)
			mustText(t, tt, appLink)
		})
	}
}

func TestNoWidgetOnThePageIsLabelledAddress(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			_, tt := phoneTester(t, m, dark)
			mint(t, tt)
			for _, s := range tt.Texts() {
				if strings.Contains(s, "Address") || strings.Contains(s, "tunnel") || strings.Contains(s, "pairing code") {
					t.Fatalf("text %q is left of the code path", s)
				}
			}
		})
	}
}

func TestAppLinkCountsDownAndIsClearedWhenItExpires(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			app, tt := phoneTester(t, m, dark)
			mint(t, tt)
			*m.clock = m.clock.Add(90 * time.Second)
			tt.Advance(time.Second)
			tt.Frame()
			mustText(t, tt, "3:30 left", appLink)
			*m.clock = m.clock.Add(3*time.Minute + 30*time.Second)
			tt.Advance(time.Second)
			tt.Frame()
			mustNotText(t, tt, appLink)
			mustNotText(t, tt, "Copy link")
			mustText(t, tt, "Pair the Hand app")
			for _, s := range tt.Texts() {
				if strings.Contains(s, appLink) {
					t.Fatalf("expired code left in %q", s)
				}
			}
			_ = app
		})
	}
}

func TestAnExpiredLinkFromTheBoardIsNeverShown(t *testing.T) {
	m := phoneFixture(t)
	m.data.App = &desktop.PhoneApp{Link: appLink,
		Fleets: []desktop.PhoneFleetRef{{ID: fleetID, Name: "golden"}}, ExpiresAt: m.clock.Add(-time.Second).Format(time.RFC3339)}
	_, tt := phoneTester(t, m, false)
	mustNotText(t, tt, appLink)
}

func TestALinkFromTheBoardNamingNoFleetsIsNeverShown(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			m.data.App = &desktop.PhoneApp{Link: appLink, ExpiresAt: m.expiry()}
			app, tt := phoneTester(t, m, dark)
			mustNotText(t, tt, appLink)
			mustText(t, tt, "Update hand on the host and restart its Board to pair and manage Companions here.")
			if desktop.PhoneHeld(app) {
				t.Fatal("the link is held although it names no fleets")
			}
		})
	}
}

func TestCopyLinkFillsTheClipboardOnlyOnTheClick(t *testing.T) {
	m := phoneFixture(t)
	_, tt := phoneTester(t, m, false)
	mint(t, tt)
	if tt.Clipboard() != "" {
		t.Fatalf("clipboard holds %q before any click", tt.Clipboard())
	}
	click(t, tt, "Copy link")
	if tt.Clipboard() != appLink {
		t.Fatalf("clipboard = %q, want the link", tt.Clipboard())
	}
	tt.Frame()
	mustText(t, tt, "Copied")
	tt.Advance(2 * time.Second)
	tt.Frame()
	mustText(t, tt, "Copy link")
}

func TestQRBytesMatchTheQRPackageForAFixedLink(t *testing.T) {
	want := goldenQR(t)
	got, err := qr.Matrix(goldenQRLink)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatal("internal/qr no longer draws the golden matrix for the fixed link")
	}
	img, ok := desktop.QRImage(goldenQRLink)
	if !ok {
		t.Fatal("no image for a link that fits")
	}
	side := len(want) + 8
	if img.Bounds().Dx() != side || img.Bounds().Dy() != side {
		t.Fatalf("image is %v, want %dx%d with a 4-module quiet zone", img.Bounds(), side, side)
	}
	for y := range side {
		for x := range side {
			dark := false
			if my, mx := y-4, x-4; my >= 0 && mx >= 0 && my < len(want) && mx < len(want) {
				dark = want[my][mx]
			}
			if (img.GrayAt(x, y).Y < 128) != dark {
				t.Fatalf("module %d,%d differs from the golden matrix", x, y)
			}
		}
	}
}

func TestAnOversizedLinkMakesNoQR(t *testing.T) {
	if _, ok := desktop.QRImage(strings.Repeat("a", 300)); ok {
		t.Fatal("a link past the QR limit drew an image")
	}
}

func qrModulesOnScreen(t *testing.T, tt *ui.Tester, label string, want [][]bool) (wrong int) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q in %q", label, tt.Texts())
	}
	side := len(want) + 8
	mod := r.W / float32(side)
	if mod < 2 {
		t.Fatalf("modules are %.1f px wide", mod)
	}
	img := tt.Image()
	for y := range want {
		for x := range want[y] {
			px := image.Pt(int(r.X+(float32(x+4)+0.5)*mod), int(r.Y+(float32(y+4)+0.5)*mod))
			dark := false
			cr, cg, cb, _ := img.At(px.X, px.Y).RGBA()
			dark = (cr+cg+cb)/3 < 0x8000
			if dark != want[y][x] {
				wrong++
			}
		}
	}
	return wrong
}

func TestTheQRDrawnOnScreenIsTheQROfTheAppLink(t *testing.T) {
	want, err := qr.Matrix(appLink)
	if err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			_, tt := phoneTester(t, m, dark)
			click(t, tt, "Pair the Hand app")
			tt.Frame()
			tt.Scroll(600, 400, 0, 400)
			tt.Frame()
			if wrong := qrModulesOnScreen(t, tt, "QR code for the Hand app pairing link", want); wrong != 0 {
				t.Fatalf("%d modules on screen differ from the QR of the app link", wrong)
			}
		})
	}
}

func TestTheAppLinkIsNeverLoggedPrintedOrKeptAfterTheLinkIsGone(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	var jbuf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	jlog := slog.New(slog.NewJSONHandler(&jbuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	t.Cleanup(func() { slog.SetDefault(old) })
	m := phoneFixture(t)
	app, tt := phoneTester(t, m, false)
	mint(t, tt)
	click(t, tt, "Copy link")
	d, err := m.Phone(nil, fleetID)
	if err != nil {
		t.Fatal(err)
	}
	slog.Info("phone", "data", d, "link", d.App.Link)
	jlog.Info("phone", "data", d, "link", d.App.Link)
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		string(raw),
		jbuf.String(),
		fmt.Sprintf("%v %+v %#v", d, d, d),
		fmt.Sprintf("%v %+v %#v", *d.App, *d.App, *d.App),
		buf.String(),
	} {
		if strings.Contains(s, appLink) || strings.Contains(s, "K7QM3") {
			t.Fatalf("a secret reached output: %q", s)
		}
	}
	if !strings.Contains(buf.String(), "[hidden]") {
		t.Fatalf("the log did not mark the hidden value: %q", buf.String())
	}
	for _, a := range tt.Announcements() {
		if strings.Contains(a, appLink) || strings.Contains(a, "K7QM3") {
			t.Fatalf("announcement %q carries the link", a)
		}
	}
	app.Show(desktop.BoardScreen)
	tt.Frame()
	for _, s := range tt.Texts() {
		if strings.Contains(s, "handboard://c") || strings.Contains(s, "K7QM3") {
			t.Fatalf("the link outlived its page in %q", s)
		}
	}
	m.mu.Lock()
	m.data.App = nil
	m.mu.Unlock()
	app.Show(desktop.PhoneScreen)
	tt.Frame()
	mustNotText(t, tt, appLink)
}

func TestAHostWithoutThePhoneRoutesGetsOneSentence(t *testing.T) {
	m := phoneFixture(t)
	m.features = []string{"fleets"}
	_, tt := phoneTester(t, m, true)
	mustText(t, tt, "This host is too old for the Companion page", "Update hand on the host and restart its Board to pair and manage Companions here.")
	mustNotText(t, tt, "The board could not be read")
	mustNotText(t, tt, "Pair the Hand app")
	if m.reads != 0 {
		t.Fatalf("an old host was asked for the Companions %d times", m.reads)
	}
}

func TestAFailedFirstReadShowsTheErrorWithRetry(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			m.readErr = errors.New("the board did not answer in time")
			_, tt := phoneTester(t, m, dark)
			mustText(t, tt, "The board could not be read", "Retry")
			mustNotText(t, tt, "Paired Companions")
			mustInk(t, tt, "The board could not be read")
			m.mu.Lock()
			m.readErr = nil
			m.mu.Unlock()
			click(t, tt, "Retry")
			tt.Frame()
			mustText(t, tt, "Paired Companions", "Pixel 8")
			mustNotText(t, tt, "The board could not be read")
		})
	}
}

func TestAPageThatFailsAfterLoadingKeepsItsDataAndMarksItStale(t *testing.T) {
	m := phoneFixture(t)
	app, tt := phoneTester(t, m, false)
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	app.StartRefresh()
	m.mu.Lock()
	m.readErr = errors.New("connection refused")
	m.mu.Unlock()
	for range 15 {
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
	}
	mustText(t, tt, "Stale · retrying", "Pixel 8", "Old tablet")
	mustNotText(t, tt, "The board could not be read")
	m.mu.Lock()
	m.readErr = nil
	m.mu.Unlock()
	for range 40 {
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
	}
	mustNotText(t, tt, "Stale · retrying")
}

func TestARevokeSendsTheExactTargetAfterAConfirmation(t *testing.T) {
	cases := []struct {
		name, press string
		want        desktop.PhoneRevokeRequest
	}{
		{"one fleet", "Revoke Pixel 8 in kiln", desktop.PhoneRevokeRequest{Phone: "ph-pixel", Fleet: secondID}},
		{"here", "Revoke Pixel 8 in golden", desktop.PhoneRevokeRequest{Phone: "ph-pixel", Fleet: fleetID}},
		{"everywhere", "Revoke Pixel 8 everywhere", desktop.PhoneRevokeRequest{Phone: "ph-pixel"}},
		{"record", "Revoke Old tablet", desktop.PhoneRevokeRequest{ID: 7}},
	}
	for _, tc := range cases {
		for _, dark := range []bool{false, true} {
			t.Run(tc.name+"/"+theme(dark), func(t *testing.T) {
				m := phoneFixture(t)
				_, tt := phoneTester(t, m, dark)
				pressBottom(t, tt, tc.press)
				if len(m.revokes) != 0 {
					t.Fatalf("the press revoked before the confirmation: %+v", m.revokes)
				}
				mustText(t, tt, "Cancel", "Revoke now")
				mustInk(t, tt, "Revoke now")
				click(t, tt, "Cancel")
				tt.Frame()
				if len(m.revokes) != 0 || tt.HasText("Revoke now") {
					t.Fatalf("cancel revoked or stayed: %+v", m.revokes)
				}
				pressBottom(t, tt, tc.press)
				click(t, tt, "Revoke now")
				tt.Frame()
				if len(m.revokes) != 1 || m.revokes[0] != tc.want {
					t.Fatalf("revokes = %+v, want exactly %+v", m.revokes, tc.want)
				}
			})
		}
	}
}

func TestRevokeEverywhereLeavesTheModelOneRequestAfterAConfirmation(t *testing.T) {
	m := phoneFixture(t)
	_, tt := phoneTester(t, m, false)
	pressBottom(t, tt, "Revoke Pixel 8 everywhere")
	if len(m.revokes) != 0 {
		t.Fatalf("the press revoked before the confirmation: %+v", m.revokes)
	}
	mustText(t, tt, "Revoke now")
	click(t, tt, "Revoke now")
	tt.Frame()
	want := desktop.PhoneRevokeRequest{Phone: "ph-pixel"}
	if len(m.revokes) != 1 || m.revokes[0] != want {
		t.Fatalf("revokes = %+v, want one request for every fleet %+v", m.revokes, want)
	}
	mustNotText(t, tt, "Revoke now")
	mustText(t, tt, "Revoked in golden and kiln")
}

func TestARevokeThatSkippedAFleetDoesNotClaimSuccessAlone(t *testing.T) {
	const sentence = "Revoked in golden. kiln could not be verified, so its Companion may still be signed in."
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			d := m.data
			d.Revoke = &desktop.PhoneRevoked{Revoked: []desktop.PhoneFleetRef{{ID: fleetID, Name: "golden"}}}
			d.Unverified = []string{"kiln"}
			m.revokeOut = &d
			_, tt := phoneTester(t, m, dark)
			pressBottom(t, tt, "Revoke Pixel 8 everywhere")
			click(t, tt, "Revoke now")
			tt.Frame()
			scrollToBottom(tt)
			mustText(t, tt, sentence)
			mustInk(t, tt, sentence)
			if len(m.revokes) != 1 || m.revokes[0] != (desktop.PhoneRevokeRequest{Phone: "ph-pixel"}) {
				t.Fatalf("revokes = %+v, want one request for every proven fleet", m.revokes)
			}
		})
	}
}

func TestAScopedRevokeDoesNotWarnAboutAFleetItNeverContacted(t *testing.T) {
	const sentence = "Revoked in kiln."
	m := phoneFixture(t)
	d := m.data
	d.Revoke = &desktop.PhoneRevoked{Revoked: []desktop.PhoneFleetRef{{ID: secondID, Name: "kiln"}}}
	d.Receipt = sentence
	d.Unverified = []string{"forge"}
	m.revokeOut = &d
	_, tt := phoneTester(t, m, false)
	pressBottom(t, tt, "Revoke Pixel 8 in kiln")
	click(t, tt, "Revoke now")
	tt.Frame()
	scrollToBottom(tt)
	mustText(t, tt, sentence)
	mustNotText(t, tt, sentence+" forge could not be verified, so its Companion may still be signed in.")
	if len(m.revokes) != 1 || m.revokes[0] != (desktop.PhoneRevokeRequest{Phone: "ph-pixel", Fleet: secondID}) {
		t.Fatalf("revokes = %+v, want one request for the fleet named", m.revokes)
	}
}

func TestAByIDRevokeDoesNotWarnAboutAFleetItNeverContacted(t *testing.T) {
	const sentence = "Revoked in golden."
	m := phoneFixture(t)
	d := m.data
	d.Revoke = &desktop.PhoneRevoked{Revoked: []desktop.PhoneFleetRef{{ID: fleetID, Name: "golden"}}}
	d.Receipt = sentence
	d.Unverified = []string{"kiln"}
	m.revokeOut = &d
	_, tt := phoneTester(t, m, false)
	pressBottom(t, tt, "Revoke Old tablet")
	click(t, tt, "Revoke now")
	tt.Frame()
	scrollToBottom(tt)
	mustText(t, tt, sentence)
	mustNotText(t, tt, sentence+" kiln could not be verified, so its Companion may still be signed in.")
	if len(m.revokes) != 1 || m.revokes[0] != (desktop.PhoneRevokeRequest{ID: 7}) {
		t.Fatalf("revokes = %+v, want one request for the record's fleet", m.revokes)
	}
}

func TestARevokeUpdatesTheList(t *testing.T) {
	m := phoneFixture(t)
	_, tt := phoneTester(t, m, false)
	pressBottom(t, tt, "Revoke Old tablet")
	click(t, tt, "Revoke now")
	tt.Frame()
	mustNotText(t, tt, "Old tablet")
	mustText(t, tt, "Pixel 8")
}

func partialFailure(m *phoneModel) {
	d := m.data
	left := phoneDevices()[0]
	left.Fleets = left.Fleets[1:]
	d.Devices = []desktop.PhoneDevice{left}
	d.Revoke = &desktop.PhoneRevoked{
		Revoked: []desktop.PhoneFleetRef{{ID: fleetID, Name: "golden"}},
		Failed:  []desktop.PhoneFailed{{ID: secondID, Name: "kiln", Reason: "unreachable"}},
	}
	m.revokeOut = &d
}

func TestAPartialRevokeFailureIsStatedAndCanBeRepeated(t *testing.T) {
	const sentence = "Revoked in golden. kiln could not be reached: its record of this Companion, if it has one, is still active. Press Revoke everywhere again when it is back."
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			partialFailure(m)
			_, tt := phoneTester(t, m, dark)
			pressBottom(t, tt, "Revoke Pixel 8 everywhere")
			click(t, tt, "Revoke now")
			scrollToBottom(tt)
			mustText(t, tt, sentence, "Dismiss")
			mustInk(t, tt, sentence)
			want := desktop.PhoneRevokeRequest{Phone: "ph-pixel"}
			click(t, tt, "Revoke everywhere")
			tt.Frame()
			if len(m.revokes) != 2 || m.revokes[0] != want || m.revokes[1] != want {
				t.Fatalf("revokes = %+v, want the same request twice", m.revokes)
			}
			click(t, tt, "Dismiss")
			tt.Frame()
			mustNotText(t, tt, sentence)
		})
	}
}

func TestAPartialFailureOfSeveralFleetsUsesThePluralSentence(t *testing.T) {
	m := phoneFixture(t)
	d := m.data
	d.Revoke = &desktop.PhoneRevoked{
		Revoked: nil,
		Failed:  []desktop.PhoneFailed{{ID: fleetID, Name: "golden"}, {ID: secondID, Name: "kiln"}},
	}
	m.revokeOut = &d
	_, tt := phoneTester(t, m, false)
	pressBottom(t, tt, "Revoke Pixel 8 everywhere")
	click(t, tt, "Revoke now")
	tt.Frame()
	mustText(t, tt, "Nothing was revoked. golden and kiln could not be reached: their records of this Companion, if they have any, are still active. Press Revoke everywhere again when they are back.")
}

func TestARevokeThatFailsOutrightIsShownAndTheListStays(t *testing.T) {
	m := phoneFixture(t)
	m.revokeErr = errors.New("the board did not answer in time")
	_, tt := phoneTester(t, m, false)
	pressBottom(t, tt, "Revoke Old tablet")
	click(t, tt, "Revoke now")
	tt.Frame()
	mustText(t, tt, "Old tablet", "Pixel 8")
	var found bool
	for _, s := range tt.Texts() {
		if strings.Contains(s, "did not answer") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the failure is not shown in %q", tt.Texts())
	}
}

func TestAReadStartedBeforeAnActionIsDroppedWhenItLandsAfter(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			inUTC(t)
			app := newDesktop(func() (desktop.ReadModel, error) { return m, nil })
			app.DraftDir = t.TempDir()
			app.Now = func() time.Time { return *m.clock }
			posted := make(chan func(), 8)
			app.Post = func(fn func()) { posted <- fn }
			app.Boot()
			app.Show(desktop.PhoneScreen)
			run := func(until func() bool) {
				t.Helper()
				deadline := time.After(5 * time.Second)
				for !until() {
					select {
					case fn := <-posted:
						fn()
					case <-deadline:
						t.Fatal("an answer never landed")
					}
				}
			}
			tt := sized(t, app, windowWidth, windowHeight, dark)
			run(func() bool { tt.Frame(); return tt.HasText("Paired Companions") })
			m.gate = make(chan struct{})
			m.entered = make(chan struct{}, 2)
			app.RetryPhone()
			<-m.entered
			click(t, tt, "Pair the Hand app")
			run(func() bool { tt.Frame(); return tt.HasText(appLink) })
			m.mu.Lock()
			m.data.App = nil
			m.mu.Unlock()
			m.gate <- struct{}{}
			deadline := time.After(200 * time.Millisecond)
			for {
				select {
				case fn := <-posted:
					fn()
					continue
				case <-deadline:
				}
				break
			}
			tt.Frame()
			mustText(t, tt, appLink)
		})
	}
}

func TestAnActionAnswerThatLandsAfterThePageWasLeftIsDropped(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			partialFailure(m)
			m.revokeGate = make(chan struct{})
			m.revokeEntered = make(chan struct{}, 2)
			inUTC(t)
			app := newDesktop(func() (desktop.ReadModel, error) { return m, nil })
			app.DraftDir = t.TempDir()
			app.Now = func() time.Time { return *m.clock }
			posted := make(chan func(), 8)
			app.Post = func(fn func()) { posted <- fn }
			app.Boot()
			app.Show(desktop.PhoneScreen)
			tt := sized(t, app, windowWidth, windowHeight, dark)
			deadline := time.After(5 * time.Second)
			for !tt.HasText("Paired Companions") {
				select {
				case fn := <-posted:
					fn()
				case <-deadline:
					t.Fatal("the page never loaded")
				}
				tt.Frame()
			}
			pressBottom(t, tt, "Revoke Pixel 8 everywhere")
			click(t, tt, "Revoke now")
			<-m.revokeEntered
			app.Show(desktop.BoardScreen)
			app.Show(desktop.PhoneScreen)
			m.revokeGate <- struct{}{}
			quiet := time.After(300 * time.Millisecond)
		drain:
			for {
				select {
				case fn := <-posted:
					fn()
				case <-quiet:
					break drain
				}
			}
			tt.Frame()
			scrollToBottom(tt)
			for _, s := range tt.Texts() {
				if strings.Contains(s, "could not be reached") {
					t.Fatalf("an answer for a page that was closed showed on the new page: %q", s)
				}
			}
		})
	}
}

func TestTabVisitsThePageInReadingOrderAndEnterActs(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			_, tt := phoneTester(t, m, dark)
			labels := []string{"kiln", "Pair the Hand app", "Revoke Pixel 8 everywhere", "Revoke Pixel 8 in golden", "Revoke Pixel 8 in kiln", "Revoke Old tablet"}
			var order []string
			for range 40 {
				tt.Key(0, ui.KeyTab)
				for _, l := range labels {
					if tt.Focused(l) && (len(order) == 0 || order[len(order)-1] != l) {
						order = append(order, l)
					}
				}
				if len(order) == len(labels) {
					break
				}
			}
			if fmt.Sprint(order) != fmt.Sprint(labels) {
				t.Fatalf("tab order = %q, want %q", order, labels)
			}
			click(t, tt, "kiln")
			tt.Key(0, ui.KeyTab)
			if !tt.Focused("Pair the Hand app") {
				t.Fatalf("focus is not on the pair button")
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if len(m.appReqs) != 1 {
				t.Fatalf("Enter on the button made %d app requests", len(m.appReqs))
			}
		})
	}
}

func TestEscapeKeyDoesNotRevoke(t *testing.T) {
	m := phoneFixture(t)
	_, tt := phoneTester(t, m, false)
	pressBottom(t, tt, "Revoke Old tablet")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(m.revokes) != 0 {
		t.Fatalf("Escape revoked: %+v", m.revokes)
	}
}

func TestTheHandAppLinkShowsWithAQRAndExpires(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			_, tt := phoneTester(t, m, dark)
			click(t, tt, "Pair the Hand app")
			tt.Frame()
			mustText(t, tt, appLink, "New link", "5:00 left")
			if _, ok := tt.Find("QR code for the Hand app pairing link"); !ok {
				t.Fatalf("no app QR in %q", tt.Texts())
			}
			*m.clock = m.clock.Add(6 * time.Minute)
			tt.Advance(time.Second)
			tt.Frame()
			mustNotText(t, tt, appLink)
			if _, ok := tt.Find("QR code for the Hand app pairing link"); ok {
				t.Fatal("the app QR outlived its code")
			}
		})
	}
}

func TestTheHandAppSectionExplainsAnIrohThatIsNotReady(t *testing.T) {
	m := phoneFixture(t)
	m.data.Iroh = &desktop.PhoneIroh{State: "off", Tone: "neutral", Text: "Companion access over iroh is off."}
	_, tt := phoneTester(t, m, false)
	mustText(t, tt, "Pairing the Hand app needs the iroh sidecar ready with a relay. Companion access over iroh is off.")
	mustNotText(t, tt, "Pair the Hand app")
}

func TestAHostWithNoIrohSaysPairingNeedsIt(t *testing.T) {
	m := phoneFixture(t)
	m.data.Iroh = nil
	_, tt := phoneTester(t, m, false)
	mustText(t, tt, "Pairing needs the iroh sidecar, and this board runs none.")
	mustNotText(t, tt, "Pair the Hand app")
}

func TestAnUnreachableFleetIsNamedAboveTheList(t *testing.T) {
	m := phoneFixture(t)
	m.data.Unreachable = []string{"kiln"}
	_, tt := phoneTester(t, m, false)
	mustText(t, tt, "kiln could not be reached, so its Companions are not listed here.")
}

func TestAnUnverifiedFleetIsNamedAboveTheList(t *testing.T) {
	for _, tc := range []struct {
		names []string
		want  string
	}{
		{[]string{"kiln"}, "kiln could not be verified, so its Companion is not listed here."},
		{[]string{"kiln", "forge"}, "kiln and forge could not be verified, so their Companion is not listed here."},
	} {
		m := phoneFixture(t)
		m.data.Unverified = tc.names
		_, tt := phoneTester(t, m, false)
		mustText(t, tt, tc.want)
		mustInk(t, tt, tc.want)
	}
}

func TestTheCompanionRailItemOpensThePhonePage(t *testing.T) {
	m := phoneFixture(t)
	inUTC(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return m, nil })
	app.DraftDir = t.TempDir()
	app.Now = func() time.Time { return *m.clock }
	app.Boot()
	tt := sized(t, app, windowWidth, windowHeight, false)
	click(t, tt, "Companion")
	tt.Frame()
	if app.Screen != desktop.PhoneScreen {
		t.Fatalf("screen = %v, want the Companion page", app.Screen)
	}
	mustText(t, tt, "Connect your Companion", "Pixel 8")
}

func TestScenesTheCompanionPage(t *testing.T) {
	cases := map[string]func(t *testing.T, m *phoneModel, tt *ui.Tester){
		"115-companion-app-fleets": func(t *testing.T, m *phoneModel, tt *ui.Tester) {
			click(t, tt, "kiln")
			mint(t, tt)
			tt.Scroll(600, 400, 0, 40)
			tt.Frame()
			mustInk(t, tt, "Copy link", "It pairs the Companion with golden and kiln.")
		},
		"116-companion-app-qr": func(t *testing.T, m *phoneModel, tt *ui.Tester) {
			click(t, tt, "Pair the Hand app")
			tt.Frame()
			tt.Scroll(600, 400, 0, 400)
			tt.Frame()
			want, err := qr.Matrix(appLink)
			if err != nil {
				t.Fatal(err)
			}
			if wrong := qrModulesOnScreen(t, tt, "QR code for the Hand app pairing link", want); wrong != 0 {
				t.Fatalf("%d modules differ", wrong)
			}
		},
		"117-companion-devices": func(t *testing.T, m *phoneModel, tt *ui.Tester) {
			scrollToBottom(tt)
			mustInk(t, tt, "Pixel 8", "Old tablet")
		},
		"118-companion-revoke-partial": func(t *testing.T, m *phoneModel, tt *ui.Tester) {
			partialFailure(m)
			pressBottom(t, tt, "Revoke Pixel 8 everywhere")
			click(t, tt, "Revoke now")
			scrollToBottom(tt)
			mustInk(t, tt, "Dismiss")
		},
		"119-companion-empty": func(t *testing.T, m *phoneModel, tt *ui.Tester) {
			m.data.Devices = nil
			scrollToBottom(tt)
		},
		"120-companion-error": func(t *testing.T, m *phoneModel, tt *ui.Tester) {
			mustInk(t, tt, "The board could not be read", "Retry")
		},
		"121-companion-old": func(t *testing.T, m *phoneModel, tt *ui.Tester) {
			mustInk(t, tt, "This host is too old for the Companion page")
		},
	}
	for base, step := range cases {
		for _, dark := range []bool{false, true} {
			name := base + "-1100x760-" + theme(dark)
			t.Run(name, func(t *testing.T) {
				m := phoneFixture(t)
				switch base {
				case "119-companion-empty":
					m.data.Devices = nil
				case "120-companion-error":
					m.readErr = errors.New("the board did not answer in time")
				case "121-companion-old":
					m.features = []string{"fleets"}
				}
				_, tt := phoneTester(t, m, dark)
				step(t, m, tt)
				shotSized(t, tt, name, windowWidth, windowHeight)
			})
		}
	}
}

func TestLeavingThePageDropsTheCode(t *testing.T) {
	m := phoneFixture(t)
	app, tt := phoneTester(t, m, false)
	mint(t, tt)
	if !desktop.PhoneHeld(app) {
		t.Fatal("no link held after minting")
	}
	app.Show(desktop.BoardScreen)
	if desktop.PhoneHeld(app) {
		t.Fatal("the code or its QR is still held after the page was left")
	}
}

func TestAnExpiredLinkInAReplyLeavesNothingBehind(t *testing.T) {
	m := phoneFixture(t)
	m.data.App = &desktop.PhoneApp{Link: appLink, ExpiresAt: m.clock.Add(-time.Second).Format(time.RFC3339)}
	app, _ := phoneTester(t, m, false)
	if desktop.PhoneHeld(app) {
		t.Fatal("an expired reply left a link in memory")
	}
}

func TestCopyLinkAfterTheLinkExpiredWritesNothing(t *testing.T) {
	m := phoneFixture(t)
	_, tt := phoneTester(t, m, false)
	mint(t, tt)
	*m.clock = m.clock.Add(10 * time.Minute)
	click(t, tt, "Copy link")
	if tt.Clipboard() != "" {
		t.Fatalf("clipboard = %q after the code expired", tt.Clipboard())
	}
}

func TestAStalePageOffersRetryThatReadsAtOnce(t *testing.T) {
	m := phoneFixture(t)
	app, tt := phoneTester(t, m, false)
	clock := newFakeClock()
	app.Clock = clock
	app.StartRefresh()
	m.mu.Lock()
	m.readErr = errors.New("connection refused")
	m.mu.Unlock()
	for range 15 {
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
	}
	mustText(t, tt, "Stale · retrying", "Retry", "Pixel 8")
	m.mu.Lock()
	m.readErr = nil
	m.mu.Unlock()
	click(t, tt, "Retry")
	tt.Frame()
	mustNotText(t, tt, "Stale · retrying")
	mustText(t, tt, "Pixel 8")
}

func TestAFailedFirstReadBacksOffBeforeReadingAgain(t *testing.T) {
	m := phoneFixture(t)
	m.readErr = errors.New("the board did not answer in time")
	app, tt := phoneTester(t, m, false)
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	app.StartRefresh()
	m.mu.Lock()
	before := m.reads
	m.mu.Unlock()
	for range 200 {
		clock.Advance(desktop.FocusedRefresh)
		tt.Frame()
	}
	m.mu.Lock()
	n := m.reads - before
	m.mu.Unlock()
	if n > 12 {
		t.Fatalf("%d reads while the board did not answer; the page does not back off", n)
	}
	mustText(t, tt, "The board could not be read", "Retry")
}

func TestARevokeInOneFleetKeepsTheCompanionInTheOthers(t *testing.T) {
	m := phoneFixture(t)
	_, tt := phoneTester(t, m, false)
	pressBottom(t, tt, "Revoke Pixel 8 in kiln")
	click(t, tt, "Revoke now")
	tt.Frame()
	scrollToBottom(tt)
	mustText(t, tt, "Pixel 8")
	if _, ok := tt.Find("Revoke Pixel 8 in golden"); !ok {
		t.Fatal("Pixel 8 lost its access to golden")
	}
	if _, ok := tt.Find("Revoke Pixel 8 in kiln"); ok {
		t.Fatal("Pixel 8 still has access to kiln")
	}
}

func TestAnEmptyListWithAnUnreachableFleetDoesNotClaimNoneArePaired(t *testing.T) {
	m := phoneFixture(t)
	m.data.Devices = nil
	m.data.Unreachable = []string{"kiln"}
	_, tt := phoneTester(t, m, false)
	mustText(t, tt, "No Companion was found in the fleets that could be read.")
	mustNotText(t, tt, "No Companion is paired.")
}

func TestAnEmptyListWithAnUnverifiedFleetDoesNotClaimNoneArePaired(t *testing.T) {
	m := phoneFixture(t)
	m.data.Devices = nil
	m.data.Unverified = []string{"kiln"}
	_, tt := phoneTester(t, m, false)
	mustText(t, tt, "No Companion was found in the fleets that could be verified.")
	mustNotText(t, tt, "No Companion is paired.")
}

func TestAnEmptyListWithAnUnreachableAndAnUnverifiedFleetNamesBoth(t *testing.T) {
	m := phoneFixture(t)
	m.data.Devices = nil
	m.data.Unreachable = []string{"kiln"}
	m.data.Unverified = []string{"forge"}
	_, tt := phoneTester(t, m, false)
	mustText(t, tt, "No Companion was found in the fleets that could be read and verified.")
	mustNotText(t, tt, "No Companion is paired.")
}

func codeOnScreen(tt *ui.Tester) bool {
	for _, s := range tt.Texts() {
		if strings.Contains(s, appLink) || s == "Copy link" {
			return true
		}
	}
	return false
}

func TestOpeningAPageOverTheCompanionPageDropsTheCode(t *testing.T) {
	cases := []struct {
		name string
		open func(*desktop.App)
		back bool
	}{
		{"ref", func(a *desktop.App) { a.OpenRef("t1") }, true},
		{"link", func(a *desktop.App) { _ = a.OpenLink("handboard://open/" + fleetID + "/task/t1") }, false},
		{"doc", func(a *desktop.App) { a.OpenDoc("README.md") }, true},
	}
	for _, tc := range cases {
		for _, dark := range []bool{false, true} {
			t.Run(tc.name+"/"+theme(dark), func(t *testing.T) {
				m := phoneFixture(t)
				app, tt := phoneTester(t, m, dark)
				mint(t, tt)
				if !codeOnScreen(tt) {
					t.Fatal("no code on screen after minting")
				}
				m.mu.Lock()
				m.readErr = errors.New("the board did not answer in time")
				m.mu.Unlock()
				tc.open(app)
				if app.Screen == desktop.PhoneScreen {
					t.Fatalf("%s did not leave the Companion page", tc.name)
				}
				if desktop.PhoneHeld(app) {
					t.Fatal("the code is still held under the opened page")
				}
				tt.Frame()
				if codeOnScreen(tt) {
					t.Fatal("the code shows with a page open over the Companion page")
				}
				if !tc.back {
					return
				}
				app.CloseViewer()
				tt.Frame()
				if desktop.PhoneHeld(app) || codeOnScreen(tt) {
					t.Fatal("the closed viewer brought the code back with no read")
				}
				mustText(t, tt, "The board could not be read")
			})
		}
	}
}

func TestClosingTheViewerReadsTheCompanionPageAgain(t *testing.T) {
	m := phoneFixture(t)
	app, tt := phoneTester(t, m, false)
	reads := m.reads
	app.OpenRef("t1")
	app.CloseViewer()
	tt.Frame()
	if m.reads <= reads {
		t.Fatal("the page was not read again when the viewer closed")
	}
	mustText(t, tt, "Pixel 8")
}

func TestABoardOutageDropsTheLinkAndItsReturnReadsThePageAtOnce(t *testing.T) {
	m := phoneFixture(t)
	down := false
	app := newDesktop(func() (desktop.ReadModel, error) {
		if down {
			return nil, desktop.ErrNoBoard
		}
		return m, nil
	})
	app.DraftDir = t.TempDir()
	app.Now = func() time.Time { return *m.clock }
	app.Boot()
	app.Show(desktop.PhoneScreen)
	tt := sized(t, app, windowWidth, windowHeight, false)
	mint(t, tt)
	down = true
	app.Refresh()
	tt.Frame()
	if desktop.PhoneHeld(app) {
		t.Fatal("the link is held although there is no board")
	}
	down = false
	app.Refresh()
	tt.Frame()
	mustText(t, tt, "Pixel 8")
}

func TestSwitchingFleetDropsTheCompanionPageData(t *testing.T) {
	m := phoneFixture(t)
	app, tt := phoneTester(t, m, false)
	mint(t, tt)
	if !desktop.PhoneHeld(app) {
		t.Fatal("no link held after minting")
	}
	m.mu.Lock()
	m.readErr = errors.New("the board did not answer in time")
	m.mu.Unlock()
	app.SelectFleet(secondID)
	if desktop.PhoneHeld(app) {
		t.Fatal("the first fleet's code is held after switching fleet")
	}
	tt.Frame()
	if codeOnScreen(tt) {
		t.Fatal("the first fleet's code shows after switching fleet")
	}
}

func TestEndpointIDShowsShortAndCopiesInFull(t *testing.T) {
	const full = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, dark := range []bool{false, true} {
		t.Run(theme(dark), func(t *testing.T) {
			m := phoneFixture(t)
			_, tt := phoneTester(t, m, dark)
			mustText(t, tt, "0123…cdef", "Copy")
			mustNotText(t, tt, full)
			if tt.Clipboard() != "" {
				t.Fatalf("clipboard holds %q before any click", tt.Clipboard())
			}
			click(t, tt, "Copy endpoint ID")
			if tt.Clipboard() != full {
				t.Fatalf("clipboard = %q, want the full endpoint ID", tt.Clipboard())
			}
			tt.Frame()
			mustText(t, tt, "Copied")
			tt.Advance(2 * time.Second)
			tt.Frame()
			mustText(t, tt, "Copy")
		})
	}
}

func TestShortEndpointIDsAreShownWhole(t *testing.T) {
	for _, tc := range []struct{ id, shown string }{
		{"abcd", "abcd"},
		{"abcd1234", "abcd1234"},
		{"abcd12345", "abcd12345"},
		{"abcd123456", "abcd…3456"},
	} {
		m := phoneFixture(t)
		m.data.Iroh.ID = tc.id
		_, tt := phoneTester(t, m, false)
		mustText(t, tt, tc.shown)
		click(t, tt, "Copy endpoint ID")
		if tt.Clipboard() != tc.id {
			t.Fatalf("id %q: clipboard = %q", tc.id, tt.Clipboard())
		}
	}
}

func TestNetworkSentenceFollowsTheSidecar(t *testing.T) {
	m := phoneFixture(t)
	_, tt := phoneTester(t, m, false)
	mustText(t, tt, "The Hand app reaches this computer over iroh with no address to type.")
	m = phoneFixture(t)
	m.data.Iroh = &desktop.PhoneIroh{State: "off", Tone: "neutral", Text: "Companion access over iroh is off."}
	_, tt = phoneTester(t, m, false)
	mustText(t, tt, "The Hand app reaches this computer only over iroh, which is not ready.")
	mustNotText(t, tt, "Copy endpoint ID")
}
