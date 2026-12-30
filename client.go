// Package captchala provides a server-side SDK for validating Captcha tokens.
//
// Usage:
//
//	import captchala "github.com/Captcha-La/captchala-go"
//
//	client := captchala.NewClient("your_app_key", "your_app_secret")
//	result, err := client.Validate(token)
//	if err != nil {
//	    // handle error
//	}
//	if result.Valid {
//	    // verification passed
//	}
package captchala

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// MainAPIURL is the primary API endpoint for pt_ tokens
	MainAPIURL = "https://verify.captcha.la/v1/validate"
	// BackupAPIURL is the backup API endpoint for offline_ tokens
	BackupAPIURL = "https://fallbackapiv1.captchala.com/api/validate"
	// IssueAPIURL mints a one-time server_token (sct_) — POST /v1/server/challenge/issue
	IssueAPIURL = "https://verify.captcha.la/v1/server/challenge/issue"
	// ModerationCheckURL multi-modal content moderation — POST /v1/moderation/check
	ModerationCheckURL = "https://verify.captcha.la/v1/moderation/check"
	// ModerationTextURL plain-text moderation — POST /v1/moderation/text
	ModerationTextURL = "https://verify.captcha.la/v1/moderation/text"
	// RiskURL asks what to do with a key action — POST /v1/bot/risk
	RiskURL = "https://verify.captcha.la/v1/bot/risk"
	// OutcomeURL reports what became of an action — POST /v1/bot/outcome
	OutcomeURL = "https://verify.captcha.la/v1/bot/outcome"
	// EraseUserURL deletes what is stored about one end user — POST /v1/bot/user/erase
	EraseUserURL = "https://verify.captcha.la/v1/bot/user/erase"

	// Token prefixes
	PrefixMain    = "pt_"      // Main API token prefix
	PrefixOffline = "offline_" // Backup/offline token prefix
	PrefixClient  = "client_"  // Client-only token prefix (native SDKs)
	// PrefixClientWeb is the client-only placeholder minted by the web SDK.
	// It is handled exactly like PrefixClient.
	PrefixClientWeb = "co_"
	// PrefixDegraded marks a token issued under service degradation
	// (e.g. quota exhausted). It is validated by the main API and reported
	// via ValidateResult.Degraded.
	PrefixDegraded = "dg_"

	// ErrClientOnlyRejected is the ValidateResult.Error value returned when a
	// client-only token (client_ / co_) is submitted while the Captchala API
	// is reachable, i.e. there is no outage that could justify it.
	ErrClientOnlyRejected = "client_only_rejected_api_reachable"

	// ErrClientOnlyPolicy is the ValidateResult.Error value returned for a
	// client-only token when Client.RejectClientOnly is set.
	ErrClientOnlyPolicy = "client_only_rejected_by_policy"
)

// maxResponseBytes caps how much of an API response body is read.
const maxResponseBytes = 1 << 20 // 1 MiB

// Reachability probe settings for client-only tokens. Package-level so tests
// can shorten them; not part of the public API.
var (
	probeTimeout  = 2 * time.Second
	probeCacheTTL = 30 * time.Second
	// probeUnreachableTTL caches "unreachable" briefly: long enough that an
	// outage does not make every request wait for two probe timeouts, short
	// enough that a network blip does not keep accepting client-only tokens.
	probeUnreachableTTL = 5 * time.Second
)

type probeEntry struct {
	reachable bool
	until     time.Time
}

// reachabilityCache remembers, per endpoint URL, the last probe result until
// it expires (probeCacheTTL when reachable, probeUnreachableTTL otherwise).
var reachabilityCache = struct {
	sync.Mutex
	m map[string]probeEntry
}{m: map[string]probeEntry{}}

// probeFlight makes probing single-flight per URL: concurrent validations of
// client-only tokens wait for the one probe in progress instead of each
// opening its own connection.
type probeCall struct {
	done      chan struct{}
	reachable bool
}

var probeFlight = struct {
	sync.Mutex
	m map[string]*probeCall
}{m: map[string]*probeCall{}}

// Client is the Captchala SDK client
type Client struct {
	AppKey    string
	AppSecret string
	Timeout   time.Duration
	// Deprecated: has no effect. Requests always go to the CaptchaLa API endpoints.
	BaseURL string
	// Deprecated: has no effect. Requests always go to the CaptchaLa API endpoints.
	BackupURL string
	// Deprecated: has no effect. Requests always go to the CaptchaLa API endpoints.
	IssueURL string
	// Deprecated: has no effect. Requests always go to the CaptchaLa API endpoints.
	ModerationCheckURLStr string
	// Deprecated: has no effect. Requests always go to the CaptchaLa API endpoints.
	ModerationTextURLStr string
	// RejectClientOnly, when true, rejects client-only tokens (client_ / co_)
	// without probing, even during an outage (Error = ErrClientOnlyPolicy).
	// Use it for actions that should fail closed, such as login or payment.
	RejectClientOnly bool
	client           *http.Client
	// Endpoint overrides for this package's tests only.
	baseURL, backupURL, issueURL, moderationCheckURL, moderationTextURL, fraudURL string
}

// ValidateResult contains the validation result
type ValidateResult struct {
	// Valid indicates if the token is valid
	Valid bool `json:"valid"`
	// Offline indicates if this was an offline verification
	Offline bool `json:"offline"`
	// ClientOnly indicates if this is a client-only token (cannot be verified server-side)
	ClientOnly bool `json:"client_only"`
	// ChallengeID is the challenge identifier
	ChallengeID string `json:"challenge_id,omitempty"`
	// Action is the business action associated with the token
	Action string `json:"action,omitempty"`
	// UID is the user ID bound via bind_uid at server_token issuance time.
	// Use this to verify the pass_token was issued for the expected user.
	UID string `json:"uid,omitempty"`
	// Binding is the end-user identity bound when the server_token was issued
	// (nil when nothing was bound; fields that were not bound are empty).
	Binding *Identity `json:"binding,omitempty"`
	// BindingMatch has one entry ("uid", "account", "email", "phone") per field
	// sent both at issue and at validate. A mismatch does not make Valid false;
	// see BindingMismatch.
	BindingMatch map[string]bool `json:"binding_match,omitempty"`
	// Error contains the error message if validation failed
	Error string `json:"error,omitempty"`
	// Warning contains warning message (e.g., for client-only tokens)
	Warning string `json:"warning,omitempty"`
	// Degraded indicates a dg_ token issued under service degradation
	// (e.g. the app's quota is exhausted). Valid is ALWAYS false for degraded
	// tokens (secure default); whether to accept the request is YOUR decision:
	//
	//	if result.Valid || result.Degraded { /* allow */ }
	Degraded bool `json:"degraded,omitempty"`
	// DegradedReason is the degradation cause, e.g. "quota_exhausted"
	DegradedReason string `json:"degraded_reason,omitempty"`
	// CaptchaArgs is the solve-context echo (Geetest-style). All fields are
	// informational and MUST NOT be used for the pass/fail decision.
	CaptchaArgs CaptchaArgs `json:"captcha_args"`
}

// BindingMismatch reports whether the token was issued for another user than
// the one sent at validate. Valid stays true; reject the request yourself if it
// matters.
func (r *ValidateResult) BindingMismatch() bool {
	for _, same := range r.BindingMatch {
		if !same {
			return true
		}
	}
	return false
}

// Identity is your end user as your server knows them. All fields are optional;
// send only what you need. Never pass values reported by the browser or app.
type Identity struct {
	UID     string `json:"uid,omitempty"`     // your internal user ID (max 128 bytes)
	Account string `json:"account,omitempty"` // login name the user typed
	Email   string `json:"email,omitempty"`
	Phone   string `json:"phone,omitempty"` // with country code, e.g. +8613800138000
	Scene   string `json:"scene,omitempty"` // login, register, sms, payment or default
}

// CaptchaArgs is the solve-time context the platform recorded, echoed back on
// validate (comparable to Geetest captcha_args). Informational only — never
// gate pass/fail on these. Fixed shape: every field is always present in the
// response, empty/zero when unknown.
type CaptchaArgs struct {
	// Platform: web / android / ios / flutter / windows / ...
	Platform string `json:"platform"`
	// UserIP recorded at solve time (informational).
	UserIP string `json:"user_ip"`
	// Referer is the web page URL the challenge was solved on (web only).
	Referer string `json:"referer"`
	// Pkg is the native app package / bundle id (native flows only).
	Pkg string `json:"pkg"`
	// SolvedAt is the solve completion time (unix seconds), 0 when unknown.
	SolvedAt int64 `json:"solved_at"`
	// RiskScore is the solve-time risk score (0-100, higher = riskier;
	// reCAPTCHA v3 score style). Informational — for your own secondary risk
	// decisions, not a pass/fail gate.
	RiskScore int64 `json:"risk_score"`
}

type apiResponse struct {
	Code    int                    `json:"code"`
	Message string                 `json:"msg"`
	Data    map[string]interface{} `json:"data"`
}

type validateRequest struct {
	PassToken string `json:"pass_token"`
	KeepToken bool   `json:"keep_token"`
	// ClientIP is optional but recommended (omitempty): the end-user's IP from
	// your inbound request, used for additional risk checks. Safe to omit.
	ClientIP string `json:"client_ip,omitempty"`

	BindUID     string `json:"bind_uid,omitempty"`
	BindAccount string `json:"bind_account,omitempty"`
	BindEmail   string `json:"bind_email,omitempty"`
	BindPhone   string `json:"bind_phone,omitempty"`
	Scene       string `json:"scene,omitempty"`
}

// NewClient creates a new Captchala client with default timeout (5 seconds)
func NewClient(appKey, appSecret string) *Client {
	return NewClientWithTimeout(appKey, appSecret, 5*time.Second)
}

// NewClientWithTimeout creates a new Captchala client with custom timeout
func NewClientWithTimeout(appKey, appSecret string, timeout time.Duration) *Client {
	return &Client{
		AppKey:    appKey,
		AppSecret: appSecret,
		Timeout:   timeout,
		client:    &http.Client{Timeout: timeout},
	}
}

// Validate validates a captcha token and consumes it
func (c *Client) Validate(token string) (*ValidateResult, error) {
	return c.validateInternal(token, ValidateOptions{})
}

// ValidateWithOptions validates a captcha token with options.
// If keepToken is true, the token will not be consumed and can be validated again.
func (c *Client) ValidateWithOptions(token string, keepToken bool) (*ValidateResult, error) {
	return c.validateInternal(token, ValidateOptions{KeepToken: keepToken})
}

// ValidateWithClientIP validates a token and forwards the end-user IP.
//
// The IP is optional but recommended — pass the end-user's IP from your
// inbound request; it is used for additional risk checks. Otherwise use
// Validate / ValidateWithOptions.
func (c *Client) ValidateWithClientIP(token string, keepToken bool, clientIP string) (*ValidateResult, error) {
	return c.validateInternal(token, ValidateOptions{KeepToken: keepToken, ClientIP: clientIP})
}

// ValidateOptions are optional knobs for ValidateWith.
type ValidateOptions struct {
	KeepToken bool     // the token is not consumed and can be validated again
	ClientIP  string   // end-user IP from your inbound request (recommended)
	Identity  Identity // your end user; compared with the identity bound at issue
}

// ValidateWith validates a token with all options, including the end-user
// identity (user ID, login name, e-mail, phone, scene).
func (c *Client) ValidateWith(token string, opts ValidateOptions) (*ValidateResult, error) {
	return c.validateInternal(token, opts)
}

// validateInternal performs the actual token validation.
// opts.ClientIP is optional; when non-empty it is included in the request body
// so the backend can perform bind_ip verification.
func (c *Client) validateInternal(token string, opts ValidateOptions) (*ValidateResult, error) {
	// Handle empty token
	if token == "" {
		return &ValidateResult{
			Valid: false,
			Error: "empty_token",
		}, errors.New("empty token")
	}

	// Client-only placeholders (client_ from native SDKs, co_ from the web
	// SDK) are minted on the device only when BOTH the main API and the
	// backup service were unreachable. They carry no signature and no server
	// record, so they are accepted only if this server cannot reach either
	// endpoint either (a genuine total outage). Otherwise they are rejected.
	if IsClientOnlyToken(token) {
		return c.validateClientOnly()
	}

	// Select API based on token prefix
	var apiURL string
	var isOffline bool

	if strings.HasPrefix(token, PrefixOffline) {
		// offline_ prefix -> use backup API
		apiURL = c.backupURL
		if apiURL == "" {
			apiURL = BackupAPIURL
		}
		isOffline = true
	} else {
		// pt_ prefix or any other -> use main API
		apiURL = c.baseURL
		if apiURL == "" {
			apiURL = MainAPIURL
		}
		isOffline = false
	}

	// Make request. clientIP is optional (omitempty): pass it if you want it
	// recorded, or leave it empty. Either way the dashboard does not gate
	// pass/fail on a caller IP (see validateRequest.ClientIP).
	reqBody := validateRequest{
		PassToken: token,
		KeepToken: opts.KeepToken,
		ClientIP:  opts.ClientIP,

		BindUID:     opts.Identity.UID,
		BindAccount: opts.Identity.Account,
		BindEmail:   opts.Identity.Email,
		BindPhone:   opts.Identity.Phone,
		Scene:       opts.Identity.Scene,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return &ValidateResult{Valid: false, Offline: isOffline, Error: "request_failed"}, err
	}

	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(jsonBody))
	if err != nil {
		return &ValidateResult{Valid: false, Offline: isOffline, Error: "request_failed"}, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-Key", c.AppKey)
	req.Header.Set("X-App-Secret", c.AppSecret)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return &ValidateResult{
			Valid:   false,
			Offline: isOffline,
			Error:   "request_failed",
		}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return &ValidateResult{
			Valid:   false,
			Offline: isOffline,
			Error:   "request_failed",
		}, err
	}

	var apiResp apiResponse
	if err := json.Unmarshal(body, &apiResp); err != nil {
		errCode := "invalid_response"
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			errCode = fmt.Sprintf("http_%d", resp.StatusCode)
		}
		return &ValidateResult{
			Valid:   false,
			Offline: isOffline,
			Error:   errCode,
		}, fmt.Errorf("%s: %w", errCode, err)
	}
	httpOK := resp.StatusCode >= 200 && resp.StatusCode <= 299

	// Parse response. A success is only honoured on a 2xx status.
	if apiResp.Code == 0 && httpOK {
		valid := false
		if v, ok := apiResp.Data["valid"].(bool); ok {
			valid = v
		} else if v, ok := apiResp.Data["ok"].(bool); ok {
			valid = v
		}

		if valid {
			result := &ValidateResult{
				Valid:   true,
				Offline: isOffline,
			}
			if cid, ok := apiResp.Data["challenge_id"].(string); ok {
				result.ChallengeID = cid
			}
			if action, ok := apiResp.Data["action"].(string); ok {
				result.Action = action
			}
			if uid, ok := apiResp.Data["uid"].(string); ok {
				result.UID = uid
			}
			if b, ok := apiResp.Data["binding"].(map[string]interface{}); ok {
				str := func(k string) string { v, _ := b[k].(string); return v }
				id := Identity{UID: str("uid"), Account: str("account"), Email: str("email"), Phone: str("phone"), Scene: str("scene")}
				if id != (Identity{}) {
					result.Binding = &id
				}
			}
			if m, ok := apiResp.Data["binding_match"].(map[string]interface{}); ok {
				for k, v := range m {
					if same, ok := v.(bool); ok {
						if result.BindingMatch == nil {
							result.BindingMatch = map[string]bool{}
						}
						result.BindingMatch[k] = same
					}
				}
			}
			// captcha_args: solve-context echo (informational only).
			if ca, ok := apiResp.Data["captcha_args"].(map[string]interface{}); ok {
				if v, ok := ca["platform"].(string); ok {
					result.CaptchaArgs.Platform = v
				}
				if v, ok := ca["user_ip"].(string); ok {
					result.CaptchaArgs.UserIP = v
				}
				if v, ok := ca["referer"].(string); ok {
					result.CaptchaArgs.Referer = v
				}
				if v, ok := ca["pkg"].(string); ok {
					result.CaptchaArgs.Pkg = v
				}
				if v, ok := ca["solved_at"].(float64); ok {
					result.CaptchaArgs.SolvedAt = int64(v)
				}
				if v, ok := ca["risk_score"].(float64); ok {
					result.CaptchaArgs.RiskScore = int64(v)
				}
			}
			return result, nil
		}
	}

	// Degraded token (dg_ prefix): issued when the app's quota is exhausted so
	// end-user flows are not interrupted. Valid stays false; integrator decides.
	if degraded, ok := apiResp.Data["degraded"].(bool); ok && degraded {
		result := &ValidateResult{
			Valid:          false,
			Offline:        isOffline,
			Degraded:       true,
			DegradedReason: "quota_exhausted",
		}
		if reason, ok := apiResp.Data["reason"].(string); ok && reason != "" {
			result.DegradedReason = reason
		}
		return result, nil
	}

	// Validation failed
	errMsg := "unknown_error"
	if e, ok := apiResp.Data["error"].(string); ok {
		errMsg = e
	} else if apiResp.Message != "" {
		errMsg = apiResp.Message
	}

	if errMsg == "unknown_error" && !httpOK {
		errMsg = fmt.Sprintf("http_%d", resp.StatusCode)
	}

	return &ValidateResult{
		Valid:   false,
		Offline: isOffline,
		Error:   errMsg,
	}, errors.New(errMsg)
}

// IsClientOnlyToken reports whether token is a device-minted client-only
// placeholder (client_ or co_ prefix).
func IsClientOnlyToken(token string) bool {
	return strings.HasPrefix(token, PrefixClient) || strings.HasPrefix(token, PrefixClientWeb)
}

// validateClientOnly decides a client-only token by probing reachability:
// main API reachable -> reject; else backup reachable -> reject (the device
// should have obtained an offline_ token); both unreachable -> accept.
func (c *Client) validateClientOnly() (*ValidateResult, error) {
	if c.RejectClientOnly {
		return &ValidateResult{
			Valid:      false,
			Offline:    true,
			ClientOnly: true,
			Error:      ErrClientOnlyPolicy,
			Warning:    "Client-only token rejected: client-only tokens are disabled for this client",
		}, errors.New(ErrClientOnlyPolicy)
	}
	mainURL := c.baseURL
	if mainURL == "" {
		mainURL = MainAPIURL
	}
	if c.probeReachable(mainURL) {
		return &ValidateResult{
			Valid:      false,
			Offline:    true,
			ClientOnly: true,
			Error:      ErrClientOnlyRejected,
			Warning:    "Client-only token rejected: main API is reachable",
		}, errors.New(ErrClientOnlyRejected)
	}
	backupURL := c.backupURL
	if backupURL == "" {
		backupURL = BackupAPIURL
	}
	if c.probeReachable(backupURL) {
		return &ValidateResult{
			Valid:      false,
			Offline:    true,
			ClientOnly: true,
			Error:      ErrClientOnlyRejected,
			Warning:    "Client-only token rejected: backup API is reachable",
		}, errors.New(ErrClientOnlyRejected)
	}
	return &ValidateResult{
		Valid:      true,
		Offline:    true,
		ClientOnly: true,
		Warning:    "Client-only token accepted: Captchala API unreachable, token cannot be verified server-side",
	}, nil
}

// probeReachable reports whether url answers with ANY HTTP response within
// probeTimeout. Transport errors and timeouts mean unreachable. Results are
// cached (probeCacheTTL / probeUnreachableTTL) and probing is single-flight
// per URL.
func (c *Client) probeReachable(url string) bool {
	reachabilityCache.Lock()
	e, ok := reachabilityCache.m[url]
	reachabilityCache.Unlock()
	if ok && time.Now().Before(e.until) {
		return e.reachable
	}

	probeFlight.Lock()
	if call, busy := probeFlight.m[url]; busy {
		probeFlight.Unlock()
		<-call.done
		return call.reachable
	}
	call := &probeCall{done: make(chan struct{})}
	probeFlight.m[url] = call
	probeFlight.Unlock()

	call.reachable = c.doProbe(url)
	ttl := probeUnreachableTTL
	if call.reachable {
		ttl = probeCacheTTL
	}
	reachabilityCache.Lock()
	reachabilityCache.m[url] = probeEntry{reachable: call.reachable, until: time.Now().Add(ttl)}
	reachabilityCache.Unlock()

	probeFlight.Lock()
	delete(probeFlight.m, url)
	probeFlight.Unlock()
	close(call.done)
	return call.reachable
}

func (c *Client) doProbe(url string) bool {
	req, err := http.NewRequest("POST", url, bytes.NewBufferString(`{"pass_token":"","keep_token":true}`))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-Key", c.AppKey)
	req.Header.Set("X-App-Secret", c.AppSecret)

	probe := &http.Client{Timeout: probeTimeout}
	if base := c.httpClient(); base.Transport != nil {
		probe.Transport = base.Transport
	}
	resp, err := probe.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
	resp.Body.Close()
	return true
}

// httpClient returns the configured HTTP client, falling back to a default
// one for Clients built as struct literals instead of via NewClient.
func (c *Client) httpClient() *http.Client {
	if c.client != nil {
		return c.client
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &http.Client{Timeout: timeout}
}

// IssueResult contains the server_token issuance result.
type IssueResult struct {
	OK        bool   `json:"ok"`
	Token     string `json:"token,omitempty"`      // sct_<hex>; pass to browser SDK as serverToken
	ExpiresIn int    `json:"expires_in,omitempty"` // seconds
	IssuedAt  int64  `json:"issued_at,omitempty"`  // unix seconds
	Error     string `json:"error,omitempty"`
	Message   string `json:"message,omitempty"`
}

// IssueOptions are optional knobs for IssueServerTokenWithOptions.
type IssueOptions struct {
	BindingIP string // End-user IP — backend rejects token if a different IP redeems it
	TTL       int    // Lifetime in seconds; server enforces a hard upper bound
	MaxUses   int    // SDK retry budget; verification is still single-pass
	BindUID   string // User ID to bind; pair with ValidateResult.UID on verify side

	BindAccount string // login name the user typed
	BindEmail   string // e-mail address
	BindPhone   string // phone number with country code, e.g. +8613800138000
	Scene       string // login, register, sms, payment or default
}

// IssueServerToken mints a one-time server_token for the given action.
// Hand the returned sct_ token to the browser SDK via the serverToken prop.
func (c *Client) IssueServerToken(action string) (*IssueResult, error) {
	return c.IssueServerTokenWithOptions(action, IssueOptions{})
}

// IssueServerTokenWithOptions is the same as IssueServerToken but lets you
// bind the token to an IP / UID and override TTL / max_uses.
func (c *Client) IssueServerTokenWithOptions(action string, opts IssueOptions) (*IssueResult, error) {
	if action == "" {
		return &IssueResult{OK: false, Error: "invalid_action", Message: "action is required"}, errors.New("invalid_action")
	}
	body := map[string]interface{}{"action": action}
	if opts.BindingIP != "" {
		// Wire name is bind_ip (as in the API docs); the server still accepts binding_ip.
		body["bind_ip"] = opts.BindingIP
	}
	if opts.TTL > 0 {
		body["ttl"] = opts.TTL
	}
	if opts.MaxUses > 0 {
		body["max_uses"] = opts.MaxUses
	}
	for k, v := range map[string]string{
		"bind_uid": opts.BindUID, "bind_account": opts.BindAccount, "bind_email": opts.BindEmail,
		"bind_phone": opts.BindPhone, "scene": opts.Scene,
	} {
		if v != "" {
			body[k] = v
		}
	}

	url := c.issueURL
	if url == "" {
		url = IssueAPIURL
	}
	resp, err := c.requestJSON(url, body)
	if err != nil {
		return &IssueResult{OK: false, Error: "request_failed", Message: err.Error()}, err
	}
	if resp.Code == 0 {
		if tok, ok := resp.Data["server_token"].(string); ok && tok != "" {
			r := &IssueResult{OK: true, Token: tok}
			if v, ok := resp.Data["expires_in"].(float64); ok {
				r.ExpiresIn = int(v)
			}
			if v, ok := resp.Data["issued_at"].(float64); ok {
				r.IssuedAt = int64(v)
			}
			return r, nil
		}
	}
	errCode := "unknown_error"
	if e, ok := resp.Data["error"].(string); ok {
		errCode = e
	} else if resp.Message != "" {
		errCode = resp.Message
	}
	return &IssueResult{OK: false, Error: errCode, Message: resp.Message}, errors.New(errCode)
}

// ModerationItem is one entry in a multi-modal moderation request.
// Use either Text (with Type="text") or ImageURL (with Type="image_url").
type ModerationItem struct {
	Type     string         `json:"type"` // "text" or "image_url"
	Text     string         `json:"text,omitempty"`
	ImageURL map[string]any `json:"image_url,omitempty"` // {"url": "https://..."}
}

// TextItem returns a {type:text, text} item ready for ModerationCheck input.
func TextItem(text string) ModerationItem {
	return ModerationItem{Type: "text", Text: text}
}

// ImageURLItem returns a {type:image_url, image_url:{url}} item.
func ImageURLItem(url string) ModerationItem {
	return ModerationItem{Type: "image_url", ImageURL: map[string]any{"url": url}}
}

// ModerationResult contains the moderation verdict.
type ModerationResult struct {
	OK          bool            `json:"ok"`
	Flagged     bool            `json:"flagged"`
	Categories  map[string]bool `json:"categories,omitempty"`   // category name → tripped
	ContentType string          `json:"content_type,omitempty"` // "text" / "image" / "mixed"
	Raw         map[string]any  `json:"raw,omitempty"`          // full upstream payload
	Error       string          `json:"error,omitempty"`
	Message     string          `json:"message,omitempty"`
}

// HasCategory reports true if any of the named categories tripped.
func (r *ModerationResult) HasCategory(names ...string) bool {
	for _, n := range names {
		if r.Categories[n] {
			return true
		}
	}
	return false
}

// ModerationCheck does multi-modal content moderation. Pass a slice of
// ModerationItem (text and/or image_url entries). userID is optional.
func (c *Client) ModerationCheck(input []ModerationItem, userID string) (*ModerationResult, error) {
	if len(input) == 0 {
		return &ModerationResult{OK: false, Error: "empty_input", Message: "input is required"}, errors.New("empty_input")
	}
	body := map[string]interface{}{
		"app_key":    c.AppKey,
		"app_secret": c.AppSecret,
		"input":      input,
	}
	if userID != "" {
		body["user_id"] = userID
	}
	url := c.moderationCheckURL
	if url == "" {
		url = ModerationCheckURL
	}
	return c.parseModeration(c.requestJSON(url, body))
}

// ModerationText is a convenience wrapper for plain-text moderation.
func (c *Client) ModerationText(text, userID string) (*ModerationResult, error) {
	if text == "" {
		return &ModerationResult{OK: false, Error: "empty_text", Message: "text is required"}, errors.New("empty_text")
	}
	body := map[string]interface{}{
		"app_key":    c.AppKey,
		"app_secret": c.AppSecret,
		"text":       text,
	}
	if userID != "" {
		body["user_id"] = userID
	}
	url := c.moderationTextURL
	if url == "" {
		url = ModerationTextURL
	}
	return c.parseModeration(c.requestJSON(url, body))
}

func (c *Client) parseModeration(resp *apiResponse, err error) (*ModerationResult, error) {
	if err != nil {
		return &ModerationResult{OK: false, Error: "request_failed", Message: err.Error()}, err
	}
	if resp.Code == 0 {
		r := &ModerationResult{OK: true, Raw: resp.Data}
		if v, ok := resp.Data["flagged"].(bool); ok {
			r.Flagged = v
		}
		if v, ok := resp.Data["content_type"].(string); ok {
			r.ContentType = v
		}
		if v, ok := resp.Data["categories"].(map[string]any); ok {
			r.Categories = make(map[string]bool, len(v))
			for k, val := range v {
				if b, ok := val.(bool); ok {
					r.Categories[k] = b
				}
			}
		}
		return r, nil
	}
	errCode := "unknown_error"
	if e, ok := resp.Data["error"].(string); ok {
		errCode = e
	} else if resp.Message != "" {
		errCode = resp.Message
	}
	return &ModerationResult{OK: false, Error: errCode, Message: resp.Message}, errors.New(errCode)
}

// requestJSON does the shared POST-JSON-with-headers dance and decodes
// the standard {code, msg, data} envelope.
func (c *Client) requestJSON(url string, body interface{}) (*apiResponse, error) {
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-Key", c.AppKey)
	req.Header.Set("X-App-Secret", c.AppSecret)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	var out apiResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, fmt.Errorf("http_%d: %w", resp.StatusCode, err)
		}
		return nil, err
	}
	if out.Code == 0 && (resp.StatusCode < 200 || resp.StatusCode > 299) {
		// Never treat a non-2xx response as success.
		out.Code = -1
		if out.Message == "" {
			out.Message = fmt.Sprintf("http_%d", resp.StatusCode)
		}
	}
	return &out, nil
}
