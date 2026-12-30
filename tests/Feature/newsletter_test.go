package feature_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arandu-io/framework/security"
	"github.com/arandu-io/framework/validation"

	newsletter "github.com/hyz-is/arandu-newsletter"
)

var ctx = context.Background()

func refusedOn(t *testing.T, err error, field string) {
	t.Helper()
	var e validation.Errors
	if !errors.As(err, &e) || len(e[field]) == 0 {
		t.Fatalf("error = %v, want one on %q", err, field)
	}
}

func TestASignUpCountsOnlyAfterItsCode(t *testing.T) {
	w := install(t)
	w.must(w.news.Subscribe(ctx, form(" Bia@Example.com ")))
	if got := w.list(); got.Pending != 1 || got.Confirmed != 0 {
		t.Fatalf("list = %d pending, %d confirmed; want 1 and 0", got.Pending, got.Confirmed)
	}
	refusedOn(t, w.news.Confirm(ctx, news, "bia@example.com", "wrong"), "code")
	w.must(w.news.Confirm(ctx, news, "bia@example.com", w.mail.last()))
	if got := w.list(); got.Confirmed != 1 {
		t.Fatalf("confirmed = %d, want 1", got.Confirmed)
	}
	refusedOn(t, w.news.Confirm(ctx, news, "bia@example.com", w.mail.last()), "code")
}

func TestASignUpNeedsTheConsent(t *testing.T) {
	w := install(t)
	in := form("bia@example.com")
	in.Accepted = false
	refusedOn(t, w.news.Subscribe(ctx, in), "accepted")
	for _, bad := range []string{"", "bia", "bia@host", "Bia <bia@example.com>", "a b@example.com"} {
		refusedOn(t, w.news.Subscribe(ctx, form(bad)), "email")
	}
	if len(w.mail.codes) != 0 {
		t.Fatalf("%d codes were sent", len(w.mail.codes))
	}
}

func TestACodeExpiresAndStopsAfterFiveGuesses(t *testing.T) {
	w := install(t)
	w.must(w.news.Subscribe(ctx, form("bia@example.com")))
	for range 5 {
		refusedOn(t, w.news.Confirm(ctx, news, "bia@example.com", "x"), "code")
	}
	refusedOn(t, w.news.Confirm(ctx, news, "bia@example.com", w.mail.last()), "code")

	// A second code inside a minute is not sent, and the answer is the same.
	w.must(w.news.Subscribe(ctx, form("bia@example.com")))
	if len(w.mail.codes) != 1 {
		t.Fatalf("%d codes, want 1", len(w.mail.codes))
	}
	w.clock.advance(2 * time.Minute)
	w.must(w.news.Subscribe(ctx, form("bia@example.com")))
	w.clock.advance(31 * time.Minute)
	refusedOn(t, w.news.Confirm(ctx, news, "bia@example.com", w.mail.last()), "code")
}

func TestASignUpNobodyConfirmsIsErased(t *testing.T) {
	w := install(t)
	w.must(w.news.Subscribe(ctx, form("bia@example.com")))
	w.clock.advance(6 * 24 * time.Hour)
	w.run()
	if w.list().Pending != 1 {
		t.Fatal("erased before its time")
	}
	w.clock.advance(2 * 24 * time.Hour)
	w.run()
	if w.list().Pending != 0 {
		t.Fatal("a sign-up nobody confirmed was kept")
	}
}

func TestTheTeamRecordsContactsWithTheirOrigin(t *testing.T) {
	w := install(t)
	list, err := w.news.CreateList(ctx, team, "Owners", "")
	w.must(err)
	in := newsletter.Import{ListID: list.ID, Text: "email;name\nana@example.com;Ana Lima\nCaio,CAIO@example.com\nana@example.com\nnot an address @"}
	_, err = w.news.ImportContacts(ctx, team, in)
	refusedOn(t, err, "origin")
	refusedOn(t, err, "note")
	in.Origin, in.Note = newsletter.OriginForm, "Fair"
	_, err = w.news.ImportContacts(ctx, team, in)
	refusedOn(t, err, "origin")

	in.Origin = newsletter.OriginAsked
	got, err := w.news.ImportContacts(ctx, team, in)
	w.must(err)
	if want := (newsletter.ImportResult{Added: 2, Invalid: 1}); got != want {
		t.Fatalf("import = %+v, want %+v", got, want)
	}
	got, err = w.news.ImportContacts(ctx, team, in)
	w.must(err)
	if want := (newsletter.ImportResult{Kept: 2, Invalid: 1}); got != want {
		t.Fatalf("second import = %+v, want %+v", got, want)
	}
}

func TestSomebodyWhoLeftIsNotPutBackByTheTeam(t *testing.T) {
	w := install(t)
	w.signUp("bia@example.com")
	first := w.list()
	rows, _, err := w.news.ListSubscribers(ctx, team, first.ID, newsletter.SubscriberListing.Parse(nil), "/x")
	w.must(err)
	w.must(w.news.Unsubscribe(ctx, team, rows[0].ID))

	other, err := w.news.CreateList(ctx, team, "Owners", "")
	w.must(err)
	for _, id := range []string{first.ID, other.ID} {
		got, err := w.news.ImportContacts(ctx, team, newsletter.Import{ListID: id, Text: "bia@example.com", Origin: newsletter.OriginAsked, Note: "Fair"})
		w.must(err)
		if got.Left != 1 || got.Added != 0 {
			t.Fatalf("import = %+v, want the contact left out", got)
		}
	}
	// Only the person comes back, by the form.
	w.clock.advance(time.Hour)
	w.signUp("bia@example.com")
	sum, err := w.news.FindList(ctx, team, first.ID)
	w.must(err)
	if sum.Confirmed != 1 {
		t.Fatal("the person could not come back")
	}
}

func TestACampaignLeavesOnceToWhoConfirmed(t *testing.T) {
	w := install(t)
	w.signUp("ana@example.com")
	w.signUp("bia@example.com")
	w.must(w.news.Subscribe(ctx, form("pending@example.com")))
	c := w.queued(w.list().ID)

	w.run()
	if w.remote.launches != 0 {
		t.Fatal("the campaign left before the delivery service had the list")
	}
	w.run()
	w.run()
	if w.remote.launches != 1 {
		t.Fatalf("%d launches, want 1", w.remote.launches)
	}
	got := w.remote.received["campaign-1"]
	slices.Sort(got)
	if !slices.Equal(got, []string{"ana@example.com", "bia@example.com"}) {
		t.Fatalf("received by %v", got)
	}
	sent := w.remote.campaigns["campaign-1"]
	if !strings.Contains(sent.HTML, "{{leave}}") || sent.From != "News <news@example.com>" {
		t.Fatalf("sent = %+v", sent)
	}
	w.remote.status["campaign-1"] = newsletter.CampaignSent
	w.run()
	c, err := w.news.FindCampaign(ctx, team, c.ID)
	w.must(err)
	if c.Status != newsletter.CampaignSent || c.Delivered != 2 || c.SentAt == nil {
		t.Fatalf("campaign = %s, %d delivered", c.Status, c.Delivered)
	}
}

func TestWhoLeftOneListReceivesNothingFromAnother(t *testing.T) {
	w := install(t)
	w.signUp("bia@example.com")
	first := w.list()
	w.queued(first.ID)
	w.run()
	w.run()
	owners, err := w.news.CreateList(ctx, team, "Owners", "")
	w.must(err)
	_, err = w.news.ImportContacts(ctx, team, newsletter.Import{ListID: owners.ID, Text: "bia@example.com\nana@example.com", Origin: newsletter.OriginCustomer, Note: "Pro plan"})
	w.must(err)

	w.clock.advance(time.Minute)
	w.remote.leave("book-1", "bia@example.com", newsletter.ReasonAsked)
	w.queued(owners.ID)
	w.run()
	w.run()
	w.run()
	if got := w.remote.received["campaign-2"]; !slices.Equal(got, []string{"ana@example.com"}) {
		t.Fatalf("received by %v, want only ana", got)
	}
}

func TestSomebodyWhoComesBackReceivesAgainAndAComplaintNever(t *testing.T) {
	w := install(t)
	w.signUp("bia@example.com")
	w.signUp("caio@example.com")
	list := w.list().ID
	w.queued(list)
	w.run()
	w.run()
	w.clock.advance(time.Minute)
	w.remote.leave("book-1", "bia@example.com", newsletter.ReasonAsked)
	w.remote.leave("book-1", "caio@example.com", newsletter.ReasonComplained)
	w.clock.advance(2 * time.Hour)
	w.run()
	if got := w.list(); got.Left != 2 {
		t.Fatalf("%d left, want 2", got.Left)
	}
	w.signUp("bia@example.com")
	codes := len(w.mail.codes)
	w.must(w.news.Subscribe(ctx, form("caio@example.com")))
	if len(w.mail.codes) != codes {
		t.Fatal("a person who complained was written to")
	}
	w.queued(list)
	w.run()
	w.run()
	if got := w.remote.received["campaign-2"]; !slices.Equal(got, []string{"bia@example.com"}) {
		t.Fatalf("received by %v, want only bia", got)
	}
}

func TestNothingLeavesWhenWhoLeftCannotBeRead(t *testing.T) {
	w := install(t)
	w.signUp("bia@example.com")
	c := w.queued(w.list().ID)
	w.run()
	w.remote.fail = errors.New("503")
	if err := w.news.Run(ctx, security.SystemGrant(newsletter.ActionRun, realm)); err == nil {
		t.Fatal("the failure was not reported")
	}
	c, err := w.news.FindCampaign(ctx, team, c.ID)
	w.must(err)
	if w.remote.launches != 0 || c.Status != newsletter.CampaignQueued || c.LastError == "" {
		t.Fatalf("launches %d, status %s, error %q", w.remote.launches, c.Status, c.LastError)
	}
	w.remote.fail = nil
	w.run()
	if w.remote.launches != 1 {
		t.Fatal("the campaign did not go on")
	}
}

func TestATemplateWithNoLinkToLeaveIsRefused(t *testing.T) {
	w := install(t)
	w.renders = func(newsletter.Content) (string, error) { return "<p>hello</p>", nil }
	w.signUp("bia@example.com")
	c := w.queued(w.list().ID)
	w.run()
	if err := w.news.Run(ctx, security.SystemGrant(newsletter.ActionRun, realm)); err == nil {
		t.Fatal("a message nobody can leave was accepted")
	}
	c, err := w.news.FindCampaign(ctx, team, c.ID)
	w.must(err)
	if w.remote.launches != 0 || c.LastError == "" {
		t.Fatal("the message left")
	}
}

func TestACampaignWaitsForItsTimeAndCanBeCancelled(t *testing.T) {
	w := install(t)
	w.signUp("bia@example.com")
	list := w.list().ID
	c, err := w.news.SaveDraft(ctx, team, "", draft(list))
	w.must(err)
	past := w.clock.Now().Add(-time.Minute)
	_, err = w.news.Send(ctx, team, c.ID, &past)
	refusedOn(t, err, "scheduled_at")
	at := w.clock.Now().Add(time.Hour)
	_, err = w.news.Send(ctx, team, c.ID, &at)
	w.must(err)
	w.run()
	w.run()
	if w.remote.launches != 0 {
		t.Fatal("left before its time")
	}
	if _, err := w.news.SaveDraft(ctx, team, c.ID, draft(list)); !errors.Is(err, newsletter.ErrState) {
		t.Fatalf("a queued campaign was changed: %v", err)
	}
	w.must(w.news.Cancel(ctx, team, c.ID))
	w.clock.advance(2 * time.Hour)
	w.run()
	w.run()
	if w.remote.launches != 0 {
		t.Fatal("a cancelled campaign left")
	}
	w.must(w.news.DeleteDraft(ctx, team, c.ID))
}

func TestACampaignIsPausedAndResumed(t *testing.T) {
	w := install(t)
	w.signUp("bia@example.com")
	c := w.queued(w.list().ID)
	if err := w.news.Pause(ctx, team, c.ID); !errors.Is(err, newsletter.ErrState) {
		t.Fatalf("a campaign that had not left was paused: %v", err)
	}
	w.run()
	w.run()
	w.must(w.news.Pause(ctx, team, c.ID))
	w.must(w.news.Resume(ctx, team, c.ID))
	if err := w.news.Cancel(ctx, team, c.ID); !errors.Is(err, newsletter.ErrState) {
		t.Fatalf("a campaign that left was cancelled: %v", err)
	}
}

func TestADraftIsChecked(t *testing.T) {
	w := install(t)
	list, err := w.news.CreateList(ctx, team, "Owners", "")
	w.must(err)
	_, err = w.news.SaveDraft(ctx, team, "", newsletter.Draft{ListID: list.ID, ButtonLabel: "Open", ImageURL: "javascript:alert(1)"})
	for _, field := range []string{"subject", "heading", "body", "button_url", "image"} {
		refusedOn(t, err, field)
	}
	in := draft(list.ID)
	in.ButtonURL = "http://example.com"
	_, err = w.news.SaveDraft(ctx, team, "", in)
	refusedOn(t, err, "button_url")
	c, err := w.news.SaveDraft(ctx, team, "", draft(list.ID))
	w.must(err)
	_, err = w.news.Send(ctx, team, c.ID, nil)
	refusedOn(t, err, "list")
	html, err := w.news.Preview(ctx, team, c.ID)
	w.must(err)
	if !strings.Contains(html, "We are live") {
		t.Fatalf("preview = %q", html)
	}
	w.must(w.news.SendTest(ctx, team, c.ID, "ana@example.com"))
	if !slices.Equal(w.mail.tests, []string{"ana@example.com"}) {
		t.Fatalf("tests = %v", w.mail.tests)
	}
}

func TestErasingForgetsThePersonEverywhere(t *testing.T) {
	w := install(t)
	w.signUp("bia@example.com")
	w.queued(w.list().ID)
	w.run()
	w.run()
	g := security.SystemGrant(newsletter.ActionRun, realm)
	w.remote.fail = errors.New("503")
	w.must(w.news.EraseEmail(ctx, g, "BIA@example.com"))
	if err := w.news.Run(ctx, g); err == nil || w.list().Confirmed != 0 || w.list().Left != 1 {
		t.Fatal("the row went while the copy stayed, or the person still receives")
	}
	w.remote.fail = nil
	w.run()
	if got := w.list(); got.Confirmed+got.Left+got.Pending != 0 || len(w.remote.lists["book-1"]) != 0 {
		t.Fatal("something of the person was kept")
	}
}

func TestOnlyWhoTheApplicationAllowsGetsIn(t *testing.T) {
	w := install(t)
	for name, who := range map[string]security.Subject{
		"nobody": {}, "a customer": {ID: "bob", Tenant: realm}, "another tenant": {ID: team.ID, Tenant: "other"},
	} {
		if _, err := w.news.Lists(ctx, who); !errors.Is(err, security.ErrForbidden) {
			t.Errorf("%s read the lists: %v", name, err)
		}
		if _, err := w.news.CreateList(ctx, who, "x", ""); !errors.Is(err, security.ErrForbidden) {
			t.Errorf("%s made a list: %v", name, err)
		}
		if _, err := w.news.Send(ctx, who, "x", nil); !errors.Is(err, security.ErrForbidden) {
			t.Errorf("%s sent a campaign: %v", name, err)
		}
	}
	if err := w.news.Run(ctx, security.SystemGrant(newsletter.ActionRead, realm)); err == nil {
		t.Error("the scheduled work ran under another action")
	}
}
