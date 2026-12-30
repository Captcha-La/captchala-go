package captchala

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func fraudClient(t *testing.T, status int, answer string) (*Client, *string, *map[string]interface{}) {
	path, body := "", map[string]interface{}{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-App-Key") != "k" || r.Header.Get("X-App-Secret") != "s" {
			t.Error("credentials are not in the headers")
		}
		path = r.URL.Path
		for k := range body {
			delete(body, k)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	c := NewClient("k", "s")
	c.fraudURL = srv.URL
	return c, &path, &body
}

func TestRisk(t *testing.T) {
	c, path, body := fraudClient(t, 200, `{"recommendation":"challenge","risk":62,"visitor":"agent","agent":{"verified":false,"kind":"unknown","name":null,"confidence":85},"reasons":["network"],"action":"signup","challenge_passed":false,"verdict_id":"vd_1","event_id":"ev_1","limit":{"scene":"signup","per":"ip","max":5,"hours":1},"awareness":{"score":55,"level":"medium","categories":["account_takeover"]},"token":{"valid":true,"error":null,"ip_match":true}}`)
	r, err := c.Risk("at_x", "signup", RiskOptions{IP: "203.0.113.7", User: RiskUser{ID: "1042"}})
	if err != nil {
		t.Fatal(err)
	}
	if *path != "/v1/bot/risk" || (*body)["ip"] != "203.0.113.7" || (*body)["user"].(map[string]interface{})["id"] != "1042" {
		t.Fatalf("request %s %v", *path, *body)
	}
	if _, sent := (*body)["scene"]; sent {
		t.Error("an empty scene was sent")
	}
	if r.Recommendation != Challenge || *r.Risk != 62 || r.Agent.Confidence != 85 || r.EventID != "ev_1" || r.Limit.Max != 5 || r.Awareness.Level != "medium" || !*r.Token.IPMatch {
		t.Fatalf("answer %+v", r)
	}
}

func TestRiskWithoutToken(t *testing.T) {
	c, _, body := fraudClient(t, 200, `{"recommendation":"challenge","risk":null,"visitor":"unknown","agent":null,"reasons":[],"verdict_id":null,"limit":null,"awareness":null,"token":{"valid":false,"error":"missing","ip_match":null}}`)
	r, err := c.Risk("", "signup", RiskOptions{})
	if err != nil || r.Risk != nil || r.Token.Error != "missing" || r.Token.IPMatch != nil {
		t.Fatalf("%+v %v", r, err)
	}
	if _, sent := (*body)["user"]; sent {
		t.Error("an empty user was sent")
	}
}

func TestFraudFailures(t *testing.T) {
	for _, x := range []struct {
		status     int
		body, want string
	}{{403, `{"error":"not_enabled"}`, "not_enabled"}, {429, `{"error":"rate_limited"}`, "rate_limited"}, {502, `<html>`, "http_502"}, {200, `<html>`, "invalid_response"}, {200, `{}`, "invalid_response"}} {
		c, _, _ := fraudClient(t, x.status, x.body)
		if r, err := c.Risk("at_x", "login", RiskOptions{}); r != nil || err == nil || err.Error() != x.want {
			t.Errorf("%d %s: %v %v", x.status, x.body, r, err)
		}
	}
}

func TestOutcomeAndErase(t *testing.T) {
	c, path, body := fraudClient(t, 200, `{"ok":true}`)
	if err := c.Outcome("ev_1", "failed"); err != nil || *path != "/v1/bot/outcome" || (*body)["event_id"] != "ev_1" || (*body)["outcome"] != "failed" {
		t.Fatal(err, *path, *body)
	}
	if err := c.UserOutcome(RiskUser{Email: "a@example.com"}, "fraud"); err != nil || (*body)["event_id"] != nil || (*body)["user"] == nil {
		t.Fatal(err, *body)
	}
	if err := c.EraseUser(RiskUser{ID: "1042"}); err != nil || *path != "/v1/bot/user/erase" {
		t.Fatal(err, *path)
	}
	if c.Outcome("", "failed") == nil || c.EraseUser(RiskUser{Country: "US"}) == nil {
		t.Error("missing values were accepted")
	}
}
