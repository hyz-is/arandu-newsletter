package newsletter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/arandu-io/framework/security"
	activitylog "github.com/hyz-is/arandu-activitylog"
)

// Config is what the application passes in.
type Config struct {
	// Tenant is the tenant the newsletter belongs to, from the application's
	// configuration.
	Tenant string
	// Allow says which signed-in person may read, write and send: the
	// application's own rule. A nil one denies everything.
	Allow func(ctx context.Context, s security.Subject, a security.Action) error
	// Key signs the codes of the sign-ups: at least 32 bytes, derived from the
	// application's key.
	Key []byte
	// From is the sender of every campaign, "Name <address>", on a domain
	// verified at the delivery service. ReplyTo is optional.
	From, ReplyTo string

	Render Renderer
	Mailer Mailer
	// Deliverer sends the campaigns. Without one the lists and the drafts work
	// and Send answers ErrNoDeliverer.
	Deliverer Deliverer

	// Activity records each act. Optional, and an entry carries no address.
	Activity *activitylog.Logger
	// Messages are the sentences of a refused form, by key (DefaultMessages),
	// and the ones of the activity log, by event ("newsletter.list_created").
	// One left out is in English.
	Messages map[string]string
	// CodeTTL is how long a code works: 30 minutes by default.
	CodeTTL time.Duration
	// PendingTTL is how long a sign-up nobody confirmed is kept: 7 days by
	// default.
	PendingTTL time.Duration
	Logger     *slog.Logger
	// Now is the clock.
	Now func() time.Time
}

// ErrNoDeliverer is returned when a campaign is sent and Config.Deliverer is
// nil.
var ErrNoDeliverer = errors.New("newsletter: no delivery service is configured")

// DefaultMessages are the sentences of a refused form.
var DefaultMessages = map[string]string{
	"required":       "Fill in this field.",
	"too_long":       "This text is too long.",
	"email":          "This is not an e-mail address.",
	"url":            "Use a complete address that starts with https://.",
	"button":         "Fill in the text and the address of the button, or neither.",
	"origin":         "Say how these people came to the list.",
	"list_name":      "There is already a list with this name.",
	"empty_list":     "Nobody confirmed is on this list yet.",
	"past":           "Choose a time in the future.",
	"no_contacts":    "No e-mail address was found in this text.",
	"too_many":       "Send at most 5000 contacts at a time.",
	"code":           "This code is not valid. Check the numbers or ask for a new one.",
	"left":           "This person asked to leave. Only they can sign up again.",
	"consent_absent": "Accept to receive the messages.",
}

func (c Config) withDefaults() (Config, error) {
	switch {
	case !security.ValidTenant(c.Tenant):
		return c, fmt.Errorf("newsletter: Config.Tenant is %q, which cannot be a tenant", c.Tenant)
	case len(c.Key) < 32:
		return c, errors.New("newsletter: Config.Key needs at least 32 bytes")
	case c.Render == nil:
		return c, errors.New("newsletter: Config.Render is required: it draws the application's template")
	case c.Mailer == nil:
		return c, errors.New("newsletter: Config.Mailer is required: it sends the codes and the tests")
	case c.Deliverer != nil && c.From == "":
		return c, errors.New("newsletter: Config.From is required with a Deliverer")
	}
	if c.CodeTTL <= 0 {
		c.CodeTTL = 30 * time.Minute
	}
	if c.PendingTTL <= 0 {
		c.PendingTTL = 7 * 24 * time.Hour
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c, nil
}

func (c Config) message(key string) string {
	if m := c.Messages[key]; m != "" {
		return m
	}
	return DefaultMessages[key]
}
