package newsletter

import (
	"context"
	"time"
)

// What the application and the delivery service provide. This package draws no
// message and knows no brand: the application draws every one in the template
// its other e-mails use.

// Content is what a message says, for the application to draw in its own
// template.
type Content struct {
	// Subject is the subject line and Preheader the line an inbox shows beside
	// it.
	Subject, Preheader string
	// Heading is the first line of the message and Paragraphs its text.
	Heading    string
	Paragraphs []string
	// ImageURL is absolute, and empty when the message has no picture.
	ImageURL, ImageAlt string
	// ButtonLabel and ButtonURL are both set or both empty.
	ButtonLabel, ButtonURL string
	// UnsubscribeURL is where the person leaves. The template writes it as it
	// is, in a link everybody can see: it may be a marker the delivery service
	// replaces for each person.
	UnsubscribeURL string
}

// Renderer draws a message in the application's template and answers its HTML.
type Renderer func(Content) (string, error)

// Mailer sends the two messages that go to one person. They leave by the
// application's own mail, as its other transactional messages do.
type Mailer interface {
	// SendCode sends the code that confirms a sign-up.
	SendCode(ctx context.Context, m CodeMessage) error
	// SendTest sends a campaign to one person of the team before it goes to the
	// list.
	SendTest(ctx context.Context, to string, c Content) error
}

// CodeMessage is what the message with the code says.
type CodeMessage struct {
	To, Name, List, Code string
	// Valid is for how long the code works.
	Valid time.Duration
}

// RemoteContact is an address as the delivery service has it.
type RemoteContact struct {
	ID, Email, Name string
	Subscribed      bool
	// Reason is why it is not subscribed.
	Reason Reason
	// UpdatedAt is when it last changed there.
	UpdatedAt time.Time
}

// RemoteCampaign is a campaign handed to the delivery service.
type RemoteCampaign struct {
	ListID, Name, From, ReplyTo, Subject, HTML string
}

// Numbers are the results of a campaign, as the delivery service counts them.
type Numbers struct {
	// Status is CampaignSending, CampaignPaused or CampaignSent.
	Status                                                               CampaignStatus
	Total, Delivered, Opened, Clicked, Bounced, Complained, Unsubscribed int
}

// Deliverer is the service that delivers a campaign: it sends to each person,
// writes their own link to leave, takes the ones who leave out and refuses the
// addresses that do not receive. The package meeng beside this one is one.
type Deliverer interface {
	// UnsubscribeURL is what a message carries where the link to leave goes.
	UnsubscribeURL() string
	// CreateList makes a list and answers its id.
	CreateList(ctx context.Context, name string) (string, error)
	// Contacts reads everybody on a list, the ones who left included.
	Contacts(ctx context.Context, listID string) ([]RemoteContact, error)
	// Add puts addresses on a list. It may finish after it answers, and it
	// never brings back somebody who left.
	Add(ctx context.Context, listID string, contacts []RemoteContact) error
	// SetSubscribed takes one contact out, or brings back one who asked again.
	SetSubscribed(ctx context.Context, listID, contactID string, subscribed bool) error
	// Forget erases an address from a list.
	Forget(ctx context.Context, listID, email string) error
	// CreateCampaign makes a campaign that does not leave yet.
	CreateCampaign(ctx context.Context, c RemoteCampaign) (string, error)
	// Launch starts a campaign. Launching one that already started does nothing.
	Launch(ctx context.Context, campaignID string) error
	// Pause stops a campaign between batches and Resume lets it go on.
	Pause(ctx context.Context, campaignID string) error
	Resume(ctx context.Context, campaignID string) error
	// Numbers reads where a campaign stands.
	Numbers(ctx context.Context, campaignID string) (Numbers, error)
}
