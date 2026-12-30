<p align="center">
  <img src=".github/logo.svg" alt="Arandu" width="180">
</p>

# Newsletter

Lists of people who asked for an application's news, and the campaigns the team
writes to them, drawn in the e-mail template the application already has.

- **Every contact has an origin.** A visitor signs up and types back a code of
  six digits. The team records customers and people who asked elsewhere, and
  says where and when. There is no origin for a bought or collected list.
- **Who left stays out.** Leaving one list is leaving all of them. The team
  cannot put the person back; the person can, by signing up again. An address
  that bounced or complained is never written to again.
- **The team fills in fields.** Subject, title, text, picture and button. The
  application draws them, so a campaign looks like every other e-mail it sends.
- **A campaign leaves once.** It is handed over only when the delivery service
  has everybody who should receive it and nobody who left.

The package has no screens and no routes: the application calls the Service from
its own handlers.

## Install

```bash
go get github.com/hyz-is/arandu-newsletter
```

## Wire it

Build the module where the application builds its others, and register it in
`bootstrap/app.go` with `WithProviders(...)`:

```go
deliverer, err := meeng.New(cfg.Newsletter.MeengKey)
if err != nil {
	return err
}
module, err := newsletter.New(newsletter.Config{
	Tenant:    cfg.Auth.Tenant,
	Key:       key, // 32 bytes derived from the application's key
	From:      "Example <news@example.com>",
	Allow:     policies.NewsletterRule, // who may read, write and send
	Render:    letters.Campaign,        // the application's template
	Mailer:    letters.Newsletter{},    // the code and the test message
	Deliverer: deliverer,
	Activity:  activity.Logger(),
}, db)
```

`Allow` is the application's rule for `newsletter.ActionRead`,
`newsletter.ActionWrite` and `newsletter.ActionSend`. Without it nobody gets in.

`Render` receives a `Content` and answers HTML. It writes
`Content.UnsubscribeURL` in a link the reader can see. A template that does not
is refused before anything is sent.

Create the tables once with `aru migrate`, and schedule the work every few
minutes, on one replica, under the Grant of `newsletter.ActionRun`:

```go
{
	ID: "newsletter.run", Spec: "*/2 * * * *", Scope: foundation.PerTenant, Singleton: true,
	Action: newsletter.ActionRun,
	Run:    func(ctx context.Context, g auth.Grant) error { return module.Service().Run(ctx, g) },
}
```

## The sign-up form

```go
err := module.Service().Subscribe(ctx, newsletter.SignUp{
	List: "News", Email: email, Accepted: accepted, ConsentText: "the sentence beside the checkbox", Source: "/news",
})
err = module.Service().Confirm(ctx, "News", email, code)
```

`Subscribe` answers the same thing for a new address, a known one and a refused
one. The application limits how often a visitor may call either.

## The delivery service

`Deliverer` is an interface. `meeng` is the one this repository ships, for
[Meeng.dev](https://meeng.dev): batches, each person's link to leave,
one-click unsubscribe headers, bounces, complaints and the numbers. Without a
`Deliverer`, lists and drafts work and `Send` answers `ErrNoDeliverer`.

The key it takes can read and change contacts and campaigns. Keep it in the
environment.

## Data protection

- The code is stored as a keyed hash, and a sign-up nobody confirms is erased
  after `PendingTTL`, seven days by default.
- The sentence the person accepted, where the form was and when it was confirmed
  are kept with the contact.
- `Erase` and `EraseEmail` take a person out at once and erase them here and on
  the delivery service on the next run, which tries again until it works.
- The activity log says what happened and to how many, never to which address.

The legal basis for each list, and what the privacy policy says about it, are the
application's.

## Licence

MIT. See [LICENSE.md](LICENSE.md).
