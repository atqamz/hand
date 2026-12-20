package board

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/state"
)

type PhoneRecord struct {
	state.Device
	Seen    time.Time
	Asked   time.Time
	Expired bool
}

type Lister interface {
	PhoneRecords(ctx context.Context) ([]PhoneRecord, error)
}

type Revoker interface {
	RevokePhone(ctx context.Context, rv *Revocation) (int, error)
}

type Revocation struct{ fleet, label string }

type (
	listFunc   func(ctx context.Context, fleet string) ([]PhoneRecord, error)
	revokeFunc func(ctx context.Context, fleet, label string) (int, error)
)

type (
	listKey   struct{}
	revokeKey struct{}
)

var (
	errNotRevocable = errors.New("this revocation does not name this fleet")
	errNotProven    = errors.New("this browser is not signed in to that fleet")
)

type phoneAt struct {
	ID, Name         string
	Current, Expired bool
}

type phoneEntry struct {
	PhoneRecord
	Fleets []phoneAt
}

func (b *Board) PhoneRecords(ctx context.Context) ([]PhoneRecord, error) {
	devices, err := b.st.Devices(ctx)
	if err != nil {
		return nil, err
	}
	b.companions.mu.Lock()
	defer b.companions.mu.Unlock()
	out := make([]PhoneRecord, len(devices))
	for i, d := range devices {
		out[i] = PhoneRecord{d, b.companions.seen[d.ID], b.companions.asked[d.ID], b.lapsed(d)}
	}
	return out, nil
}

func (b *Board) RevokePhone(ctx context.Context, rv *Revocation) (int, error) {
	if rv == nil || rv.fleet == "" || rv.fleet != b.fleetID() {
		return 0, errNotRevocable
	}
	return b.revokeLabel(ctx, rv.label)
}

func (b *Board) revokeLabel(ctx context.Context, label string) (int, error) {
	gone, err := b.st.RevokePhone(ctx, label)
	b.companions.mu.Lock()
	for _, d := range gone {
		delete(b.companions.seen, d.ID)
		delete(b.companions.asked, d.ID)
	}
	b.companions.mu.Unlock()
	if err == nil {
		b.closePeers(gone...)
	}
	return len(gone), err
}

func (b *Board) revokeDevice(ctx context.Context, id int64) (*state.Device, error) {
	d, err := b.st.RevokeDevice(ctx, id)
	missing := errors.Is(err, state.ErrNotFound)
	if err != nil && !missing {
		return nil, err
	}
	b.companions.mu.Lock()
	delete(b.companions.seen, id)
	delete(b.companions.asked, id)
	b.companions.mu.Unlock()
	if missing {
		return nil, nil
	}
	return &d, nil
}

type revokeFailure struct {
	railLink
	err error
}

func (b *Board) revokeAcross(ctx context.Context, targets []railLink, label string) (done []railLink, failed []revokeFailure) {
	detached := context.WithoutCancel(ctx)
	for _, l := range targets {
		work, cancel := context.WithTimeout(detached, pairWait)
		n, err := b.revokeFleet(work, l.ID, label)
		cancel()
		switch {
		case err != nil:
			failed = append(failed, revokeFailure{l, err})
		case n > 0:
			done = append(done, l)
		}
	}
	return done, failed
}

func (b *Board) revokeFleet(ctx context.Context, id, label string) (int, error) {
	if id == b.fleetID() {
		return b.revokeLabel(ctx, label)
	}
	if revoke, ok := ctx.Value(revokeKey{}).(revokeFunc); ok {
		return revoke(ctx, id, label)
	}
	return 0, errors.New("this board cannot reach another fleet")
}

func (b *Board) phoneEntries(ctx context.Context, own []PhoneRecord) ([]phoneEntry, []string) {
	list, _ := ctx.Value(listKey{}).(listFunc)
	var out []*phoneEntry
	byLabel := map[string]*phoneEntry{}
	var unread []string
	add := func(l railLink, r PhoneRecord) {
		if r.Phone == "" {
			if l.Current {
				out = append(out, &phoneEntry{PhoneRecord: r})
			}
			return
		}
		at := phoneAt{ID: l.ID, Name: l.Name, Current: l.Current, Expired: r.Expired}
		if e := byLabel[r.Phone]; e != nil {
			e.Fleets = append(e.Fleets, at)
			e.Seen = laterOf(e.Seen, r.Seen)
			e.Asked = laterOf(e.Asked, r.Asked)
			if r.PairedAt.Before(e.PairedAt) {
				e.PairedAt = r.PairedAt
			}
			return
		}
		e := &phoneEntry{PhoneRecord: r, Fleets: []phoneAt{at}}
		byLabel[r.Phone] = e
		out = append(out, e)
	}
	for _, l := range b.hostFleets(ctx) {
		records := own
		if !l.Current {
			var err error
			if list != nil {
				records, err = list(ctx, l.ID)
			}
			if list == nil || err != nil {
				unread = append(unread, l.Name)
				continue
			}
		}
		for _, r := range records {
			add(l, r)
		}
	}
	entries := make([]phoneEntry, len(out))
	for i, e := range out {
		if len(e.Fleets) == 1 && e.Fleets[0].Current {
			e.Fleets = nil
		}
		entries[i] = *e
	}
	slices.SortStableFunc(entries, func(x, y phoneEntry) int { return x.PairedAt.Compare(y.PairedAt) })
	return entries, unread
}

func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func revokeText(done, failed []string, again string) string {
	var sb strings.Builder
	if len(done) > 0 {
		sb.WriteString("Revoked in " + joined(done) + ". ")
	} else {
		sb.WriteString("Nothing was revoked. ")
	}
	back := "it is back"
	if len(failed) == 1 {
		sb.WriteString(failed[0] + " could not be reached: its record of this Companion, if it has one, is still active. ")
	} else {
		sb.WriteString(joined(failed) + " could not be reached: their records of this Companion, if they have any, are still active. ")
		back = "they are back"
	}
	sb.WriteString("Press " + again + " again when " + back + ".")
	return sb.String()
}
