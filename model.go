package newsletter

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/arandu-io/hesape/database/model"
)

// The table names, declared once: the migrations and the models read them from
// here, so a rename is one edit.
const (
	listsTable       = "newsletter_lists"
	subscribersTable = "newsletter_subscribers"
	campaignsTable   = "newsletter_campaigns"
)

// Column widths, declared once for the migrations and the validation, so a
// value the form accepts is a value the column holds.
const (
	maxIdentifierLen  = 64
	maxListNameLen    = 80
	maxDescriptionLen = 300
	maxEmailLen       = 254
	maxNameLen        = 120
	maxNoteLen        = 300
	maxSubjectLen     = 120
	maxPreheaderLen   = 160
	maxHeadingLen     = 120
	maxBodyLen        = 8000
	maxLabelLen       = 40
	maxURLLen         = 500
	maxAltLen         = 200
	maxErrorLen       = 500
)

// Status is where a subscriber stands.
type Status string

// The statuses of a subscriber. Only a confirmed one is ever written to.
const (
	// StatusPending is an address typed on a sign-up form whose code nobody has
	// typed back yet.
	StatusPending Status = "pending"
	// StatusConfirmed is a person who asked for the messages, or a customer the
	// team recorded with the origin of the contact.
	StatusConfirmed Status = "confirmed"
	// StatusLeft is a person who does not want the messages, or an address the
	// delivery service refuses. The row stays so nobody puts it back.
	StatusLeft Status = "left"
)

// Statuses are every status, in the order a screen lists them.
var Statuses = []Status{StatusConfirmed, StatusPending, StatusLeft}

// Origin is how an address came to a list.
type Origin string

// The origins of a subscriber. There is none for a list that was bought,
// rented or collected from the internet, because such a contact cannot be
// recorded here.
const (
	// OriginForm is a person who typed the address on the application's form.
	OriginForm Origin = "form"
	// OriginCustomer is a customer who expects news of what they already use.
	OriginCustomer Origin = "customer"
	// OriginAsked is a person who asked the team for the news elsewhere: at an
	// event, by phone, in a conversation.
	OriginAsked Origin = "asked"
)

// TeamOrigins are the origins the team may record.
var TeamOrigins = []Origin{OriginAsked, OriginCustomer}

// Declarable reports whether the team may record a contact with this origin.
func (o Origin) Declarable() bool { return o == OriginCustomer || o == OriginAsked }

// Reason is why a subscriber left.
type Reason string

// The reasons a subscriber left.
const (
	// ReasonAsked is the person's own choice, or the team's at their request.
	ReasonAsked Reason = "asked"
	// ReasonBounced is an address that does not receive.
	ReasonBounced Reason = "bounced"
	// ReasonComplained is a person who marked a message as spam.
	ReasonComplained Reason = "complained"
	// ReasonErased is a person whose data is being erased: the row waits only
	// for the delivery service to forget the address.
	ReasonErased Reason = "erased"
)

// CampaignStatus is where a campaign stands.
type CampaignStatus string

// The statuses of a campaign.
const (
	// CampaignDraft is still being written.
	CampaignDraft CampaignStatus = "draft"
	// CampaignQueued waits for its time and for the list to be level with the
	// delivery service.
	CampaignQueued CampaignStatus = "queued"
	// CampaignSending is leaving, in batches.
	CampaignSending CampaignStatus = "sending"
	// CampaignPaused was stopped by the team between batches.
	CampaignPaused CampaignStatus = "paused"
	// CampaignSent has left to everyone.
	CampaignSent CampaignStatus = "sent"
)

// List is a list of people who receive the same messages.
type List struct {
	model.Model

	ID          string `db:"id"`
	TenantID    string `db:"tenant_id"`
	Name        string `db:"name"`
	Description string `db:"description"`
	// RemoteID is the list on the delivery service, empty until the first
	// campaign needs it.
	RemoteID string `db:"remote_id"`
	// SyncedAt is when the list was last compared with the delivery service;
	// nil asks for a comparison on the next run.
	SyncedAt  *time.Time `db:"synced_at"`
	CreatedAt time.Time  `db:"created_at"`
	UpdatedAt time.Time  `db:"updated_at"`
}

// Subscriber is one address on one list, with the record of how it got there.
type Subscriber struct {
	model.Model

	ID       string `db:"id"`
	TenantID string `db:"tenant_id"`
	ListID   string `db:"list_id"`
	// Email is normalized: trimmed and lower case.
	Email  string `db:"email"`
	Name   string `db:"name"`
	Status Status `db:"status"`
	Origin Origin `db:"origin"`
	// OriginNote says where and when, in the team's words.
	OriginNote string `db:"origin_note"`
	// ConsentText is the sentence the person read when they typed the address.
	ConsentText string `db:"consent_text"`
	// ConfirmedAt is when the person proved the address was theirs, or the team
	// recorded the contact.
	ConfirmedAt *time.Time `db:"confirmed_at"`
	LeftAt      *time.Time `db:"left_at"`
	LeftReason  Reason     `db:"left_reason"`
	// CodeHash is the keyed hash of the code in the person's inbox. The code
	// itself is never stored.
	CodeHash      string     `db:"code_hash"`
	CodeSentAt    *time.Time `db:"code_sent_at"`
	CodeExpiresAt *time.Time `db:"code_expires_at"`
	CodeAttempts  int        `db:"code_attempts"`
	CreatedAt     time.Time  `db:"created_at"`
	UpdatedAt     time.Time  `db:"updated_at"`
}

// Campaign is one message to one list.
type Campaign struct {
	model.Model

	ID          string         `db:"id"`
	TenantID    string         `db:"tenant_id"`
	ListID      string         `db:"list_id"`
	Subject     string         `db:"subject"`
	Preheader   string         `db:"preheader"`
	Heading     string         `db:"heading"`
	Body        string         `db:"body"`
	ImageURL    string         `db:"image_url"`
	ImageAlt    string         `db:"image_alt"`
	ButtonLabel string         `db:"button_label"`
	ButtonURL   string         `db:"button_url"`
	Status      CampaignStatus `db:"status"`
	// RemoteID is the campaign on the delivery service. It is stored before the
	// campaign is launched, so a run that is repeated never sends twice.
	RemoteID    string     `db:"remote_id"`
	ScheduledAt *time.Time `db:"scheduled_at"`
	SentAt      *time.Time `db:"sent_at"`
	// NumbersAt is when the numbers below were last read.
	NumbersAt    *time.Time `db:"numbers_at"`
	Total        int        `db:"total"`
	Delivered    int        `db:"delivered"`
	Opened       int        `db:"opened"`
	Clicked      int        `db:"clicked"`
	Bounced      int        `db:"bounced"`
	Complained   int        `db:"complained"`
	Unsubscribed int        `db:"unsubscribed"`
	// LastError is why the last run could not go on, for the team to read.
	LastError string    `db:"last_error"`
	CreatedBy string    `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

var listTable = model.NewTable(model.TableSpec{
	Name: listsTable, New: func() model.Entity { return new(List) }, ManualKey: true,
})

var subscriberTable = model.NewTable(model.TableSpec{
	Name: subscribersTable, New: func() model.Entity { return new(Subscriber) }, ManualKey: true,
})

var campaignTable = model.NewTable(model.TableSpec{
	Name: campaignsTable, New: func() model.Entity { return new(Campaign) }, ManualKey: true,
})

// arandu:begin custom

// NormalizeEmail is the one spelling an address is stored and compared in.
func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// ErrState is returned when a campaign is not in a state that allows the act.
var ErrState = errors.New("newsletter: the campaign is not in a state that allows this")

// Confirm makes the subscriber one who receives. It is also the way back of
// somebody who left and asked again.
func (s *Subscriber) Confirm(now time.Time) {
	now = now.UTC()
	s.Status, s.ConfirmedAt = StatusConfirmed, &now
	s.LeftAt, s.LeftReason = nil, ""
	s.clearCode()
	s.UpdatedAt = now
}

// Leave takes the subscriber out. The first reason stays.
func (s *Subscriber) Leave(reason Reason, now time.Time) bool {
	if s.Status == StatusLeft {
		return false
	}
	now = now.UTC()
	s.Status, s.LeftAt, s.LeftReason, s.UpdatedAt = StatusLeft, &now, reason, now
	s.clearCode()
	return true
}

// MayAskAgain reports whether a new code may be sent: an address the delivery
// service refuses, or whose owner called a message spam, is never written to
// again.
func (s Subscriber) MayAskAgain() bool {
	return s.LeftReason != ReasonBounced && s.LeftReason != ReasonComplained
}

func (s *Subscriber) clearCode() {
	s.CodeHash, s.CodeExpiresAt, s.CodeAttempts = "", nil, 0
}

// CanEdit reports whether the campaign can still be changed.
func (c Campaign) CanEdit() bool { return c.Status == CampaignDraft }

// CanCancel reports whether the campaign can go back to being a draft: nothing
// of it was handed to the delivery service.
func (c Campaign) CanCancel() bool { return c.Status == CampaignQueued && c.RemoteID == "" }

// Queue puts the campaign in line to leave, now or at the time given.
func (c *Campaign) Queue(at *time.Time, now time.Time) error {
	if !c.CanEdit() {
		return ErrState
	}
	if at != nil {
		utc := at.UTC()
		at = &utc
	}
	c.Status, c.ScheduledAt, c.LastError, c.UpdatedAt = CampaignQueued, at, "", now.UTC()
	return nil
}

// Cancel takes the campaign out of the line.
func (c *Campaign) Cancel(now time.Time) error {
	if !c.CanCancel() {
		return ErrState
	}
	c.Status, c.ScheduledAt, c.LastError, c.UpdatedAt = CampaignDraft, nil, "", now.UTC()
	return nil
}

// Due reports whether a queued campaign's time has come.
func (c Campaign) Due(now time.Time) bool {
	return c.Status == CampaignQueued && (c.ScheduledAt == nil || !c.ScheduledAt.After(now))
}

// Content is what the campaign says, for the application to draw.
func (c Campaign) Content() Content {
	return Content{
		Subject: c.Subject, Preheader: c.Preheader, Heading: c.Heading, Paragraphs: Paragraphs(c.Body),
		ImageURL: c.ImageURL, ImageAlt: c.ImageAlt, ButtonLabel: c.ButtonLabel, ButtonURL: c.ButtonURL,
	}
}

// Paragraphs splits a text on its blank lines.
func Paragraphs(body string) []string {
	var out []string
	for _, block := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n") {
		if block = strings.TrimSpace(block); block != "" {
			out = append(out, block)
		}
	}
	return out
}

// arandu:end custom

// ErrNotFound is returned when no row matches, including when the row exists
// in another tenant. The two cases are deliberately indistinguishable.
//
// It wraps model.ErrModelNotFound, so the router answers it with 404 and a
// caller can still ask for it by name with errors.Is.
var ErrNotFound = fmt.Errorf("newsletter: record not found: %w", model.ErrModelNotFound)
