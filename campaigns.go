package newsletter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/arandu-io/framework/data"
	"github.com/arandu-io/framework/security"
	"github.com/arandu-io/framework/validation"
	hdatabase "github.com/arandu-io/hesape/database"
)

// Draft is a campaign as the team writes it.
type Draft struct {
	ListID, Subject, Preheader, Heading, Body string
	ImageURL, ImageAlt                        string
	ButtonLabel, ButtonURL                    string
}

func (s *Service) validateDraft(d *Draft) error {
	d.Subject, d.Preheader, d.Heading = oneLine(d.Subject), oneLine(d.Preheader), oneLine(d.Heading)
	d.ImageAlt, d.ButtonLabel = oneLine(d.ImageAlt), oneLine(d.ButtonLabel)
	d.Body = strings.TrimSpace(strings.ReplaceAll(d.Body, "\r\n", "\n"))
	d.ImageURL, d.ButtonURL = strings.TrimSpace(d.ImageURL), strings.TrimSpace(d.ButtonURL)
	e := validation.Errors{}
	s.text(e, "list", d.ListID, maxIdentifierLen, true)
	s.text(e, "subject", d.Subject, maxSubjectLen, true)
	s.text(e, "preheader", d.Preheader, maxPreheaderLen, false)
	s.text(e, "heading", d.Heading, maxHeadingLen, true)
	s.text(e, "body", d.Body, maxBodyLen, true)
	s.text(e, "image_alt", d.ImageAlt, maxAltLen, false)
	s.text(e, "button_label", d.ButtonLabel, maxLabelLen, false)
	if d.ImageURL != "" && !validURL(d.ImageURL) {
		e.Add("image", s.cfg.message("url"))
	}
	switch {
	case (d.ButtonLabel == "") != (d.ButtonURL == ""):
		e.Add("button_url", s.cfg.message("button"))
	case d.ButtonURL != "" && !validURL(d.ButtonURL):
		e.Add("button_url", s.cfg.message("url"))
	}
	if e.Any() {
		return e
	}
	return nil
}

// Campaigns answers the latest campaigns, newest first, 200 at most.
func (s *Service) Campaigns(ctx context.Context, actor security.Subject) ([]*Campaign, error) {
	g, err := security.Authorize(ctx, s.policy, actor, ActionRead, s.resource())
	if err != nil {
		return nil, err
	}
	return Campaigns(s.db).OrderByDesc("created_at").OrderByDesc("id").Limit(200).Get(ctx, g)
}

// FindCampaign answers one campaign.
func (s *Service) FindCampaign(ctx context.Context, actor security.Subject, id string) (*Campaign, error) {
	g, err := security.Authorize(ctx, s.policy, actor, ActionRead, s.resource())
	if err != nil {
		return nil, err
	}
	return s.campaign(ctx, g, id)
}

func (s *Service) campaign(ctx context.Context, g security.Grant, id string) (*Campaign, error) {
	row, err := Campaigns(s.db).WhereKey(id).First(ctx, g)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	return row, nil
}

// SaveDraft writes a new campaign when id is empty, and changes one that has
// not been queued otherwise.
func (s *Service) SaveDraft(ctx context.Context, actor security.Subject, id string, in Draft) (*Campaign, error) {
	if err := s.validateDraft(&in); err != nil {
		return nil, err
	}
	g, err := security.Authorize(ctx, s.policy, actor, ActionWrite, s.resource())
	if err != nil {
		return nil, err
	}
	if _, err := s.list(ctx, g, in.ListID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, s.refuse("list", "required")
		}
		return nil, err
	}
	event, text := "newsletter.campaign_changed", "Campaign changed"
	var row *Campaign
	if id == "" {
		event, text = "newsletter.campaign_created", "Campaign created"
		if row, err = Campaigns(s.db).New(); err != nil {
			return nil, err
		}
		if row.ID, err = data.NewID(); err != nil {
			return nil, err
		}
		row.TenantID, row.CreatedBy, row.Status, row.CreatedAt = data.Tenant(g), actor.ID, CampaignDraft, s.now()
	} else {
		if row, err = s.campaign(ctx, g, id); err != nil {
			return nil, err
		}
		if !row.CanEdit() {
			return nil, ErrState
		}
	}
	row.ListID, row.Subject, row.Preheader, row.Heading, row.Body = in.ListID, in.Subject, in.Preheader, in.Heading, in.Body
	row.ImageURL, row.ImageAlt, row.ButtonLabel, row.ButtonURL = in.ImageURL, in.ImageAlt, in.ButtonLabel, in.ButtonURL
	row.UpdatedAt = s.now()
	err = hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		if _, err := row.Save(ctx, g); err != nil {
			return err
		}
		return s.record(ctx, g, event, "newsletter_campaign", row.ID, text, map[string]any{"subject": row.Subject})
	})
	return row, err
}

// DeleteDraft removes a campaign that has not been queued.
func (s *Service) DeleteDraft(ctx context.Context, actor security.Subject, id string) error {
	g, err := security.Authorize(ctx, s.policy, actor, ActionWrite, s.resource())
	if err != nil {
		return err
	}
	return hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		n, err := Campaigns(s.db).WhereKey(id).Where("status", "=", string(CampaignDraft)).Delete(ctx, g)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrState
		}
		return s.record(ctx, g, "newsletter.campaign_deleted", "newsletter_campaign", id, "Campaign deleted", nil)
	})
}

// Preview is the HTML of a campaign as it reaches an inbox, with a link to
// leave that goes nowhere.
func (s *Service) Preview(ctx context.Context, actor security.Subject, id string) (string, error) {
	row, err := s.FindCampaign(ctx, actor, id)
	if err != nil {
		return "", err
	}
	content := row.Content()
	content.UnsubscribeURL = "#"
	return s.cfg.Render(content)
}

// SendTest sends a campaign to one address of the team.
func (s *Service) SendTest(ctx context.Context, actor security.Subject, id, to string) error {
	to = NormalizeEmail(to)
	if !validEmail(to) {
		return s.refuse("email", "email")
	}
	g, err := security.Authorize(ctx, s.policy, actor, ActionWrite, s.resource())
	if err != nil {
		return err
	}
	row, err := s.campaign(ctx, g, id)
	if err != nil {
		return err
	}
	content := row.Content()
	content.UnsubscribeURL = "#"
	return s.cfg.Mailer.SendTest(ctx, to, content)
}

// Send puts a campaign in line: it leaves on the next run, or on the first one
// after at.
func (s *Service) Send(ctx context.Context, actor security.Subject, id string, at *time.Time) (*Campaign, error) {
	g, err := security.Authorize(ctx, s.policy, actor, ActionSend, s.resource())
	if err != nil {
		return nil, err
	}
	if s.cfg.Deliverer == nil {
		return nil, ErrNoDeliverer
	}
	if at != nil && !at.After(s.now()) {
		return nil, s.refuse("scheduled_at", "past")
	}
	var row *Campaign
	err = hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		if row, err = s.campaign(ctx, g, id); err != nil {
			return err
		}
		people, err := Subscribers(s.db).Where("list_id", "=", row.ListID).Where("status", "=", string(StatusConfirmed)).Count(ctx, g)
		if err != nil {
			return err
		}
		if people == 0 {
			return s.refuse("list", "empty_list")
		}
		if err := row.Queue(at, s.now()); err != nil {
			return err
		}
		row.Total = int(people)
		if _, err := row.Save(ctx, g); err != nil {
			return err
		}
		return s.record(ctx, g, "newsletter.campaign_queued", "newsletter_campaign", row.ID, "Campaign queued", map[string]any{"subject": row.Subject, "people": people})
	})
	return row, err
}

// Cancel takes a campaign out of the line, while nothing of it has left.
func (s *Service) Cancel(ctx context.Context, actor security.Subject, id string) error {
	g, err := security.Authorize(ctx, s.policy, actor, ActionSend, s.resource())
	if err != nil {
		return err
	}
	row, err := s.campaign(ctx, g, id)
	if err != nil {
		return err
	}
	if err := row.Cancel(s.now()); err != nil {
		return err
	}
	// The condition is in the statement: a run that handed the campaign to the
	// delivery service a moment ago wins.
	moved, err := s.move(ctx, g, id, CampaignQueued, "", map[string]any{"status": string(CampaignDraft), "scheduled_at": nil, "last_error": ""})
	if err != nil {
		return err
	}
	if !moved {
		return ErrState
	}
	return s.record(ctx, g, "newsletter.campaign_cancelled", "newsletter_campaign", id, "Campaign taken out of the line", nil)
}

// Pause stops a campaign that is leaving, between batches.
func (s *Service) Pause(ctx context.Context, actor security.Subject, id string) error {
	return s.steer(ctx, actor, id, CampaignSending, CampaignPaused, "newsletter.campaign_paused", "Campaign paused", Deliverer.Pause)
}

// Resume lets a paused campaign go on.
func (s *Service) Resume(ctx context.Context, actor security.Subject, id string) error {
	return s.steer(ctx, actor, id, CampaignPaused, CampaignSending, "newsletter.campaign_resumed", "Campaign resumed", Deliverer.Resume)
}

func (s *Service) steer(ctx context.Context, actor security.Subject, id string, from, to CampaignStatus, event, text string, act func(Deliverer, context.Context, string) error) error {
	g, err := security.Authorize(ctx, s.policy, actor, ActionSend, s.resource())
	if err != nil {
		return err
	}
	if s.cfg.Deliverer == nil {
		return ErrNoDeliverer
	}
	row, err := s.campaign(ctx, g, id)
	if err != nil {
		return err
	}
	if row.Status != from {
		return ErrState
	}
	if err := act(s.cfg.Deliverer, ctx, row.RemoteID); err != nil {
		return fmt.Errorf("newsletter: the delivery service: %w", err)
	}
	if _, err := s.move(ctx, g, id, from, row.RemoteID, map[string]any{"status": string(to)}); err != nil {
		return err
	}
	return s.record(ctx, g, event, "newsletter_campaign", id, text, nil)
}

// move changes a campaign only while it is in the state the caller read, and
// reports whether it did.
func (s *Service) move(ctx context.Context, g security.Grant, id string, from CampaignStatus, remoteID string, values map[string]any) (bool, error) {
	values["updated_at"] = s.now()
	n, err := Campaigns(s.db).WhereKey(id).Where("status", "=", string(from)).Where("remote_id", "=", remoteID).Update(ctx, g, values)
	return n > 0, err
}
