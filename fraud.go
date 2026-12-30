package captchala

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Recommendations of Risk.
const (
	Allow     = "allow"     // go ahead
	Challenge = "challenge" // ask for one more proof: a CAPTCHA, a code by SMS or e-mail, manual review
	Deny      = "deny"      // refuse the action
)

// RiskUser is your end user in a Risk request. All fields are optional.
type RiskUser struct {
	ID      string `json:"id,omitempty"`
	Email   string `json:"email,omitempty"`
	Phone   string `json:"phone,omitempty"`   // international format, or a local number together with Country
	Country string `json:"country,omitempty"` // two letters, for a Phone without a calling code
}

// RiskOptions are the optional parts of a Risk request.
type RiskOptions struct {
	IP     string   // the visitor's IP as your server sees it (recommended)
	Scene  string   // signup, login, reset_password, send_sms, send_email, checkout, coupon, comment or custom
	Device string   // your own ID of the device, for example from a first-party cookie
	User   RiskUser // your end user
}

// Agent describes an AI agent that acts for the visitor.
type Agent struct {
	Verified   bool   `json:"verified"`
	Kind       string `json:"kind"`
	Name       string `json:"name"` // empty when it is not known
	Confidence int    `json:"confidence"`
}

// RiskLimit is the limit of your own that was exceeded.
type RiskLimit struct {
	Scene string `json:"scene"`
	Per   string `json:"per"` // user, email, phone, device or ip
	Max   int64  `json:"max"`
	Hours int64  `json:"hours"`
}

// Awareness is the risk over time (only when you switched it on).
type Awareness struct {
	Score      int      `json:"score"`
	Level      string   `json:"level"` // low, medium or high
	Categories []string `json:"categories"`
}

// RiskToken tells about the token the page sent.
type RiskToken struct {
	Valid   bool   `json:"valid"`
	Error   string `json:"error"`    // missing, invalid, expired, already_used or action_mismatch
	IPMatch *bool  `json:"ip_match"` // nil when no IP was sent
}

// RiskResult is the answer of Risk.
type RiskResult struct {
	Recommendation  string     `json:"recommendation"` // Allow, Challenge or Deny
	Risk            *int       `json:"risk"`           // 0 to 100; nil when nothing is known (no valid token)
	Visitor         string     `json:"visitor"`        // human, bot, agent or unknown
	Agent           *Agent     `json:"agent"`
	Reasons         []string   `json:"reasons"`
	Action          string     `json:"action"`
	ChallengePassed bool       `json:"challenge_passed"`
	VerdictID       string     `json:"verdict_id"`
	EventID         string     `json:"event_id"` // pass it to Outcome
	Limit           *RiskLimit `json:"limit"`
	Awareness       *Awareness `json:"awareness"`
	Token           RiskToken  `json:"token"`
}

// Risk asks what to do with a key action such as a sign-up or an order. token
// comes from BotSignal.getToken(action) in the page and works once.
//
// An error means there was no answer (network, credentials, rate limit); what
// to do then is your decision:
//
//	recommendation := captchala.Allow // or Challenge, for payments
//	if r, err := client.Risk(token, "signup", captchala.RiskOptions{IP: ip}); err == nil {
//		recommendation = r.Recommendation
//	}
func (c *Client) Risk(token, action string, opts RiskOptions) (*RiskResult, error) {
	if action == "" {
		return nil, errors.New("action is required")
	}
	body := map[string]interface{}{"token": token, "action": action}
	for k, v := range map[string]string{"ip": opts.IP, "scene": opts.Scene, "device": opts.Device} {
		if v != "" {
			body[k] = v
		}
	}
	if opts.User != (RiskUser{}) {
		body["user"] = opts.User
	}
	var r RiskResult
	if err := c.fraud(RiskURL, body, &r); err != nil {
		return nil, err
	}
	if r.Recommendation != Allow && r.Recommendation != Challenge && r.Recommendation != Deny {
		return nil, errors.New("invalid_response")
	}
	return &r, nil
}

// Outcome reports what became of an action, which makes later answers better:
// succeeded, failed, confirmed, paid, refunded, chargeback, fraud or legitimate.
// eventID is RiskResult.EventID.
func (c *Client) Outcome(eventID, outcome string) error {
	if eventID == "" || outcome == "" {
		return errors.New("eventID and outcome are required")
	}
	return c.fraud(OutcomeURL, map[string]interface{}{"event_id": eventID, "outcome": outcome}, nil)
}

// UserOutcome marks an end user instead of one action: fraud or legitimate.
func (c *Client) UserOutcome(user RiskUser, outcome string) error {
	if user == (RiskUser{}) || outcome == "" {
		return errors.New("user and outcome are required")
	}
	return c.fraud(OutcomeURL, map[string]interface{}{"user": user, "outcome": outcome}, nil)
}

// EraseUser deletes everything stored about one end user in all your apps. It
// usually takes a few minutes.
func (c *Client) EraseUser(user RiskUser) error {
	if user.ID == "" && user.Email == "" && user.Phone == "" {
		return errors.New("user is required")
	}
	return c.fraud(EraseUserURL, map[string]interface{}{"user": user}, nil)
}

// fraud POSTs to a Fraud Prevention endpoint. These answer without the {code, msg, data} envelope.
func (c *Client) fraud(url string, body, out interface{}) error {
	if c.fraudURL != "" {
		url = c.fraudURL + url[len("https://verify.captcha.la"):]
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-Key", c.AppKey)
	req.Header.Set("X-App-Secret", c.AppSecret)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("http_%d", resp.StatusCode)
	}
	if out == nil {
		out = &struct{}{}
	}
	if json.Unmarshal(raw, out) != nil {
		return errors.New("invalid_response")
	}
	return nil
}
