# Changelog

Everything worth knowing about a release of Newsletter is recorded here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
the versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

A published module version is immutable: Go serves it from the proxy forever, so
a release is corrected by another release and never by moving a tag.

## [Unreleased]

## [0.1.0] - 2026-12-30

### Added

- Lists, contacts and campaigns, in three tables: `20261230_0001_create_newsletter`.
- The team's use cases on `Service`, under `ActionRead`, `ActionWrite` and
  `ActionSend`, which the application opens with `Config.Allow`: lists, contacts
  with a declared origin, drafts, preview, test message, sending now or later,
  cancelling, pausing and resuming.
- A visitor's sign-up with a code of six digits, under `ActionSubscribe`.
- The scheduled work, `Service.Run`, under `ActionRun`: it levels the lists with
  the delivery service, sends what is due and reads the numbers.
- `Deliverer`, the contract of a delivery service, and the package `meeng`, which
  delivers through Meeng.dev.
