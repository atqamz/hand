package desktop_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop"
)

const (
	appLink = "handboard://c#v=1&e=0123456789abcdef&f=f00000000e0aa&c=K7QM3XRD2P&r=https%3A%2F%2Frelay.example"
)

func (f *fixture) Phone(ctx context.Context, id string) (desktop.Phone, error) {
	return desktop.Phone{}, errors.New("no phone in this fixture")
}

func (f *fixture) PhoneApp(ctx context.Context, id string, req desktop.PhoneAppRequest) (desktop.Phone, error) {
	return desktop.Phone{}, errors.New("no phone in this fixture")
}

func (f *fixture) PhoneRevoke(ctx context.Context, id string, req desktop.PhoneRevokeRequest) (desktop.Phone, error) {
	return desktop.Phone{}, errors.New("no phone in this fixture")
}

type phoneModel struct {
	desktop.ReadModel
	mu       sync.Mutex
	data     desktop.Phone
	features []string
	clock    *time.Time

	readErr, appErr, revokeErr error
	revokeOut                  *desktop.Phone
	reads                      int
	appReqs                    []desktop.PhoneAppRequest
	ignoreFleets               bool
	revokes                    []desktop.PhoneRevokeRequest
	apps                       int

	gate    chan struct{}
	entered chan struct{}

	revokeGate    chan struct{}
	revokeEntered chan struct{}
}

func (m *phoneModel) Features(ctx context.Context, id string) ([]string, error) {
	return m.features, nil
}

func (m *phoneModel) Phone(ctx context.Context, id string) (desktop.Phone, error) {
	if m.entered != nil {
		m.entered <- struct{}{}
		<-m.gate
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads++
	if m.readErr != nil {
		return desktop.Phone{}, m.readErr
	}
	return m.data, nil
}

func (m *phoneModel) expiry() string {
	return m.clock.Add(5 * time.Minute).UTC().Format(time.RFC3339)
}

func (m *phoneModel) PhoneApp(ctx context.Context, id string, req desktop.PhoneAppRequest) (desktop.Phone, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.apps++
	m.appReqs = append(m.appReqs, req)
	if m.appErr != nil {
		return desktop.Phone{}, m.appErr
	}
	fleets := []desktop.PhoneFleetRef{{ID: fleetID, Name: "golden"}}
	for _, f := range req.Fleets {
		if f == secondID && !m.ignoreFleets {
			fleets = append(fleets, desktop.PhoneFleetRef{ID: secondID, Name: "kiln"})
		}
	}
	d := m.data
	d.App = &desktop.PhoneApp{Link: appLink, Fleets: fleets, ExpiresAt: m.expiry()}
	m.data = d
	return d, nil
}

func (m *phoneModel) PhoneRevoke(ctx context.Context, id string, req desktop.PhoneRevokeRequest) (desktop.Phone, error) {
	if m.revokeEntered != nil {
		m.revokeEntered <- struct{}{}
		<-m.revokeGate
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revokes = append(m.revokes, req)
	if m.revokeErr != nil {
		return desktop.Phone{}, m.revokeErr
	}
	if m.revokeOut != nil {
		m.data = *m.revokeOut
		return m.data, nil
	}
	d := m.data
	var kept []desktop.PhoneDevice
	for _, x := range d.Devices {
		switch {
		case req.ID != 0 && x.ID == req.ID:
			continue
		case req.Phone != "" && x.Phone == req.Phone && req.Fleet == "":
			continue
		case req.Phone != "" && x.Phone == req.Phone:
			x.Fleets = slices.DeleteFunc(slices.Clone(x.Fleets), func(f desktop.PhoneAt) bool { return f.ID == req.Fleet })
			if len(x.Fleets) == 0 {
				continue
			}
		}
		kept = append(kept, x)
	}
	d.Devices = kept
	if req.Phone != "" {
		d.Revoke = &desktop.PhoneRevoked{}
		for _, f := range d.Fleets {
			if req.Fleet == "" || f.ID == req.Fleet {
				d.Revoke.Revoked = append(d.Revoke.Revoked, desktop.PhoneFleetRef{ID: f.ID, Name: f.Name})
			}
		}
	}
	m.data = d
	return d, nil
}

func phoneDevices() []desktop.PhoneDevice {
	return []desktop.PhoneDevice{
		{Phone: "ph-pixel", Name: "Pixel 8", Login: "Chrome", PairedAt: "2026-11-20T08:00:00Z", SeenAt: "2026-11-24T09:41:00Z", Fleets: []desktop.PhoneAt{
			{ID: fleetID, Name: "golden", Current: true},
			{ID: secondID, Name: "kiln"},
		}},
		{ID: 7, Name: "Old tablet", PairedAt: "2026-08-02T08:00:00Z", Expired: true},
	}
}

func newPhoneModel(f *fixture) *phoneModel {
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	return &phoneModel{
		ReadModel: f,
		features:  []string{"fleets", "phone"},
		clock:     &now,
		data: desktop.Phone{
			Iroh: &desktop.PhoneIroh{State: "ready", Tone: "pass", Text: "Companion access over iroh is online. The Companion can pair with this host.", ID: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
			Fleets: []desktop.PhoneFleet{
				{ID: fleetID, Name: "golden", Current: true, Selected: true},
				{ID: secondID, Name: "kiln"},
			},
			Devices: phoneDevices(),
		},
	}
}

func phoneFixture(t *testing.T) *phoneModel { return newPhoneModel(goldenFixture(t)) }

func phoneApp(t *testing.T, m *phoneModel) *desktop.App {
	t.Helper()
	inUTC(t)
	app := newDesktop(func() (desktop.ReadModel, error) { return m, nil })
	app.DraftDir = t.TempDir()
	app.Now = func() time.Time { return *m.clock }
	app.Boot()
	app.Show(desktop.PhoneScreen)
	return app
}
