package unit_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sdk "github.com/meeng-dev/sdk/go"

	newsletter "github.com/hyz-is/arandu-newsletter"
	"github.com/hyz-is/arandu-newsletter/meeng"
)

// api is Meeng.dev as these tests need it: it answers what each path is told to
// and keeps what it was asked.
type api struct {
	answers map[string]string
	asked   []string
	bodies  []string
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api")
	if r.URL.RawQuery != "" {
		key += "?" + r.URL.RawQuery
	}
	var body json.RawMessage
	_ = json.NewDecoder(r.Body).Decode(&body)
	a.asked, a.bodies = append(a.asked, key), append(a.bodies, string(body))
	answer, ok := a.answers[key]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, answer)
}

func deliverer(t *testing.T, answers map[string]string) (*meeng.Deliverer, *api) {
	t.Helper()
	fake := &api{answers: answers}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	d, err := meeng.New("test-key", sdk.WithBaseURL(server.URL), sdk.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return d, fake
}

func TestMeengNeedsAKey(t *testing.T) {
	if _, err := meeng.New(""); err == nil {
		t.Fatal("an empty key was accepted")
	}
}

func TestMeengSaysWhoLeftAndWhy(t *testing.T) {
	contact := func(id, email, reason string, on bool) string {
		return fmt.Sprintf(`{"id":%q,"email":%q,"subscribed":%t,"unsubscribeReason":%s,"properties":{},"updatedAt":"2026-12-30T10:00:00.123Z"}`, id, email, on, reason)
	}
	d, _ := deliverer(t, map[string]string{"GET /v1/contactBooks/book/contacts?limit=1000&page=1": "[" + strings.Join([]string{
		contact("1", "ana@example.com", "null", true), contact("2", "bia@example.com", `"UNSUBSCRIBED"`, false),
		contact("3", "caio@example.com", `"BOUNCED"`, false), contact("4", "davi@example.com", `"COMPLAINED"`, false),
	}, ",") + "]"})
	got, err := d.Contacts(context.Background(), "book")
	if err != nil {
		t.Fatal(err)
	}
	var reasons []newsletter.Reason
	for _, c := range got {
		reasons = append(reasons, c.Reason)
	}
	want := []newsletter.Reason{"", newsletter.ReasonAsked, newsletter.ReasonBounced, newsletter.ReasonComplained}
	if !slices.Equal(reasons, want) || !got[0].Subscribed || got[1].Subscribed || got[0].UpdatedAt.Year() != 2026 {
		t.Fatalf("contacts = %+v", got)
	}
}

func TestMeengLaunchesADraftOnce(t *testing.T) {
	for status, launched := range map[string]bool{"DRAFT": true, "SCHEDULED": false, "RUNNING": false, "SENT": false} {
		d, fake := deliverer(t, map[string]string{
			"GET /v1/campaigns/c":           `{"id":"c","status":"` + status + `"}`,
			"POST /v1/campaigns/c/schedule": `{"success":true}`,
		})
		if err := d.Launch(context.Background(), "c"); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(fake.asked, "POST /v1/campaigns/c/schedule"); got != launched {
			t.Errorf("%s: launched = %t, want %t", status, got, launched)
		}
	}
}

func TestMeengMakesACampaignThatDoesNotLeave(t *testing.T) {
	d, fake := deliverer(t, map[string]string{"POST /v1/campaigns": `{"id":"c","status":"DRAFT"}`})
	id, err := d.CreateCampaign(context.Background(), newsletter.RemoteCampaign{ListID: "book", Name: "n", From: "News <n@example.com>", Subject: "s", HTML: d.UnsubscribeURL()})
	if err != nil || id != "c" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
	if body := fake.bodies[0]; strings.Contains(body, "sendNow") || !strings.Contains(body, "{{meeng_unsubscribe_url}}") {
		t.Fatalf("body = %s", body)
	}
}

func TestMeengAddsAThousandAtATime(t *testing.T) {
	d, fake := deliverer(t, map[string]string{"POST /v1/contactBooks/book/contacts/bulk": `{"message":"","count":1}`})
	contacts := make([]newsletter.RemoteContact, 2001)
	for i := range contacts {
		contacts[i].Email = fmt.Sprintf("p%d@example.com", i)
	}
	if err := d.Add(context.Background(), "book", contacts); err != nil {
		t.Fatal(err)
	}
	if len(fake.asked) != 3 {
		t.Fatalf("%d requests, want 3", len(fake.asked))
	}
}
