package newsletter

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/arandu-io/framework/security"
	hdatabase "github.com/arandu-io/hesape/database"
)

const (
	// syncEvery is how often a list with nothing to send is compared with the
	// delivery service, to learn who left there.
	syncEvery = time.Hour
	// numbersEvery and numbersFor are how often, and for how long, the numbers
	// of a sent campaign are read again.
	numbersEvery = time.Hour
	numbersFor   = 14 * 24 * time.Hour
)

// Run is the scheduled work, for the application to schedule every few minutes
// on one replica: it erases the sign-ups nobody confirmed and the contacts being
// erased, levels the lists with the delivery service, hands over the campaigns whose time came and reads
// the numbers.
//
// Each step can be repeated. A campaign is handed over only when the delivery
// service has everybody who should receive it and nobody who left, which can
// take more than one run on a long list.
func (s *Service) Run(ctx context.Context, g security.Grant) error {
	if err := g.Check(ActionRun); err != nil {
		return err
	}
	_, err := Subscribers(s.db).Where("status", "=", string(StatusPending)).
		Where("updated_at", "<", s.now().Add(-s.cfg.PendingTTL)).Delete(ctx, g)
	failed := []error{err}
	if s.cfg.Deliverer == nil {
		return err
	}
	failed = append(failed, s.forgetErased(ctx, g))
	queued, err := Campaigns(s.db).Where("status", "=", string(CampaignQueued)).OrderBy("created_at").Get(ctx, g)
	if err != nil {
		return errors.Join(append(failed, err)...)
	}
	due := map[string][]*Campaign{}
	for _, c := range queued {
		if c.Due(s.now()) {
			due[c.ListID] = append(due[c.ListID], c)
		}
	}
	level, err := s.syncLists(ctx, g, due)
	failed = append(failed, err)
	for listID, campaigns := range due {
		for _, c := range campaigns {
			if !level[listID] {
				continue
			}
			if err := s.handOver(ctx, g, c); err != nil {
				failed = append(failed, s.note(ctx, g, c, err))
			}
		}
	}
	return errors.Join(append(failed, s.refreshNumbers(ctx, g))...)
}

// note keeps why a campaign could not go on, where the team reads it.
func (s *Service) note(ctx context.Context, g security.Grant, c *Campaign, cause error) error {
	_, err := Campaigns(s.db).WhereKey(c.ID).Update(ctx, g, map[string]any{"last_error": cut(cause.Error(), maxErrorLen)})
	return errors.Join(fmt.Errorf("newsletter: campaign %s: %w", c.ID, cause), err)
}

// syncLists levels every list that has a campaign to send or was not compared
// for a while, and answers which are level. The ones who left are read from
// every list first: a person who left one list is taken out of all of them
// before anything is sent.
func (s *Service) syncLists(ctx context.Context, g security.Grant, due map[string][]*Campaign) (map[string]bool, error) {
	lists, err := Lists(s.db).OrderBy("created_at").Get(ctx, g)
	if err != nil {
		return nil, err
	}
	var failed []error
	remote := map[string]map[string]RemoteContact{}
	for _, list := range lists {
		sending := len(due[list.ID]) > 0
		stale := list.RemoteID != "" && (len(due) > 0 || list.SyncedAt == nil || s.now().Sub(*list.SyncedAt) >= syncEvery)
		if !sending && !stale {
			continue
		}
		contacts, err := s.pull(ctx, g, list)
		if err != nil {
			// Who left may be unknown, so nothing is sent on this run.
			failed = append(failed, fmt.Errorf("newsletter: reading list %s: %w", list.ID, err))
			for _, c := range due[list.ID] {
				failed = append(failed, s.note(ctx, g, c, err))
			}
			continue
		}
		remote[list.ID] = contacts
	}
	if len(failed) > 0 {
		return nil, errors.Join(failed...)
	}
	level := map[string]bool{}
	for _, list := range lists {
		contacts, ok := remote[list.ID]
		if !ok {
			continue
		}
		ready, err := s.push(ctx, g, list, contacts)
		if err != nil {
			failed = append(failed, fmt.Errorf("newsletter: levelling list %s: %w", list.ID, err))
			for _, c := range due[list.ID] {
				failed = append(failed, s.note(ctx, g, c, err))
			}
			continue
		}
		level[list.ID] = ready
	}
	return level, errors.Join(failed...)
}

// pull reads a list from the delivery service, making it there when it does not
// exist, and records who left.
func (s *Service) pull(ctx context.Context, g security.Grant, list *List) (map[string]RemoteContact, error) {
	if list.RemoteID == "" {
		id, err := s.cfg.Deliverer.CreateList(ctx, list.Name)
		if err != nil {
			return nil, err
		}
		list.RemoteID = id
		if _, err := Lists(s.db).WhereKey(list.ID).Update(ctx, g, map[string]any{"remote_id": id}); err != nil {
			return nil, err
		}
	}
	contacts, err := s.cfg.Deliverer.Contacts(ctx, list.RemoteID)
	if err != nil {
		return nil, err
	}
	remote := make(map[string]RemoteContact, len(contacts))
	for _, c := range contacts {
		remote[NormalizeEmail(c.Email)] = c
	}
	confirmed, err := Subscribers(s.db).Where("list_id", "=", list.ID).Where("status", "=", string(StatusConfirmed)).Get(ctx, g)
	if err != nil {
		return nil, err
	}
	for _, row := range confirmed {
		c, there := remote[row.Email]
		if !there || c.Subscribed || cameBack(row, c) {
			continue
		}
		reason := c.Reason
		if reason == "" {
			reason = ReasonAsked
		}
		if err := hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
			return s.leaveEverywhere(ctx, g, row.Email, reason, s.now())
		}); err != nil {
			return nil, err
		}
	}
	return remote, nil
}

// cameBack reports whether the person signed up again after leaving on the
// delivery service. An address that bounced or complained never comes back.
func cameBack(row *Subscriber, c RemoteContact) bool {
	return (c.Reason == ReasonAsked || c.Reason == "") && row.Origin == OriginForm &&
		row.ConfirmedAt != nil && row.ConfirmedAt.After(c.UpdatedAt)
}

// push makes the delivery service's list the same as this one, and reports
// whether it already was.
func (s *Service) push(ctx context.Context, g security.Grant, list *List, remote map[string]RemoteContact) (bool, error) {
	confirmed, err := Subscribers(s.db).Where("list_id", "=", list.ID).Where("status", "=", string(StatusConfirmed)).Get(ctx, g)
	if err != nil {
		return false, err
	}
	level := true
	wanted := make(map[string]bool, len(confirmed))
	var missing []RemoteContact
	for _, row := range confirmed {
		wanted[row.Email] = true
		c, there := remote[row.Email]
		switch {
		case !there:
			missing = append(missing, RemoteContact{Email: row.Email, Name: row.Name})
		case !c.Subscribed:
			level = false
			if err := s.cfg.Deliverer.SetSubscribed(ctx, list.RemoteID, c.ID, true); err != nil {
				return false, err
			}
		}
	}
	for email, c := range remote {
		if c.Subscribed && !wanted[email] {
			level = false
			if err := s.cfg.Deliverer.SetSubscribed(ctx, list.RemoteID, c.ID, false); err != nil {
				return false, err
			}
		}
	}
	if len(missing) > 0 {
		level = false
		if err := s.cfg.Deliverer.Add(ctx, list.RemoteID, missing); err != nil {
			return false, err
		}
	}
	var synced any
	if level {
		synced = s.now()
	}
	_, err = Lists(s.db).WhereKey(list.ID).Update(ctx, g, map[string]any{"synced_at": synced})
	return level, err
}

// handOver gives a campaign to the delivery service and starts it.
//
// The campaign is made there without leaving, its id is stored here, and only
// then is it started. A run that stops in between leaves a draft there that
// nobody receives, or starts the same one again, which does nothing.
func (s *Service) handOver(ctx context.Context, g security.Grant, c *Campaign) error {
	if c.RemoteID == "" {
		list, err := s.list(ctx, g, c.ListID)
		if err != nil {
			return err
		}
		content := c.Content()
		content.UnsubscribeURL = s.cfg.Deliverer.UnsubscribeURL()
		body, err := s.cfg.Render(content)
		if err != nil {
			return err
		}
		if !strings.Contains(body, content.UnsubscribeURL) && !strings.Contains(html.UnescapeString(body), content.UnsubscribeURL) {
			return errors.New("the template does not write the link to leave")
		}
		id, err := s.cfg.Deliverer.CreateCampaign(ctx, RemoteCampaign{
			ListID: list.RemoteID, Name: cut(c.Subject, 80) + " · " + c.ID, From: s.cfg.From, ReplyTo: s.cfg.ReplyTo, Subject: c.Subject, HTML: body,
		})
		if err != nil {
			return err
		}
		moved, err := s.move(ctx, g, c.ID, CampaignQueued, "", map[string]any{"remote_id": id})
		if err != nil || !moved {
			// Not moved: the team took it out of the line meanwhile.
			return err
		}
		c.RemoteID = id
	}
	if err := s.cfg.Deliverer.Launch(ctx, c.RemoteID); err != nil {
		return err
	}
	if _, err := s.move(ctx, g, c.ID, CampaignQueued, c.RemoteID, map[string]any{"status": string(CampaignSending), "last_error": ""}); err != nil {
		return err
	}
	return s.record(ctx, g, "newsletter.campaign_started", "newsletter_campaign", c.ID, "Campaign started", map[string]any{"subject": c.Subject})
}

// refreshNumbers reads the campaigns that are leaving, and for two weeks the
// ones that left.
func (s *Service) refreshNumbers(ctx context.Context, g security.Grant) error {
	rows, err := Campaigns(s.db).WhereIn("status", []any{string(CampaignSending), string(CampaignPaused), string(CampaignSent)}).
		Where("remote_id", "<>", "").OrderByDesc("created_at").Limit(200).Get(ctx, g)
	if err != nil {
		return err
	}
	var failed []error
	for _, c := range rows {
		now := s.now()
		if c.Status == CampaignSent && ((c.SentAt != nil && now.Sub(*c.SentAt) > numbersFor) || (c.NumbersAt != nil && now.Sub(*c.NumbersAt) < numbersEvery)) {
			continue
		}
		n, err := s.cfg.Deliverer.Numbers(ctx, c.RemoteID)
		if err != nil {
			failed = append(failed, fmt.Errorf("newsletter: the numbers of campaign %s: %w", c.ID, err))
			continue
		}
		values := map[string]any{
			"status": string(n.Status), "numbers_at": now, "total": n.Total, "delivered": n.Delivered, "opened": n.Opened, "clicked": n.Clicked,
			"bounced": n.Bounced, "complained": n.Complained, "unsubscribed": n.Unsubscribed,
		}
		if n.Status == CampaignSent && c.SentAt == nil {
			values["sent_at"] = now
		}
		if _, err := s.move(ctx, g, c.ID, c.Status, c.RemoteID, values); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}
