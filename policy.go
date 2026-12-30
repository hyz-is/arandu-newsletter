package newsletter

import (
	"context"
	"errors"
	"fmt"

	"github.com/arandu-io/framework/security"
	"github.com/arandu-io/hesape/auth"
)

// The actions of this package.
const (
	// ActionRead reads the lists, the subscribers and the campaigns.
	ActionRead security.Action = "newsletter.read"
	// ActionWrite writes a campaign and records or removes a contact.
	ActionWrite security.Action = "newsletter.write"
	// ActionSend sends a campaign to a list, and pauses or resumes it.
	ActionSend security.Action = "newsletter.send"
	// ActionSubscribe is a visitor's own sign-up. No signed-in person holds it:
	// only Service.Subscribe and Service.Confirm issue it, for Config.Tenant.
	ActionSubscribe security.Action = "newsletter.subscribe"
	// ActionRun is the scheduled task's: Service.Run.
	ActionRun security.Action = "newsletter.run"
)

// Resource is what the policy decides about: the newsletter of one tenant.
type Resource struct{ Tenant string }

// Policy is the only authority over who does what with the newsletter.
//
// It denies by default. The three actions of the team are opened by the
// application's own rule, Config.Allow, and only for a signed-in subject of the
// tenant; the other two are never a person's.
type Policy struct {
	// Tenant is the tenant the newsletter belongs to.
	Tenant string
	// Allow is the application's rule. A nil one denies everything.
	Allow func(ctx context.Context, s security.Subject, a security.Action) error
}

var (
	_ security.Policy[Resource] = Policy{}
	_ auth.Writes               = Policy{}
)

// Can decides whether the subject may perform the action.
func (p Policy) Can(ctx context.Context, s security.Subject, a security.Action, r Resource) error {
	if p.Tenant == "" || r.Tenant != p.Tenant || s.Tenant != p.Tenant {
		return errors.New("newsletter belongs to another tenant")
	}
	if s.ID == "" || s.IsGuest() {
		return errors.New("newsletter is for a signed-in person")
	}
	switch a {
	case ActionRead, ActionWrite, ActionSend:
		if p.Allow != nil {
			return p.Allow(ctx, s, a)
		}
	}
	return fmt.Errorf("no rule allows %s on newsletter", a)
}

// Writes says which actions change something.
func (Policy) Writes(a security.Action) bool { return a != ActionRead }
