package portal

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/AzizJabri/oxahost-cli/internal/model"
)

// Actions of a Change.
const (
	ActionAdd    = "add"
	ActionChange = "change"
	ActionDelete = "delete"
)

// Change is one step of restoring a zone. From is nil when adding, To when deleting.
type Change struct {
	Action   string
	From, To *model.Record
	Note     string
}

// Skipped is a record of the backup that cannot be put back.
type Skipped struct {
	Record model.Record
	Reason string
}

// Plan is what restoring a backup would do.
type Plan struct {
	Changes []Change
	Skipped []Skipped
	// Kept are records that are not in the backup and stay.
	Kept []model.Record

	want  []model.Record
	exact bool
}

// The TTLs the panel accepts. Older records may have others.
var panelTTLs = []int{600, 3600, 43200, 86400, 172800}

// storableTTL is the nearest TTL that the panel accepts and that is not longer.
func storableTTL(ttl int) int {
	best := panelTTLs[0]
	for _, t := range panelTTLs {
		if t <= ttl {
			best = t
		}
	}
	return best
}

// PlanRestore compares the zone with the records of a backup. Records that are not
// in the backup are kept, unless exact is set.
func (m *Records) PlanRestore(ctx context.Context, want []model.Record, exact bool) (*Plan, error) {
	have, err := m.all(ctx)
	if err != nil {
		return nil, err
	}
	return planRestore(have, want, exact), nil
}

// protected records belong to the zone itself and are never changed.
func protected(r model.Record) bool { return r.Type == "SOA" || r.Type == "NS" && r.Name == "@" }

func planRestore(have, want []model.Record, exact bool) *Plan {
	p := &Plan{want: want, exact: exact}
	var missing []model.Record
	extra := slices.Clone(have)
	// take removes the first extra record that matches.
	take := func(match func(model.Record) bool) *model.Record {
		i := slices.IndexFunc(extra, match)
		if i < 0 {
			return nil
		}
		r := extra[i]
		extra = slices.Delete(extra, i, i+1)
		return &r
	}
	for _, w := range want {
		if w.Type != "SOA" && take(func(h model.Record) bool { return restored(h, w) }) == nil {
			missing = append(missing, w)
		}
	}
	extra = slices.DeleteFunc(extra, protected)

	// The same record with another TTL, priority or comment.
	missing = slices.DeleteFunc(missing, func(w model.Record) bool {
		if protected(w) {
			p.Skipped = append(p.Skipped, Skipped{w, "the domain's own NS records are never changed"})
			return true
		}
		h := take(func(h model.Record) bool { return identity(h) == identity(w) })
		if h != nil {
			p.change(h, w)
		}
		return h != nil
	})
	// The only one of its name and type has another value.
	alike := func(recs []model.Record, r model.Record) (n int) {
		for _, x := range recs {
			if x.Name == r.Name && x.Type == r.Type {
				n++
			}
		}
		return n
	}
	var adds []model.Record
	for _, w := range missing {
		if alike(missing, w) == 1 && alike(extra, w) == 1 {
			p.change(take(func(h model.Record) bool { return h.Name == w.Name && h.Type == w.Type }), w)
		} else {
			adds = append(adds, w)
		}
	}

	// A CNAME cannot share its name, so what is in its way goes first.
	inTheWay := func(h, w model.Record) bool {
		return h.Name == w.Name && (h.Type == "CNAME") != (w.Type == "CNAME")
	}
	var deletes []Change
	if exact {
		for _, h := range extra {
			c := Change{Action: ActionDelete, From: &h}
			if slices.ContainsFunc(adds, func(w model.Record) bool { return inTheWay(h, w) }) {
				p.Changes = append(p.Changes, c)
			} else {
				deletes = append(deletes, c)
			}
		}
	} else {
		p.Kept = extra
	}
	for _, w := range adds {
		if i := slices.IndexFunc(p.Kept, func(h model.Record) bool { return inTheWay(h, w) }); i >= 0 {
			p.Skipped = append(p.Skipped, Skipped{w,
				fmt.Sprintf("%s now has a %s record, and a CNAME cannot share its name; --exact would delete it", w.Name, p.Kept[i].Type)})
			continue
		}
		to, note := storable(w)
		p.Changes = append(p.Changes, Change{ActionAdd, nil, &to, note})
	}
	p.Changes = append(p.Changes, deletes...)
	return p
}

func (p *Plan) change(from *model.Record, w model.Record) {
	to, note := storable(w)
	p.Changes = append(p.Changes, Change{ActionChange, from, &to, note})
}

// storable is the record as the panel can store it.
func storable(w model.Record) (to model.Record, note string) {
	if w.TTL != nil {
		if ttl := storableTTL(*w.TTL); ttl != *w.TTL {
			note = fmt.Sprintf("the panel no longer accepts TTL %d", *w.TTL)
			w.TTL = &ttl
		}
	}
	return w, note
}

// restored reports whether h is what restoring w gives, or w itself.
func restored(h, w model.Record) bool {
	return identity(h) == identity(w) &&
		(w.TTL == nil || h.TTL != nil && (*h.TTL == *w.TTL || *h.TTL == storableTTL(*w.TTL))) &&
		(w.Priority == nil || h.Priority != nil && *h.Priority == *w.Priority) &&
		squash(model.Deref(h.Comment)) == squash(model.Deref(w.Comment))
}

// fingerprint tells apart records that differ in anything but their position.
func fingerprint(r *model.Record) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("%s\x00%s\x00%s\x00%s", identity(*r), showInt(r.TTL), showInt(r.Priority), squash(model.Deref(r.Comment)))
}

func sameChanges(a, b *Plan) bool {
	return slices.EqualFunc(a.Changes, b.Changes, func(x, y Change) bool {
		return x.Action == y.Action && fingerprint(x.From) == fingerprint(y.From) && fingerprint(x.To) == fingerprint(y.To)
	})
}

// Restore carries out a plan and returns how many changes were made. It stops at
// the first error. done is called after each change.
func (m *Records) Restore(ctx context.Context, plan *Plan, done func(Change)) (int, error) {
	have, err := m.all(ctx)
	if err != nil {
		return 0, err
	}
	if !sameChanges(plan, planRestore(have, plan.want, plan.exact)) {
		return 0, errors.New("The zone changed in the meantime")
	}
	for i, c := range plan.Changes {
		if err := m.apply(ctx, c); err != nil {
			return i, err
		}
		done(c)
	}
	return len(plan.Changes), nil
}

func (m *Records) apply(ctx context.Context, c Change) error {
	if c.Action == ActionAdd {
		before := slices.DeleteFunc(slices.Clone(m.last), func(r model.Record) bool { return r.Type != c.To.Type || r.Name != c.To.Name })
		_, err := m.add(ctx, model.Fields{Name: &c.To.Name, Type: &c.To.Type, Content: model.Ptr(c.To.ContentString()),
			TTL: c.To.TTL, Priority: c.To.Priority, Comment: c.To.Comment}, before)
		return err
	}
	// Earlier steps may have moved it.
	i := slices.IndexFunc(m.last, func(r model.Record) bool { return fingerprint(&r) == fingerprint(c.From) })
	if i < 0 {
		return fmt.Errorf("The %s record %s is no longer in the zone", c.From.Type, c.From.Name)
	}
	cur := m.last[i]
	if c.Action == ActionDelete {
		_, err := m.Delete(ctx, cur.ID, &cur)
		return err
	}
	f := model.Fields{TTL: c.To.TTL, Priority: c.To.Priority, Comment: model.Ptr(model.Deref(c.To.Comment))}
	if identity(cur) != identity(*c.To) {
		f.Content = model.Ptr(c.To.ContentString())
	}
	_, err := m.update(ctx, cur, f)
	return err
}
