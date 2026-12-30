# Captchala Go SDK

**English** · [简体中文](https://github.com/Captcha-La/captchala-go/blob/main/README_zh.md) · [日本語](https://github.com/Captcha-La/captchala-go/blob/main/README.ja.md) · [한국어](https://github.com/Captcha-La/captchala-go/blob/main/README.ko.md) · [Español](https://github.com/Captcha-La/captchala-go/blob/main/README.es.md) · [Português (BR)](https://github.com/Captcha-La/captchala-go/blob/main/README.pt-BR.md) · [Deutsch](https://github.com/Captcha-La/captchala-go/blob/main/README.de.md)

Server-side SDK for validating Captcha tokens.

- [Website](https://captcha.la)
- [Documentation](https://docs.captcha.la/sdk/server-go)
- [Dashboard](https://dash.captcha.la)

## Installation

```bash
go get github.com/Captcha-La/captchala-go
```

## Quick Start

```go
package main

import (
    "fmt"
    "log"

    captchala "github.com/Captcha-La/captchala-go"
)

func main() {
    // Create client
    client := captchala.NewClient("your_app_key", "your_app_secret")

    // Validate token
    result, err := client.Validate(token)
    if err != nil {
        log.Printf("Validation error: %v", err)
    }

    if result.Valid {
        fmt.Println("Verification passed")
        if result.Offline {
            fmt.Println("This was an offline verification")
        }
    } else {
        fmt.Printf("Verification failed: %s\n", result.Error)
    }
}
```

## API Reference

### `NewClient(appKey, appSecret string) *Client`

Create a client with default 5-second timeout.

### `NewClientWithTimeout(appKey, appSecret string, timeout time.Duration) *Client`

Create a client with custom timeout.

### `Client.Validate(token string) (*ValidateResult, error)`

Validate and consume a token.

### `Client.ValidateWithOptions(token string, keepToken bool) (*ValidateResult, error)`

Validate a token. If `keepToken` is `true`, the token won't be consumed and can be validated again.

### `Client.ValidateWithClientIP(token string, keepToken bool, clientIP string) (*ValidateResult, error)`

Validate a token and forward the end-user IP. The IP is **optional but
recommended** — pass the end-user's IP from your inbound request; it is used
for additional risk checks. Safe to omit (then use `Validate` /
`ValidateWithOptions`).

### `ValidateResult`

```go
type ValidateResult struct {
    Valid       bool        // Whether validation passed
    Offline     bool        // Whether this was offline verification
    ClientOnly  bool        // Whether this is a client-only token
    ChallengeID string      // Challenge ID
    Action      string      // Business action
    UID         string      // User ID bound via bind_uid (for server-side identity check)
    Error       string      // Error message
    Warning     string      // Warning message
    CaptchaArgs CaptchaArgs // Solve-context echo (informational only)
}

// CaptchaArgs is the solve-time context, echoed back on validate
// (Geetest-style). All fields are informational — NEVER gate pass/fail on them.
type CaptchaArgs struct {
    Platform  string // web / android / ios / flutter / windows / ...
    UserIP    string // end-user IP recorded at solve time
    Referer   string // web: solve page URL (empty on native)
    Pkg       string // native: app package / bundle id (empty on web)
    SolvedAt  int64  // solve completion time (unix seconds)
    RiskScore int64  // 0-100, higher = riskier (reCAPTCHA v3 score style)
}
```

```go
result, _ := client.Validate(token)
if result.Valid {
    ip := result.CaptchaArgs.UserIP // solve-time IP (informational)
    _ = ip
}
```

### Verifying `bind_uid`

If you issued the `server_token` with `bind_uid = "user_42"`, check the result:

```go
result, err := client.Validate(token)
if err == nil && result.Valid && result.UID != expectedUserID {
    // pass_token was issued for a different user — reject
}
```

### `Client.IssueServerToken(action string) (*IssueResult, error)`

Mint a one-time `sct_` server token with default options (no IP/UID binding,
default TTL/maxUses).

### `Client.IssueServerTokenWithOptions(action string, opts IssueOptions) (*IssueResult, error)`

Mint a server token with full control. Hand the returned `Token` to the
browser SDK as the `serverToken` prop — single-use, action-scoped,
optionally IP/UID-bound.

```go
issue, err := client.IssueServerTokenWithOptions("login", captchala.IssueOptions{
    BindingIP: userIP,    // backend rejects if a different IP redeems
    TTL:       300,       // seconds
    MaxUses:   5,         // SDK retry budget
    BindUID:   userID,    // pair with ValidateResult.UID on verify
})
if err != nil || !issue.OK {
    http.Error(w, issue.Error, http.StatusBadRequest)
    return
}
// hand issue.Token to the browser
```

### `IssueResult` / `IssueOptions`

```go
type IssueResult struct {
    OK        bool
    Token     string  // sct_<hex>
    ExpiresIn int     // seconds
    IssuedAt  int64   // unix seconds
    Error     string
    Message   string
}

type IssueOptions struct {
    BindingIP string  // end-user IP for bind_ip enforcement
    TTL       int     // 0 → server default (300)
    MaxUses   int     // 0 → server default
    BindUID   string  // user ID; verify side compares ValidateResult.UID
}
```

### End-user identity

If your server knows who the user is, send the user ID, login name, e-mail, phone number (with country code) and scene (`login`, `register`, `sms`, `payment`). Limits, lists and rules then work per user, not only per IP. All fields are optional; never pass values reported by the browser or app.

```go
issue, err := client.IssueServerTokenWithOptions("login", captchala.IssueOptions{
    BindUID:   user.ID,
    BindEmail: user.Email,
    BindPhone: user.Phone, // +8613800138000
    Scene:     "login",
})

result, err := client.ValidateWith(token, captchala.ValidateOptions{
    ClientIP: ip,
    Identity: captchala.Identity{UID: user.ID, Email: user.Email, Scene: "login"},
})
if err != nil || !result.Valid || result.BindingMismatch() {
    // reject
}
```

A mismatch does not make the token invalid. Reject the request yourself if a token must not be used by another user.

### Protect key actions (Fraud Prevention)

Ask once, at sign-up, login, checkout or a comment, and get a recommendation: `allow`, `challenge` or `deny`. The page gets the token with `BotSignal.getToken('signup')`; it works once. Fraud Prevention must be enabled for the app.

```go
ip, _, _ := net.SplitHostPort(r.RemoteAddr)
recommendation := captchala.Allow // used when there is no answer; choose challenge for payments
risk, err := client.Risk(r.FormValue("bot_token"), "signup", captchala.RiskOptions{
	IP:   ip,
	User: captchala.RiskUser{ID: "1042", Email: "jane@example.com"},
})
if err == nil {
	recommendation = risk.Recommendation // allow, challenge or deny
}

// later: what became of it, and deleting what is stored about a user
if err == nil {
	_ = client.Outcome(risk.EventID, "succeeded")
}
_ = client.EraseUser(captchala.RiskUser{ID: "1042"})
```

- `Client.Risk`: `IP` is the visitor's IP as your server sees it (recommended). `Scene`, `Device` and `User` are optional.
- `Client.Outcome` / `Client.UserOutcome`: `succeeded`, `failed`, `confirmed`, `paid`, `refunded`, `chargeback`, `fraud` or `legitimate`. It makes later answers better.
- `Client.EraseUser`: deletes everything stored about one person in all your apps, usually within minutes.

### `Client.ModerationCheck(input []ModerationItem, userID string) (*ModerationResult, error)`

Multi-modal content moderation. `input` is a slice of `ModerationItem` —
text and image_url entries can be mixed in one call (OpenAI-compatible).

```go
result, err := client.ModerationCheck([]captchala.ModerationItem{
    captchala.TextItem(userComment),
    captchala.ImageURLItem(uploadedImageURL),
}, userID)

if result.Flagged && result.HasCategory("violence", "csam") {
    // hard block
}
```

### `Client.ModerationText(text, userID string) (*ModerationResult, error)`

Convenience wrapper for plain-text moderation.

```go
result, err := client.ModerationText("user comment here", userID)
```

### `ModerationItem` / `ModerationResult`

```go
type ModerationItem struct {
    Type     string         // "text" or "image_url"
    Text     string         // for type="text"
    ImageURL map[string]any // for type="image_url" — {"url": "https://..."}
}

// Helpers — usually preferred over building items by hand:
captchala.TextItem("...")
captchala.ImageURLItem("https://...")

type ModerationResult struct {
    OK          bool
    Flagged     bool
    Categories  map[string]bool   // category name → tripped
    ContentType string            // "text" / "image" / "mixed"
    Raw         map[string]any    // full upstream payload
    Error       string
    Message     string
}

// Method:
result.HasCategory("violence", "csam")  // true if ANY of the names tripped
```

## Token Types

| Prefix | Source | Security Level |
|--------|--------|----------------|
| `pt_` | Main API | High |
| `offline_` | Backup Service | Medium |
| `dg_` | Main API, degraded (e.g. quota exhausted) | `Valid` is always `false`; check `Degraded` and decide yourself |
| `client_` | Client-only placeholder (native SDKs) | None — see below |
| `co_` | Client-only placeholder (web SDK) | None — see below |

### Client-only tokens (`client_` / `co_`)

These placeholders are minted on the device only when **both** the main API
and the backup service were unreachable. They carry no signature and no server
record. Since v1.2.3 the SDK no longer accepts them blindly:

1. It probes the main API (2s timeout). Any HTTP response means there is no
   outage → `Valid=false`, `ClientOnly=true`, `Error="client_only_rejected_api_reachable"`.
2. Otherwise it probes the backup API (2s timeout). Any HTTP response → rejected
   the same way (the device should have received an `offline_` token).
3. Only if both are unreachable (network error / timeout) → `Valid=true`,
   `ClientOnly=true`, `Offline=true`.

Probe results are cached in-process: "reachable" for 30 seconds,
"unreachable" for 5 seconds, and concurrent validations share one probe per
endpoint, so an outage does not make every request wait for two timeouts.

For sensitive actions (login, payment) you can refuse client-only tokens even
during an outage:

```go
client.RejectClientOnly = true
// client_ / co_ -> Valid=false, Error=captchala.ErrClientOnlyPolicy ("client_only_rejected_by_policy")
```

Use `captchala.IsClientOnlyToken(token)` to detect these prefixes.

## Complete Example

```go
package main

import (
    "net/http"
    "os"

    "github.com/gin-gonic/gin"
    captchala "github.com/Captcha-La/captchala-go"
)

var captchaClient *captchala.Client

func init() {
    captchaClient = captchala.NewClient(
        os.Getenv("CAPTCHALA_APP_KEY"),
        os.Getenv("CAPTCHALA_APP_SECRET"),
    )
}

// CaptchaMiddleware validates captcha tokens
func CaptchaMiddleware() gin.HandlerFunc {
    return func(c *gin.Context) {
        token := c.PostForm("captcha_token")
        if token == "" {
            token = c.GetHeader("X-Captcha-Token")
        }

        if token == "" {
            c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
                "error": "missing_captcha_token",
            })
            return
        }

        result, _ := captchaClient.Validate(token)
        if !result.Valid {
            c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
                "error":   "captcha_failed",
                "message": result.Error,
            })
            return
        }

        // Pass validation info to handlers
        c.Set("captcha_offline", result.Offline)
        c.Set("captcha_client_only", result.ClientOnly)

        c.Next()
    }
}

func main() {
    r := gin.Default()

    r.POST("/login", CaptchaMiddleware(), func(c *gin.Context) {
        // Captcha passed, handle login
        c.JSON(http.StatusOK, gin.H{"message": "Login successful"})
    })

    r.Run(":8080")
}
```

## Testing

```bash
# Run tests
go test -v

# Integration tests (requires real credentials)
CAPTCHALA_APP_KEY=xxx CAPTCHALA_APP_SECRET=xxx go test -v

# Benchmarks
go test -bench=.
```

## License

MIT
