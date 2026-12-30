---
name: newsletter-package
description: Install and wire github.com/hyz-is/arandu-newsletter into an Arandu application. Use when the request is to "add a newsletter", "send a campaign", "e-mail marketing", "collect e-mails on the site", "import contacts", "a campaign stays queued", "newsletter answers 403", or "newsletter - no delivery service is configured".
license: MIT
metadata:
  audience: app
---

# Newsletter in an application

1. `go get github.com/hyz-is/arandu-newsletter`.
2. Build it in a provider with `newsletter.New(newsletter.Config{...}, db)` and
   list it in `WithProviders(...)` in `bootstrap/app.go`. `Config.Allow` is the
   application's rule; without it every action answers 403.
3. `Config.Render` draws a `newsletter.Content` in the application's own e-mail
   template and writes `Content.UnsubscribeURL` in a visible link.
4. `aru migrate`.
5. Schedule `Service().Run` every few minutes under `newsletter.ActionRun`, as a
   singleton. A campaign stays queued until it runs, and on a new or long list it
   takes two or more runs: the list is levelled first.
6. The screens and the form are the application's. Limit how often a visitor may
   call `Subscribe` and `Confirm`.
7. Say in the privacy policy who receives the messages, why, and how to leave.

A campaign that does not go on keeps the reason in `Campaign.LastError`.
