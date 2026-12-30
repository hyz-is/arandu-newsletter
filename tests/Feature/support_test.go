package feature_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arandu-io/framework/data"
	"github.com/arandu-io/framework/security"
	hedatabase "github.com/arandu-io/hesape/database"
	sqliteconnector "github.com/arandu-io/hesape/database/connectors/sqlite"

	newsletter "github.com/hyz-is/arandu-newsletter"
)

const (
	dsn   = "?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=busy_timeout(20000)"
	realm = "guide"
	news  = "News"
)

// team is a signed-in person the application's rule allows everything.
var team = security.Subject{ID: "ana", Tenant: realm}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time          { return c.now }
func (c *clock) advance(d time.Duration) { c.now = c.now.Add(d) }

// inbox is the application's mail.
type inbox struct {
	codes []newsletter.CodeMessage
	tests []string
}

func (i *inbox) SendCode(_ context.Context, m newsletter.CodeMessage) error {
	i.codes = append(i.codes, m)
	return nil
}

func (i *inbox) SendTest(_ context.Context, to string, _ newsletter.Content) error {
	i.tests = append(i.tests, to)
	return nil
}

func (i *inbox) last() string { return i.codes[len(i.codes)-1].Code }

// service is a delivery service in memory. Like the real one, it takes a group
// of contacts now and adds them later.
type service struct {
	clock     *clock
	lists     map[string]map[string]*newsletter.RemoteContact
	waiting   map[string][]newsletter.RemoteContact
	campaigns map[string]newsletter.RemoteCampaign
	// received is who each launched campaign went to.
	received map[string][]string
	status   map[string]newsletter.CampaignStatus
	launches int
	fail     error
}

func newService(c *clock) *service {
	return &service{clock: c, lists: map[string]map[string]*newsletter.RemoteContact{}, waiting: map[string][]newsletter.RemoteContact{},
		campaigns: map[string]newsletter.RemoteCampaign{}, received: map[string][]string{}, status: map[string]newsletter.CampaignStatus{}}
}

func (s *service) UnsubscribeURL() string { return "{{leave}}" }

func (s *service) CreateList(context.Context, string) (string, error) {
	id := fmt.Sprintf("book-%d", len(s.lists)+1)
	s.lists[id] = map[string]*newsletter.RemoteContact{}
	return id, s.fail
}

func (s *service) Contacts(_ context.Context, id string) ([]newsletter.RemoteContact, error) {
	if s.fail != nil {
		return nil, s.fail
	}
	for _, c := range s.waiting[id] {
		if s.lists[id][c.Email] == nil {
			c.ID, c.Subscribed, c.UpdatedAt = "contact:"+c.Email, true, s.clock.Now()
			s.lists[id][c.Email] = &c
		}
	}
	s.waiting[id] = nil
	var out []newsletter.RemoteContact
	for _, c := range s.lists[id] {
		out = append(out, *c)
	}
	return out, nil
}

func (s *service) Add(_ context.Context, id string, contacts []newsletter.RemoteContact) error {
	s.waiting[id] = append(s.waiting[id], contacts...)
	return nil
}

func (s *service) SetSubscribed(_ context.Context, id, contact string, on bool) error {
	c := s.lists[id][strings.TrimPrefix(contact, "contact:")]
	c.Subscribed, c.Reason, c.UpdatedAt = on, "", s.clock.Now()
	return nil
}

func (s *service) Forget(_ context.Context, id, email string) error {
	if s.fail != nil {
		return s.fail
	}
	delete(s.lists[id], email)
	return nil
}

func (s *service) CreateCampaign(_ context.Context, c newsletter.RemoteCampaign) (string, error) {
	id := fmt.Sprintf("campaign-%d", len(s.campaigns)+1)
	s.campaigns[id], s.status[id] = c, newsletter.CampaignDraft
	return id, nil
}

func (s *service) Launch(_ context.Context, id string) error {
	if s.status[id] != newsletter.CampaignDraft {
		return nil
	}
	s.launches++
	s.status[id] = newsletter.CampaignSending
	for _, c := range s.lists[s.campaigns[id].ListID] {
		if c.Subscribed {
			s.received[id] = append(s.received[id], c.Email)
		}
	}
	return nil
}

func (s *service) Pause(_ context.Context, id string) error {
	s.status[id] = newsletter.CampaignPaused
	return nil
}

func (s *service) Resume(_ context.Context, id string) error {
	s.status[id] = newsletter.CampaignSending
	return nil
}

func (s *service) Numbers(_ context.Context, id string) (newsletter.Numbers, error) {
	n := len(s.received[id])
	return newsletter.Numbers{Status: s.status[id], Total: n, Delivered: n}, nil
}

// leave is a person clicking the link to leave.
func (s *service) leave(list, email string, reason newsletter.Reason) {
	c := s.lists[list][email]
	c.Subscribed, c.Reason, c.UpdatedAt = false, reason, s.clock.Now()
}

type world struct {
	t       *testing.T
	news    *newsletter.Service
	mail    *inbox
	remote  *service
	clock   *clock
	renders func(newsletter.Content) (string, error)
}

func render(c newsletter.Content) (string, error) {
	return "<h1>" + c.Heading + "</h1><a href=\"" + c.UnsubscribeURL + "\">leave</a>", nil
}

func install(t *testing.T) *world {
	t.Helper()
	path := filepath.Join(t.TempDir(), "newsletter.sqlite")
	db, err := sql.Open(sqliteconnector.SQLiteConnector{}.DriverName(), "file:"+path+dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	conn := hedatabase.NewConnection(db, path, "", map[string]any{"driver": string(hedatabase.DialectSQLite), "name": "newsletter-test"})
	handle := data.Wrap(db, data.DialectSQLite)
	w := &world{t: t, mail: &inbox{}, clock: &clock{now: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)}, renders: render}
	w.remote = newService(w.clock)
	module, err := newsletter.New(newsletter.Config{
		Tenant: realm, Key: []byte(strings.Repeat("k", 32)), From: "News <news@example.com>",
		Allow: func(_ context.Context, s security.Subject, _ security.Action) error {
			if s.ID != team.ID {
				return errors.New("not the team")
			}
			return nil
		},
		Render: func(c newsletter.Content) (string, error) { return w.renders(c) },
		Mailer: w.mail, Deliverer: w.remote, Now: w.clock.Now,
	}, handle)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range module.Migrations() {
		if err := m.Up(context.Background(), hedatabase.ForMigrations(conn)); err != nil {
			t.Fatal(err)
		}
	}
	w.news = module.Service()
	return w
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) run() {
	w.t.Helper()
	w.must(w.news.Run(context.Background(), security.SystemGrant(newsletter.ActionRun, realm)))
}

// signUp is a person who types the address and then the code.
func (w *world) signUp(email string) {
	w.t.Helper()
	w.must(w.news.Subscribe(context.Background(), form(email)))
	w.must(w.news.Confirm(context.Background(), news, email, w.mail.last()))
}

func form(email string) newsletter.SignUp {
	return newsletter.SignUp{List: news, Email: email, Accepted: true, ConsentText: "I want the news by e-mail.", Source: "/news"}
}

func (w *world) list() newsletter.ListSummary {
	w.t.Helper()
	lists, err := w.news.Lists(context.Background(), team)
	w.must(err)
	if len(lists) != 1 {
		w.t.Fatalf("%d lists, want 1", len(lists))
	}
	return lists[0]
}

func (w *world) queued(listID string) *newsletter.Campaign {
	w.t.Helper()
	c, err := w.news.SaveDraft(context.Background(), team, "", draft(listID))
	w.must(err)
	c, err = w.news.Send(context.Background(), team, c.ID, nil)
	w.must(err)
	return c
}

func draft(listID string) newsletter.Draft {
	return newsletter.Draft{ListID: listID, Subject: "We are live", Heading: "We are live", Body: "First.\n\nSecond.",
		ButtonLabel: "Open", ButtonURL: "https://example.com"}
}
