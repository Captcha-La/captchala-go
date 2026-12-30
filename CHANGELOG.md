# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [1.4.0] - 2026-12-30

### Added
- Fraud Prevention for key actions: `Client.Risk` asks for a recommendation (`allow`, `challenge`, `deny`), `Client.Outcome` / `Client.UserOutcome` reports what became of it, `Client.EraseUser` deletes what is stored about one end user. Answers are `RiskResult`; an error means there was no answer.

## [1.3.0] - 2026-12-29

### Added
- End-user identity: `IssueOptions` takes `BindAccount`, `BindEmail`, `BindPhone` and `Scene` besides `BindUID`; `ValidateWith(token, ValidateOptions)` sends the same fields at validate.
- `ValidateResult.Binding`, `BindingMatch` and `BindingMismatch()`: the identity bound at issue and whether it is the same user.

## [1.2.5] - 2026-11-27

### Changed
- README in Japanese, Korean, Spanish, Portuguese (BR) and German, with a language switcher in every README.

## [1.2.4] - 2026-11-12

### Added
- `Client.RejectClientOnly`: when true, client-only tokens (`client_` / `co_`)
  are rejected without probing, `Error = ErrClientOnlyPolicy`
  (`client_only_rejected_by_policy`). For actions that should fail closed during
  an outage (login, payment).

### Changed
- Client-only reachability probes also cache "unreachable" results, for 5
  seconds, so an outage no longer makes every request wait for two probe
  timeouts. "Reachable" is still cached for 30 seconds.
- Probing is single-flight per endpoint: concurrent validations wait for the one
  probe in progress.
- `IssueServerTokenWithOptions` sends the user IP as `bind_ip`, the name used in
  the API docs. The server still accepts the old `binding_ip`. The Go field name
  (`IssueOptions.BindingIP`) is unchanged.

## [1.2.3] - 2026-10-27

### Security
- Client-only tokens (`client_`, and now also the web SDK's `co_`) are no
  longer accepted unconditionally. `Validate*` probes the main API and then the
  backup API (2s timeout each); if either answers with any HTTP response the
  token is rejected with `Valid=false`, `ClientOnly=true`,
  `Error="client_only_rejected_api_reachable"`. The token is accepted
  (`Valid=true`, `ClientOnly=true`) only when both endpoints are unreachable.
  Positive reachability results are cached in-process for 30 seconds.
  Previously any string starting with `client_` passed without a network call.

### Added
- `PrefixClientWeb` (`co_`), `PrefixDegraded` (`dg_`), `ErrClientOnlyRejected`
  constants and `IsClientOnlyToken(token)` helper.

### Fixed
- Non-JSON or non-2xx responses (e.g. an HTML 502 from a proxy) no longer make
  `Validate*` return a `nil` result; a result with `Error="http_<status>"` or
  `"invalid_response"` is returned alongside the error. A `code:0` body on a
  non-2xx status is never treated as success.
- Response bodies are read through a 1 MiB `io.LimitReader`.
- A `Client` built as a struct literal (without `NewClient`) no longer panics
  on a nil HTTP client.

## [1.2.2] - 2026-06-20

### Added
- `ValidateResult.CaptchaArgs` (`CaptchaArgs` struct) — solve-context echo
  returned by the dashboard: `Platform`, `UserIP`, `Referer` (web page URL),
  `Pkg` (native app id), `SolvedAt` (unix seconds), `RiskScore` (0-100). All
  informational.

### Changed
- `ValidateWithClientIP`'s IP argument is now **optional but recommended** —
  pass the end-user IP if you have it (used for additional risk checks), or use
  `Validate` / `ValidateWithOptions`. The IP is no longer used for an exact
  solve-vs-submit comparison (which rejected legitimate users under CDN +
  dual-stack IPv4/IPv6). Backward compatible.

## [1.0.2] - Unreleased

### Added
- `Client.IssueServerToken(action) (*IssueResult, error)` and
  `Client.IssueServerTokenWithOptions(action, IssueOptions) (*IssueResult, error)` —
  mint a one-time `sct_` server token.
  Hand the returned token to the browser SDK as the `serverToken` prop for the
  recommended production flow (single-use, action-scoped, optionally IP/UID-bound).
- `Client.ModerationCheck(input []ModerationItem, userID) (*ModerationResult, error)` —
  multi-modal content moderation. `input` mixes
  text and `image_url` items in OpenAI-compatible format. Helper constructors
  `TextItem(text)` and `ImageURLItem(url)` provided.
- `Client.ModerationText(text, userID) (*ModerationResult, error)` —
  convenience wrapper for plain-text moderation.
- New result types `IssueResult`, `IssueOptions`, `ModerationResult`,
  `ModerationItem` mirror the `ValidateResult` shape — explicit fields,
  `HasCategory(...names)` helper on `ModerationResult`.
- Test coverage: `httptest`-backed happy path + omitted-optional-fields +
  upstream-error propagation for all three new methods (8 new tests, 21 total).

### Compatibility
- No breaking changes. New methods/types are additive; existing `Validate*`
  call sites are unaffected. Three new optional URL-override fields on
  `Client` (`IssueURL`, `ModerationCheckURLStr`, `ModerationTextURLStr`)
  default to empty (=use production endpoints).

## [0.2.0] - Unreleased

### Added
- `Client.ValidateWithClientIP(token, keepToken, clientIP)` — forwards the
  end-user IP to the backend so that tokens issued with `bind_ip` can be
  verified. When `clientIP` is empty the field is omitted and the call is
  equivalent to `ValidateWithOptions`.
- `ValidateResult.UID` — populated with the `uid` returned by the backend
  when the `pass_token` was issued against a `server_token` with `bind_uid`.
  Integrators can compare this against the expected user ID to verify the
  captcha was solved for the intended account.
- Test coverage: `httptest`-backed happy path, client_ip body serialisation,
  uid parsing, offline backup URL routing, network-error handling, and
  upstream error propagation.

### Changed
- Internal refactor: `Validate`, `ValidateWithOptions` and
  `ValidateWithClientIP` all funnel through a shared `validateInternal`
  helper. Public function signatures are unchanged.
- Added `BaseURL` / `BackupURL` fields to `Client` to enable testing against
  mock servers. When left empty they fall back to the public endpoints —
  no behavioural change for existing users.

### Compatibility
- No breaking changes. All pre-0.2.0 call sites continue to compile and
  behave identically.

## [0.1.0]

- Initial release.
