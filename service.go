package newsletter

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/arandu-io/framework/data"
	"github.com/arandu-io/framework/security"
	"github.com/arandu-io/framework/validation"
	hdatabase "github.com/arandu-io/hesape/database"
	"github.com/arandu-io/hesape/pagination"
	activitylog "github.com/hyz-is/arandu-activitylog"
)

// MaxImport is how many contacts one import takes.
const MaxImport = 5000

// Service orchestrates the use cases. It is the only owner of the database
// handle: every method asks the policy for a Grant before it reaches a Model.
type Service struct {
	db     *data.DB
	cfg    Config
	policy Policy
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC() }

func (s *Service) resource() Resource { return Resource{Tenant: s.cfg.Tenant} }

func (s *Service) refuse(field, key string) error {
	return validation.Errors{field: {s.cfg.message(key)}}
}

// record writes one entry of the activity log. It carries no address.
func (s *Service) record(ctx context.Context, g security.Grant, event, kind, id, text string, properties map[string]any) error {
	if s.cfg.Activity == nil {
		return nil
	}
	if m := s.cfg.Messages[event]; m != "" {
		text = m
	}
	entry := s.cfg.Activity.In(ctx, g, "newsletter").Event(event).OnRef(activitylog.Ref{Type: kind, ID: id})
	if who := g.Subject(); who.ID != "" {
		entry = entry.ByRef(activitylog.Ref{Type: "user", ID: who.ID})
	}
	_, err := entry.WithProperties(properties).Log(text)
	return err
}

// ListSummary is a list with how many people stand where.
type ListSummary struct {
	*List
	Confirmed, Pending, Left int64
}

// Lists answers every list, by name.
func (s *Service) Lists(ctx context.Context, actor security.Subject) ([]ListSummary, error) {
	g, err := security.Authorize(ctx, s.policy, actor, ActionRead, s.resource())
	if err != nil {
		return nil, err
	}
	rows, err := Lists(s.db).OrderBy("name").Get(ctx, g)
	if err != nil {
		return nil, err
	}
	out := make([]ListSummary, 0, len(rows))
	for _, row := range rows {
		sum, err := s.summary(ctx, g, row)
		if err != nil {
			return nil, err
		}
		out = append(out, sum)
	}
	return out, nil
}

// FindList answers one list.
func (s *Service) FindList(ctx context.Context, actor security.Subject, id string) (ListSummary, error) {
	g, err := security.Authorize(ctx, s.policy, actor, ActionRead, s.resource())
	if err != nil {
		return ListSummary{}, err
	}
	row, err := s.list(ctx, g, id)
	if err != nil {
		return ListSummary{}, err
	}
	return s.summary(ctx, g, row)
}

func (s *Service) summary(ctx context.Context, g security.Grant, row *List) (ListSummary, error) {
	sum := ListSummary{List: row}
	for status, into := range map[Status]*int64{StatusConfirmed: &sum.Confirmed, StatusPending: &sum.Pending, StatusLeft: &sum.Left} {
		n, err := Subscribers(s.db).Where("list_id", "=", row.ID).Where("status", "=", string(status)).Count(ctx, g)
		if err != nil {
			return ListSummary{}, err
		}
		*into = n
	}
	return sum, nil
}

func (s *Service) list(ctx context.Context, g security.Grant, id string) (*List, error) {
	row, err := Lists(s.db).WhereKey(id).First(ctx, g)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	return row, nil
}

// CreateList makes a list.
func (s *Service) CreateList(ctx context.Context, actor security.Subject, name, description string) (*List, error) {
	name, description = oneLine(name), oneLine(description)
	e := validation.Errors{}
	s.text(e, "name", name, maxListNameLen, true)
	s.text(e, "description", description, maxDescriptionLen, false)
	if e.Any() {
		return nil, e
	}
	g, err := security.Authorize(ctx, s.policy, actor, ActionWrite, s.resource())
	if err != nil {
		return nil, err
	}
	var row *List
	err = hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		if row, err = s.createList(ctx, g, name, description); err != nil {
			return err
		}
		return s.record(ctx, g, "newsletter.list_created", "newsletter_list", row.ID, "Newsletter list created", map[string]any{"name": name})
	})
	return row, err
}

func (s *Service) createList(ctx context.Context, g security.Grant, name, description string) (*List, error) {
	taken, err := Lists(s.db).Where("name", "=", name).Exists(ctx, g)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, s.refuse("name", "list_name")
	}
	row, err := Lists(s.db).New()
	if err != nil {
		return nil, err
	}
	if row.ID, err = data.NewID(); err != nil {
		return nil, err
	}
	row.TenantID, row.Name, row.Description = data.Tenant(g), name, description
	row.CreatedAt = s.now()
	row.UpdatedAt = row.CreatedAt
	_, err = row.Save(ctx, g)
	return row, err
}

// SubscriberListing is what the list of contacts may be searched, sorted and
// filtered by, for a table of the application to draw.
var SubscriberListing = func() *pagination.Listing {
	listing, err := pagination.NewListing(pagination.ListingSpec{
		Search:      []string{"email", "name"},
		Sorts:       map[string]string{"email": "email", "name": "name", "created_at": "created_at"},
		DefaultSort: "created_at", DefaultDir: pagination.SortDesc, TieBreak: "id",
		PageSizes: []int{10, 25, 50}, DefaultPageSize: 25,
		Hideable: []string{"name", "origin", "created_at"},
		Facets: []pagination.FacetSpec{
			{Key: "status", Column: "status", Values: []string{string(StatusConfirmed), string(StatusPending), string(StatusLeft)}},
		},
	})
	if err != nil {
		panic("newsletter: the subscriber listing: " + err.Error())
	}
	return listing
}()

// ListSubscribers answers a page of the people on a list.
func (s *Service) ListSubscribers(ctx context.Context, actor security.Subject, listID string, state pagination.ListingState, path string) ([]*Subscriber, *pagination.ListingResult, error) {
	g, err := security.Authorize(ctx, s.policy, actor, ActionRead, s.resource())
	if err != nil {
		return nil, nil, err
	}
	return Subscribers(s.db).Where("list_id", "=", listID).Listing(ctx, g, state, path)
}

// Import is a group of contacts the team records at once.
type Import struct {
	ListID string
	// Text has one contact per line: the address, and the name before or after
	// it, split by a comma, a semicolon or a tab.
	Text string
	// Origin and Note are how these people came to the list. Both are required.
	Origin Origin
	Note   string
}

// ImportResult says what became of each contact.
type ImportResult struct {
	// Added are now on the list. Kept were on it already. Left had asked to
	// leave, here or on another list, and were not put back. Invalid are the
	// lines with no address.
	Added, Kept, Left, Invalid int
}

// Contact is an address and the name of its owner.
type Contact struct{ Email, Name string }

// ParseContacts reads one contact per line and answers how many lines had no
// address. An address that repeats is read once, and a heading is skipped.
func ParseContacts(text string) (contacts []Contact, invalid int) {
	seen := map[string]bool{}
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" {
			continue
		}
		var c Contact
		for _, cell := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ';' || r == '\t' }) {
			cell = strings.Trim(strings.TrimSpace(cell), `"`)
			switch email := NormalizeEmail(cell); {
			case c.Email == "" && validEmail(email):
				c.Email = email
			case c.Name == "" && cell != "" && !strings.Contains(cell, "@"):
				c.Name = cut(oneLine(cell), maxNameLen)
			}
		}
		switch {
		case c.Email == "":
			if i > 0 || strings.Contains(line, "@") {
				invalid++
			}
		case !seen[c.Email]:
			seen[c.Email] = true
			contacts = append(contacts, c)
		}
	}
	return contacts, invalid
}

// ImportContacts records contacts whose origin the team declares. They are
// confirmed from the start: the origin is the record of why.
func (s *Service) ImportContacts(ctx context.Context, actor security.Subject, in Import) (ImportResult, error) {
	var out ImportResult
	contacts, invalid := ParseContacts(in.Text)
	out.Invalid = invalid
	in.Note = oneLine(in.Note)
	e := validation.Errors{}
	if !in.Origin.Declarable() {
		e.Add("origin", s.cfg.message("origin"))
	}
	s.text(e, "note", in.Note, maxNoteLen, true)
	switch {
	case len(contacts) == 0:
		e.Add("contacts", s.cfg.message("no_contacts"))
	case len(contacts) > MaxImport:
		e.Add("contacts", s.cfg.message("too_many"))
	}
	if e.Any() {
		return out, e
	}
	g, err := security.Authorize(ctx, s.policy, actor, ActionWrite, s.resource())
	if err != nil {
		return out, err
	}
	err = hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		list, err := s.list(ctx, g, in.ListID)
		if err != nil {
			return err
		}
		for _, c := range contacts {
			rows, err := Subscribers(s.db).Where("email", "=", c.Email).Get(ctx, g)
			if err != nil {
				return err
			}
			var here *Subscriber
			left := false
			for _, row := range rows {
				left = left || row.Status == StatusLeft
				if row.ListID == list.ID {
					here = row
				}
			}
			switch {
			case here != nil && here.Status == StatusConfirmed:
				out.Kept++
				continue
			case left:
				out.Left++
				continue
			case here == nil:
				if here, err = s.newSubscriber(g, list.ID, c.Email); err != nil {
					return err
				}
			}
			if c.Name != "" {
				here.Name = c.Name
			}
			here.Origin, here.OriginNote = in.Origin, in.Note
			here.Confirm(s.now())
			if _, err := here.Save(ctx, g); err != nil {
				return err
			}
			out.Added++
		}
		return s.record(ctx, g, "newsletter.contacts_imported", "newsletter_list", list.ID, "Contacts recorded on a newsletter list",
			map[string]any{"added": out.Added, "kept": out.Kept, "left": out.Left, "invalid": out.Invalid, "origin": string(in.Origin), "note": in.Note})
	})
	return out, err
}

func (s *Service) newSubscriber(g security.Grant, listID, email string) (*Subscriber, error) {
	row, err := Subscribers(s.db).New()
	if err != nil {
		return nil, err
	}
	if row.ID, err = data.NewID(); err != nil {
		return nil, err
	}
	row.TenantID, row.ListID, row.Email, row.Status = data.Tenant(g), listID, email, StatusPending
	row.CreatedAt = s.now()
	row.UpdatedAt = row.CreatedAt
	return row, nil
}

// Unsubscribe takes a person out of every list, at their request.
func (s *Service) Unsubscribe(ctx context.Context, actor security.Subject, id string) error {
	g, err := security.Authorize(ctx, s.policy, actor, ActionWrite, s.resource())
	if err != nil {
		return err
	}
	row, err := Subscribers(s.db).WhereKey(id).First(ctx, g)
	if err != nil {
		return err
	}
	if row == nil {
		return ErrNotFound
	}
	return hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		if err := s.leaveEverywhere(ctx, g, row.Email, ReasonAsked, s.now()); err != nil {
			return err
		}
		return s.record(ctx, g, "newsletter.contact_left", "newsletter_subscriber", row.ID, "Contact taken out of the newsletter", nil)
	})
}

// leaveEverywhere takes an address out of every list and asks for the lists to
// be levelled on the next run.
func (s *Service) leaveEverywhere(ctx context.Context, g security.Grant, email string, reason Reason, at time.Time) error {
	rows, err := Subscribers(s.db).Where("email", "=", email).Get(ctx, g)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if !row.Leave(reason, at) {
			continue
		}
		if _, err := row.Save(ctx, g); err != nil {
			return err
		}
		if _, err := Lists(s.db).WhereKey(row.ListID).Update(ctx, g, map[string]any{"synced_at": nil}); err != nil {
			return err
		}
	}
	return nil
}

// Erase removes a person from every list for good, here and on the delivery
// service, at the request of the holder of the data. Nothing remembers the
// address afterwards, so a later import would record it again: Unsubscribe is
// the act for somebody who only does not want the messages.
//
// It writes only to the database, so it can run inside the transaction that
// closes an account. A contact the delivery service has stays, out of every
// list and without its data, until Run has the service forget the address.
func (s *Service) Erase(ctx context.Context, actor security.Subject, id string) error {
	g, err := security.Authorize(ctx, s.policy, actor, ActionWrite, s.resource())
	if err != nil {
		return err
	}
	row, err := Subscribers(s.db).WhereKey(id).First(ctx, g)
	if err != nil {
		return err
	}
	if row == nil {
		return ErrNotFound
	}
	return hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		if err := s.erase(ctx, g, row.Email); err != nil {
			return err
		}
		return s.record(ctx, g, "newsletter.contact_erased", "newsletter_subscriber", row.ID, "Contact erased from the newsletter", nil)
	})
}

// EraseEmail is Erase for an address, for the application's own erasure of an
// account. The Grant is the application's, issued for ActionRun.
func (s *Service) EraseEmail(ctx context.Context, g security.Grant, email string) error {
	if err := g.Check(ActionRun); err != nil {
		return err
	}
	return s.erase(ctx, g, NormalizeEmail(email))
}

func (s *Service) erase(ctx context.Context, g security.Grant, email string) error {
	rows, err := Subscribers(s.db).Where("email", "=", email).Get(ctx, g)
	if err != nil {
		return err
	}
	for _, row := range rows {
		list, err := s.list(ctx, g, row.ListID)
		if err != nil {
			return err
		}
		if list.RemoteID == "" || s.cfg.Deliverer == nil {
			if _, err := Subscribers(s.db).WhereKey(row.ID).Delete(ctx, g); err != nil {
				return err
			}
			continue
		}
		now := s.now()
		if _, err := Subscribers(s.db).WhereKey(row.ID).Update(ctx, g, map[string]any{
			"status": string(StatusLeft), "left_reason": string(ReasonErased), "left_at": now, "updated_at": now,
			"name": "", "origin_note": "", "consent_text": "", "code_hash": "", "code_expires_at": nil,
		}); err != nil {
			return err
		}
	}
	return nil
}

// forgetErased has the delivery service forget the addresses being erased and
// then removes each row. One it could not reach is tried again on the next run.
func (s *Service) forgetErased(ctx context.Context, g security.Grant) error {
	rows, err := Subscribers(s.db).Where("left_reason", "=", string(ReasonErased)).Get(ctx, g)
	if err != nil {
		return err
	}
	var failed []error
	for _, row := range rows {
		list, err := s.list(ctx, g, row.ListID)
		if err == nil && list.RemoteID != "" {
			err = s.cfg.Deliverer.Forget(ctx, list.RemoteID, row.Email)
		}
		if err == nil {
			// The condition keeps a person who signed up again meanwhile.
			_, err = Subscribers(s.db).WhereKey(row.ID).Where("left_reason", "=", string(ReasonErased)).Delete(ctx, g)
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("newsletter: erasing contact %s: %w", row.ID, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) text(e validation.Errors, field, value string, limit int, required bool) {
	switch {
	case required && strings.TrimSpace(value) == "":
		e.Add(field, s.cfg.message("required"))
	case utf8.RuneCountInString(value) > limit:
		e.Add(field, s.cfg.message("too_long"))
	}
}

func oneLine(v string) string { return strings.Join(strings.Fields(v), " ") }

func cut(v string, limit int) string {
	if r := []rune(v); len(r) > limit {
		return string(r[:limit])
	}
	return v
}

// validEmail reports whether a normalized address can be written to: a bare
// address with a dotted domain, and no display name.
func validEmail(email string) bool {
	if email == "" || len(email) > maxEmailLen || strings.ContainsAny(email, " <>\"") {
		return false
	}
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email {
		return false
	}
	_, domain, _ := strings.Cut(email, "@")
	return strings.Contains(strings.Trim(domain, "."), ".")
}

// validURL reports whether an address can be opened from an inbox: absolute and
// https, or http on this machine for development.
func validURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || len(raw) > maxURLLen || u.User != nil {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))
}
