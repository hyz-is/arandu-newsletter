// Package meeng delivers the campaigns of arandu-newsletter through Meeng.dev.
//
// Meeng.dev sends to each person in batches, writes their own link to leave and
// the headers a mail client reads, refuses the addresses that bounced or
// complained, and counts the results. This package only translates between the
// two; it decides nothing.
package meeng

import (
	"context"
	"errors"
	"time"

	sdk "github.com/meeng-dev/sdk/go"

	newsletter "github.com/hyz-is/arandu-newsletter"
)

// unsubscribeMarker is what Meeng.dev replaces with each person's own link.
const unsubscribeMarker = "{{meeng_unsubscribe_url}}"

const (
	pageSize = 1000
	bulkSize = 1000
	maxPages = 1000
)

// The states of a campaign at Meeng.dev.
const (
	statusDraft  = "DRAFT"
	statusPaused = "PAUSED"
	statusSent   = "SENT"
)

// Deliverer is Meeng.dev as arandu-newsletter's delivery service.
type Deliverer struct{ client *sdk.Client }

var _ newsletter.Deliverer = (*Deliverer)(nil)

// New delivers with the organization the key belongs to. The key comes from the
// environment and is never logged.
func New(key string, options ...sdk.Option) (*Deliverer, error) {
	if key == "" {
		return nil, errors.New("newsletter/meeng: a key is required")
	}
	return &Deliverer{client: sdk.New(key, options...)}, nil
}

// UnsubscribeURL is the marker a message carries.
func (*Deliverer) UnsubscribeURL() string { return unsubscribeMarker }

// CreateList makes a contact book. Its own double opt-in stays off: the package
// newsletter confirms each address before it is added.
func (d *Deliverer) CreateList(ctx context.Context, name string) (string, error) {
	off := false
	book, err := d.client.ContactBooks.Create(ctx, sdk.ContactBooksCreateParams{Name: name, DoubleOptInEnabled: &off})
	if err != nil {
		return "", err
	}
	return book.ID, nil
}

// Contacts reads a contact book to its end.
func (d *Deliverer) Contacts(ctx context.Context, listID string) ([]newsletter.RemoteContact, error) {
	var out []newsletter.RemoteContact
	for page := 1; page <= maxPages; page++ {
		rows, err := d.client.Contacts.List(ctx, listID, &sdk.ContactsListQuery{Page: page, Limit: pageSize})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			contact := newsletter.RemoteContact{ID: row.ID, Email: row.Email, Subscribed: row.Subscribed, Reason: reason(row.UnsubscribeReason)}
			if contact.UpdatedAt, err = time.Parse(time.RFC3339, row.UpdatedAt); err != nil {
				return nil, err
			}
			out = append(out, contact)
		}
		if len(rows) < pageSize {
			return out, nil
		}
	}
	return nil, errors.New("newsletter/meeng: the list is longer than this package reads")
}

func reason(raw *string) newsletter.Reason {
	if raw == nil {
		return ""
	}
	switch *raw {
	case "BOUNCED":
		return newsletter.ReasonBounced
	case "COMPLAINED":
		return newsletter.ReasonComplained
	}
	return newsletter.ReasonAsked
}

// Add puts contacts in the book, a thousand at a time. Meeng.dev does the work
// after it answers.
func (d *Deliverer) Add(ctx context.Context, listID string, contacts []newsletter.RemoteContact) error {
	for len(contacts) > 0 {
		n := min(bulkSize, len(contacts))
		batch := make([]sdk.ContactsBulkCreateParams, 0, n)
		for _, c := range contacts[:n] {
			item := sdk.ContactsBulkCreateParams{Email: c.Email}
			if c.Name != "" {
				item.FirstName = &c.Name
			}
			batch = append(batch, item)
		}
		if _, err := d.client.Contacts.BulkCreate(ctx, listID, batch); err != nil {
			return err
		}
		contacts = contacts[n:]
	}
	return nil
}

// SetSubscribed changes one contact.
func (d *Deliverer) SetSubscribed(ctx context.Context, listID, contactID string, subscribed bool) error {
	_, err := d.client.Contacts.Update(ctx, listID, contactID, sdk.ContactsUpdateParams{Subscribed: &subscribed})
	return err
}

// Forget erases an address from the book. One that is not there is not an
// error.
func (d *Deliverer) Forget(ctx context.Context, listID, email string) error {
	rows, err := d.client.Contacts.List(ctx, listID, &sdk.ContactsListQuery{Emails: email})
	if err != nil {
		return err
	}
	for _, row := range rows {
		if newsletter.NormalizeEmail(row.Email) != email {
			continue
		}
		if _, err := d.client.Contacts.Delete(ctx, listID, row.ID); err != nil {
			return err
		}
	}
	return nil
}

// CreateCampaign makes a draft.
func (d *Deliverer) CreateCampaign(ctx context.Context, c newsletter.RemoteCampaign) (string, error) {
	params := sdk.CampaignsCreateParams{Name: c.Name, From: c.From, Subject: c.Subject, ContactBookID: c.ListID, HTML: &c.HTML}
	if c.ReplyTo != "" {
		params.ReplyTo = []string{c.ReplyTo}
	}
	made, err := d.client.Campaigns.Create(ctx, params)
	if err != nil {
		return "", err
	}
	return made.ID, nil
}

// Launch schedules a draft for now. A campaign that is no longer a draft was
// launched before, and scheduling it again would send it again.
func (d *Deliverer) Launch(ctx context.Context, id string) error {
	campaign, err := d.client.Campaigns.Get(ctx, id)
	if err != nil {
		return err
	}
	if campaign.Status != statusDraft {
		return nil
	}
	_, err = d.client.Campaigns.Schedule(ctx, id, sdk.CampaignsScheduleParams{})
	return err
}

// Pause stops a campaign between batches.
func (d *Deliverer) Pause(ctx context.Context, id string) error {
	_, err := d.client.Campaigns.Pause(ctx, id)
	return err
}

// Resume lets it go on.
func (d *Deliverer) Resume(ctx context.Context, id string) error {
	_, err := d.client.Campaigns.Resume(ctx, id)
	return err
}

// Numbers reads the campaign.
func (d *Deliverer) Numbers(ctx context.Context, id string) (newsletter.Numbers, error) {
	c, err := d.client.Campaigns.Get(ctx, id)
	if err != nil {
		return newsletter.Numbers{}, err
	}
	n := newsletter.Numbers{
		Status: newsletter.CampaignSending, Total: int(c.Total), Delivered: int(c.Delivered), Opened: int(c.Opened), Clicked: int(c.Clicked),
		Bounced: int(c.Bounced), Complained: int(c.Complained), Unsubscribed: int(c.Unsubscribed),
	}
	switch c.Status {
	case statusPaused:
		n.Status = newsletter.CampaignPaused
	case statusSent:
		n.Status = newsletter.CampaignSent
	}
	return n, nil
}
