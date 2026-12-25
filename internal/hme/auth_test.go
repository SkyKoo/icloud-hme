package hme

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// 嵌入真实客户端以保留 Cookie jar，仅替换 HTTP 传输，不访问 Apple。
type loginHTTPStub struct {
	tls_client.HttpClient
	respond func(*http.Request) (*http.Response, error)
}

func (s *loginHTTPStub) Do(r *http.Request) (*http.Response, error) { return s.respond(r) }
func authResponse(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

func TestLoginFailureStages(t *testing.T) {
	cases := []struct {
		name      string
		stage     LoginStage
		status    int
		body      string
		otp       bool
		kind      LoginFailure
		appleCode string
	}{
		{"start forbidden", LoginStart, 403, "private-cookie", false, LoginRejected, ""},
		{"federate unauthorized", LoginFederate, 401, "private-account", false, LoginRejected, ""},
		{"challenge forbidden", LoginPassword, 403, "private-response", false, LoginRejected, ""},
		{"challenge rejected with apple code", LoginPassword, 400, `{"iteration":0,"serviceErrors":[{"code":"-900007","message":"private-detail"}]}`, false, LoginRejected, "-900007"},
		{"challenge HTML", LoginPassword, 200, "<html>private-token</html>", false, LoginInvalidResponse, ""},
		{"challenge missing fields", LoginPassword, 200, `{}`, false, LoginInvalidResponse, ""},
		{"password rejected", LoginComplete, 401, "private-password", false, LoginRejected, ""},
		{"terms", LoginComplete, 412, "private-response", false, LoginTermsRequired, ""},
		{"OTP needed", LoginComplete, 409, "private-response", false, LoginOTPRequired, ""},
		{"OTP wrong", LoginOTP, 400, "private-otp", true, LoginOTPInvalid, ""},
		{"OTP throttled", LoginOTP, 429, "private-otp", true, LoginRateLimited, ""},
		{"trust unavailable", LoginTrust, 503, "private-token", false, LoginUnavailable, ""},
		{"session rejected", LoginWebSession, 421, "private-token", false, LoginRejected, ""},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			c, err := NewClient(nil, "icloud.com", "", false)
			if err != nil {
				t.Fatal(err)
			}
			reached := false
			c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(r *http.Request) (*http.Response, error) {
				var stage LoginStage
				status, body := 200, `{}`
				switch {
				case strings.Contains(r.URL.Path, "authorize/signin"):
					stage = LoginStart
				case r.URL.Path == "/appleauth/auth/federate":
					stage = LoginFederate
				case r.URL.Path == "/appleauth/auth/signin/init":
					stage = LoginPassword
					body = `{"iteration":2,"salt":"c2FsdA==","b":"Ag==","c":"server-challenge","protocol":"s2k"}`
				case r.URL.Path == "/appleauth/auth/signin/complete":
					stage = LoginComplete
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					if payload["c"] != "server-challenge" {
						t.Fatalf("wrong authentication challenge: %v", payload["c"])
					}
					if tt.otp {
						status = 409
					}
				case r.URL.Path == "/appleauth/auth":
					body = `{}`
				case strings.Contains(r.URL.Path, "verify/trusteddevice"):
					stage = LoginOTP
					status = 204
				case r.URL.Path == "/appleauth/auth/2sv/trust":
					stage = LoginTrust
					status = 204
				case r.URL.Path == "/setup/ws/1/accountLogin":
					stage = LoginWebSession
				default:
					t.Fatalf("unexpected request %s", r.URL.Path)
				}
				if stage == tt.stage {
					reached = true
					status = tt.status
					body = tt.body
				}
				resp := authResponse(r, status, body)
				if r.URL.Path == "/appleauth/auth/signin/complete" && status == 200 {
					resp.Header.Set("X-Apple-Session-Token", "synthetic-session-token")
				}
				return resp, nil
			}}
			var otp OTPProvider
			if tt.otp {
				otp = func() (string, error) { return "123456", nil }
			}
			err = c.Login("test@example.com", "private-password", otp)
			var got *LoginError
			if !reached || !errors.As(err, &got) {
				t.Fatalf("no staged failure: reached=%v err=%v", reached, err)
			}
			stage := tt.stage
			if tt.kind == LoginOTPRequired {
				stage = LoginOTP
			}
			status := tt.status
			if tt.kind == LoginInvalidResponse {
				status = 0
			}
			if got.Stage != stage || got.Kind != tt.kind || got.Status != status || got.AppleCode != tt.appleCode {
				t.Fatalf("wrong diagnostic: %v (want appleCode=%q)", got, tt.appleCode)
			}
			if strings.Contains(got.Error(), "private-") || strings.Contains(got.Error(), "test@example.com") {
				t.Fatal("diagnostic leaked sensitive data")
			}
		})
	}
}

func TestLoginChallengeRoundTrip(t *testing.T) {
	c, err := NewClient(nil, "icloud.com", "", false)
	if err != nil {
		t.Fatal(err)
	}
	sawChallenge := false
	c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(r *http.Request) (*http.Response, error) {
		status, body := 200, `{}`
		switch r.URL.Path {
		case "/appleauth/auth/signin/init":
			body = `{"iteration":2,"salt":"c2FsdA==","b":"Ag==","c":"server-challenge","protocol":"s2k"}`
		case "/appleauth/auth/signin/complete":
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			sawChallenge = payload["c"] == "server-challenge"
		case "/appleauth/auth/2sv/trust":
			status = 204
		case "/setup/ws/1/accountLogin":
			body = `{"dsInfo":{"dsid":"123"}}`
			u, _ := url.Parse(c.Origin())
			c.httpc.SetCookies(u, []*http.Cookie{{Name: "X-APPLE-WEBAUTH-TOKEN", Value: "synthetic-token", Path: "/"}})
		}
		resp := authResponse(r, status, body)
		if r.URL.Path == "/appleauth/auth/signin/complete" && status == 200 {
			resp.Header.Set("X-Apple-Session-Token", "synthetic-session-token")
		}
		return resp, nil
	}}
	if err := c.Login("test@example.com", "synthetic-password", nil); err != nil {
		t.Fatal(err)
	}
	if !sawChallenge || c.Cookies["X-APPLE-WEBAUTH-TOKEN"] != "synthetic-token" {
		t.Fatal("challenge or cookie handoff failed")
	}
}

func TestLoginTransportErrorIsSanitized(t *testing.T) {
	c, err := NewClient(nil, "icloud.com", "", false)
	if err != nil {
		t.Fatal(err)
	}
	c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("private-password https://user:private-proxy@example.com/?token=private-token")
	}}
	err = c.Login("private-account@example.com", "private-password", nil)
	var got *LoginError
	if !errors.As(err, &got) || got.Stage != LoginStart || got.Kind != LoginUnavailable || strings.Contains(err.Error(), "private-") {
		t.Fatalf("unsafe error: %v", err)
	}
}

func TestVerboseRequestDoesNotExposeSecrets(t *testing.T) {
	c, err := NewClient(map[string]string{"X-APPLE-WEBAUTH-TOKEN": "private-cookie"}, "icloud.com", "", true)
	if err != nil {
		t.Fatal(err)
	}
	c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(r *http.Request) (*http.Response, error) {
		return authResponse(r, 401, `{"secret":"private-response"}`), nil
	}}
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { os.Stdout = old; r.Close(); w.Close() }()
	os.Stdout = w
	_, requestErr := c.request("POST", "https://example.com/validate?dsid=private-id", nil, 0, 1)
	w.Close()
	os.Stdout = old
	output, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if requestErr == nil || !strings.Contains(requestErr.Error(), "401") {
		t.Fatalf("missing status: %v", requestErr)
	}
	for _, secret := range []string{"private-cookie", "private-response", "private-id"} {
		if strings.Contains(string(output)+requestErr.Error(), secret) {
			t.Fatalf("verbose output exposed %s", secret)
		}
	}
}

func TestOTPTokenSurvivesTrust(t *testing.T) {
	c, err := NewClient(nil, "icloud.com", "", false)
	if err != nil {
		t.Fatal(err)
	}
	state := &authState{}
	c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/appleauth/auth" {
			return authResponse(r, 200, `{}`), nil
		}
		resp := authResponse(r, 204, "")
		if strings.Contains(r.URL.Path, "verify/trusteddevice") {
			resp.Header.Set("X-Apple-Session-Token", "synthetic-session-token")
		} else {
			resp.Header.Set("X-Apple-TwoSV-Trust-Token", "synthetic-trust-token")
		}
		return resp, nil
	}}
	if err := c.handleTwoFactor(state, authResponse(nil, 409, ""), func() (string, error) { return "123456", nil }); err != nil {
		t.Fatal(err)
	}
	if err := c.getTrust(state); err != nil {
		t.Fatal(err)
	}
	if state.authToken != "synthetic-session-token" || state.trustToken != "synthetic-trust-token" {
		t.Fatal("OTP session token was lost while obtaining trust token")
	}
}

func TestTwoPhaseLoginPreservesSession(t *testing.T) {
	for _, host := range []string{"icloud.com", "icloud.com.cn"} {
		t.Run(host, func(t *testing.T) {
			c, err := NewClient(nil, host, "", false)
			if err != nil {
				t.Fatal(err)
			}
			calls := map[string]int{}
			c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(r *http.Request) (*http.Response, error) {
				path := r.URL.Path
				calls[path]++
				resp := authResponse(r, 200, `{}`)
				switch {
				case strings.Contains(path, "authorize/signin"):
					c.httpc.SetCookies(r.URL, []*http.Cookie{{Name: "synthetic-auth", Value: "same-jar", Path: "/"}})
				case path == "/appleauth/auth/signin/init":
					resp = authResponse(r, 200, `{"iteration":2,"salt":"c2FsdA==","b":"Ag==","c":"server-challenge","protocol":"s2k"}`)
				case path == "/appleauth/auth/signin/complete":
					resp = authResponse(r, 409, `{}`)
					resp.Header.Set("X-Apple-ID-Session-Id", "synthetic-session")
					resp.Header.Set("scnt", "first-scnt")
					resp.Header.Set("X-Apple-ID-Account-Country", "CHN")
				case strings.Contains(path, "verify/trusteddevice"):
					if r.Header.Get("X-Apple-Widget-Key") != OAuthClientID || r.Header.Get("X-Apple-Oauth-Client-Id") != OAuthClientID || r.Header.Get("X-Apple-Frame-Id") == "auth-" {
						t.Fatal("OTP lost OAuth client identity")
					}
					var payload struct {
						SecurityCode struct {
							Code string `json:"code"`
						} `json:"securityCode"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					scnt := "first-scnt"
					if calls[path] > 1 {
						scnt = "retry-scnt"
					}
					if r.Header.Get("X-Apple-ID-Session-Id") != "synthetic-session" || r.Header.Get("scnt") != scnt {
						t.Fatal("OTP lost the original login session")
					}
					cookies := c.httpc.GetCookies(r.URL)
					if len(cookies) != 1 || cookies[0].Value != "same-jar" {
						t.Fatal("OTP lost the original cookie jar")
					}
					if payload.SecurityCode.Code == "000000" {
						resp = authResponse(r, 400, `{}`)
						resp.Header.Set("scnt", "retry-scnt")
					} else {
						resp = authResponse(r, 204, "")
						resp.Header.Set("scnt", "verified-scnt")
						resp.Header.Set("X-Apple-Session-Token", "synthetic-session-token")
					}
				case path == "/appleauth/auth/2sv/trust":
					if r.Header.Get("scnt") != "verified-scnt" {
						t.Fatal("trust lost updated scnt")
					}
					resp = authResponse(r, 204, "")
					resp.Header.Set("X-Apple-TwoSV-Trust-Token", "synthetic-trust-token")
				case path == "/setup/ws/1/accountLogin":
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					if payload["dsWebAuthToken"] != "synthetic-session-token" || payload["trustToken"] != "synthetic-trust-token" || payload["accountCountryCode"] != "CHN" {
						t.Fatal("incorrect session token/country handoff")
					}
					if r.URL.Host != "setup."+host {
						t.Fatal("wrong regional setup host")
					}
					resp = authResponse(r, 200, `{"dsInfo":{"dsid":"123"}}`)
					u, _ := url.Parse(c.Origin())
					c.httpc.SetCookies(u, []*http.Cookie{{Name: "X-APPLE-WEBAUTH-TOKEN", Value: "synthetic-cookie", Path: "/"}})
				}
				return resp, nil
			}}
			assertKind := func(err error, kind LoginFailure) {
				t.Helper()
				var failure *LoginError
				if !errors.As(err, &failure) || failure.Kind != kind {
					t.Fatalf("unexpected result: %v", err)
				}
			}
			assertKind(c.Login("synthetic@example.com", "synthetic-password", nil), LoginOTPRequired)
			assertKind(c.ContinueLogin("000000"), LoginOTPInvalid)
			if err := c.ContinueLogin("123456"); err != nil {
				t.Fatal(err)
			}
			assertKind(c.ContinueLogin("123456"), LoginExpired)
			if calls["/appleauth/auth/signin/init"] != 1 || calls["/appleauth/auth/signin/complete"] != 1 || calls["/setup/ws/1/accountLogin"] != 1 {
				t.Fatal("OTP restarted or replayed login")
			}
			if c.GetCookies()["X-APPLE-WEBAUTH-TOKEN"] != "synthetic-cookie" {
				t.Fatal("new cookie missing")
			}
		})
	}
}

func TestAuthenticateWebRejectsMissingToken(t *testing.T) {
	c, err := NewClient(nil, "icloud.com", "", false)
	if err != nil {
		t.Fatal(err)
	}
	c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(*http.Request) (*http.Response, error) {
		t.Fatal("sent an empty auth token to Apple")
		return nil, nil
	}}
	var failure *LoginError
	err = c.authenticateWeb(&authState{})
	if !errors.As(err, &failure) || failure.Kind != LoginInvalidResponse || failure.Stage != LoginWebSession {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestTwoFactorSMSSwitchAndPhoneVerification(t *testing.T) {
	c, err := NewClient(nil, "icloud.com", "", false)
	if err != nil {
		t.Fatal(err)
	}
	var sentSMS, verifiedPhone bool
	c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(r *http.Request) (*http.Response, error) {
		resp := authResponse(r, 200, `{}`)
		switch r.URL.Path {
		case "/appleauth/auth/signin/init":
			resp = authResponse(r, 200, `{"iteration":2,"salt":"c2FsdA==","b":"Ag==","c":"server-challenge","protocol":"s2k"}`)
		case "/appleauth/auth/signin/complete":
			resp = authResponse(r, 409, `{}`)
			resp.Header.Set("X-Apple-ID-Session-Id", "sess-sms")
			resp.Header.Set("scnt", "scnt-1")
		case "/appleauth/auth":
			resp = authResponse(r, 200, `{
				"trustedPhoneNumbers": [
					{"id": 1, "numberWithDialCode": "+1 (•••) •••-••12", "pushMode": "sms"},
					{"id": 2, "numberWithDialCode": "+86 138••••5678", "pushMode": "sms"}
				],
				"noTrustedDevices": false,
				"securityCode": {"length": 6}
			}`)
			resp.Header.Set("scnt", "scnt-2")
		case "/appleauth/auth/verify/phone":
			if r.Method != "PUT" || r.Header.Get("scnt") != "scnt-2" {
				t.Fatalf("unexpected phone send request: method=%s scnt=%s", r.Method, r.Header.Get("scnt"))
			}
			var body struct {
				PhoneNumber struct {
					ID int `json:"id"`
				} `json:"phoneNumber"`
				Mode string `json:"mode"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.PhoneNumber.ID != 2 || body.Mode != "sms" {
				t.Fatalf("wrong SMS dispatch payload: %+v", body)
			}
			sentSMS = true
			resp = authResponse(r, 200, `{}`)
			resp.Header.Set("scnt", "scnt-3")
		case "/appleauth/auth/verify/phone/securitycode":
			if r.Method != "POST" || r.Header.Get("scnt") != "scnt-3" {
				t.Fatalf("unexpected phone verify request: method=%s scnt=%s", r.Method, r.Header.Get("scnt"))
			}
			var body struct {
				PhoneNumber struct {
					ID int `json:"id"`
				} `json:"phoneNumber"`
				SecurityCode struct {
					Code string `json:"code"`
				} `json:"securityCode"`
				Mode string `json:"mode"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.SecurityCode.Code == "111111" {
				resp = authResponse(r, 400, `{"serviceErrors":[{"code":"-21669","message":"private secret text"}]}`)
				resp.Header.Set("scnt", "scnt-3")
				return resp, nil
			}
			if body.PhoneNumber.ID != 2 || body.SecurityCode.Code != "654321" || body.Mode != "sms" {
				t.Fatalf("wrong phone verify payload: %+v", body)
			}
			verifiedPhone = true
			// Apple frequently returns HTTP 200 (not 204) for phone/securitycode!
			resp = authResponse(r, 200, `{}`)
			resp.Header.Set("X-Apple-Session-Token", "sms-session-token")
			resp.Header.Set("scnt", "scnt-4")
		case "/appleauth/auth/2sv/trust":
			resp = authResponse(r, 204, "")
			resp.Header.Set("X-Apple-TwoSV-Trust-Token", "sms-trust-token")
		case "/setup/ws/1/accountLogin":
			resp = authResponse(r, 200, `{"dsInfo":{"dsid":"999"}}`)
			u, _ := url.Parse(c.Origin())
			c.httpc.SetCookies(u, []*http.Cookie{{Name: "X-APPLE-WEBAUTH-TOKEN", Value: "sms-cookie", Path: "/"}})
		}
		return resp, nil
	}}

	err = c.Login("user@icloud.com", "pass", nil)
	var loginErr *LoginError
	if !errors.As(err, &loginErr) || loginErr.Kind != LoginOTPRequired || loginErr.TwoFactor == nil {
		t.Fatalf("expected OTP_REQUIRED with TwoFactor options, got %v", err)
	}
	if !loginErr.TwoFactor.HasTrustedDevices || len(loginErr.TwoFactor.TrustedPhoneNumbers) != 2 {
		t.Fatalf("unexpected 2FA options: %+v", loginErr.TwoFactor)
	}

	opts, err := c.RequestOTPCode(TwoFactorMethodSMS, 2)
	if err != nil || !sentSMS || opts.ActiveMethod != TwoFactorMethodSMS || opts.ActivePhoneID != 2 {
		t.Fatalf("RequestOTPCode SMS failed: opts=%+v err=%v", opts, err)
	}

	// Wrong code captures numeric AppleCode "-21669" without leaking error message text.
	err = c.ContinueLogin("111111")
	if !errors.As(err, &loginErr) || loginErr.Kind != LoginOTPInvalid || loginErr.AppleCode != "-21669" {
		t.Fatalf("expected OTP_INVALID with apple_code=-21669, got %v", err)
	}
	if strings.Contains(loginErr.Error(), "private secret") {
		t.Fatalf("leaked Apple error text: %s", loginErr.Error())
	}

	// Correct code uses active SMS phone (id=2) even without re-passing method/phoneID.
	if err := c.ContinueLogin("654321"); err != nil {
		t.Fatalf("SMS ContinueLogin failed: %v", err)
	}
	if !verifiedPhone || c.GetCookies()["X-APPLE-WEBAUTH-TOKEN"] != "sms-cookie" {
		t.Fatal("SMS verification did not produce expected web cookie")
	}
}

func TestNoTrustedDevicesAutoSelectsSMS(t *testing.T) {
	c, err := NewClient(nil, "icloud.com", "", false)
	if err != nil {
		t.Fatal(err)
	}
	c.httpc = &loginHTTPStub{HttpClient: c.httpc, respond: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/appleauth/auth/signin/init":
			return authResponse(r, 200, `{"iteration":2,"salt":"c2FsdA==","b":"Ag==","c":"c1","protocol":"s2k"}`), nil
		case "/appleauth/auth/signin/complete":
			return authResponse(r, 409, `{}`), nil
		case "/appleauth/auth":
			return authResponse(r, 200, `{
				"trustedPhoneNumbers": [{"id": 3, "numberWithDialCode": "+1 (•••) •••-••88", "pushMode": "sms"}],
				"trustedPhoneNumber": {"id": 3, "numberWithDialCode": "+1 (•••) •••-••88", "pushMode": "sms"},
				"noTrustedDevices": true,
				"directMode": "sms"
			}`), nil
		case "/appleauth/auth/verify/phone/securitycode":
			resp := authResponse(r, 200, `{}`)
			resp.Header.Set("X-Apple-Session-Token", "tok")
			return resp, nil
		case "/appleauth/auth/2sv/trust":
			resp := authResponse(r, 204, "")
			resp.Header.Set("X-Apple-TwoSV-Trust-Token", "trust")
			return resp, nil
		case "/setup/ws/1/accountLogin":
			return authResponse(r, 200, `{"dsInfo":{"dsid":"1"}}`), nil
		default:
			return authResponse(r, 200, `{}`), nil
		}
	}}

	err = c.Login("nodevice@icloud.com", "pass", nil)
	var loginErr *LoginError
	if !errors.As(err, &loginErr) || loginErr.Kind != LoginOTPRequired || loginErr.TwoFactor == nil {
		t.Fatalf("expected OTP_REQUIRED, got %v", err)
	}
	tf := loginErr.TwoFactor
	if tf.HasTrustedDevices || tf.ActiveMethod != TwoFactorMethodSMS || tf.ActivePhoneID != 3 || !tf.AutoSent {
		t.Fatalf("expected auto-selected SMS phone 3, got %+v", tf)
	}
	if err := c.ContinueLogin("987654"); err != nil {
		t.Fatalf("auto-selected SMS ContinueLogin failed: %v", err)
	}
}
