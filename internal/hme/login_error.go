package hme

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// LoginStage 标识固定登录阶段，不含账号、请求 URL 或服务端返回文本。
type LoginStage uint8

const (
	LoginStart LoginStage = iota + 1
	LoginFederate
	LoginPassword
	LoginComplete
	LoginOTP
	LoginOTPSend
	LoginTrust
	LoginWebSession
	LoginValidate
	LoginSave
)

func (s LoginStage) String() string {
	return map[LoginStage]string{LoginStart: "start", LoginFederate: "federate", LoginPassword: "password_challenge", LoginComplete: "password_verify", LoginOTP: "otp_verify", LoginOTPSend: "otp_send", LoginTrust: "trust", LoginWebSession: "web_session", LoginValidate: "session_validate", LoginSave: "session_save"}[s]
}
func (s LoginStage) Label() string {
	label := map[LoginStage]string{LoginStart: "建立登录连接", LoginFederate: "提交账号", LoginPassword: "获取密码验证参数", LoginComplete: "验证账号密码", LoginOTP: "验证验证码", LoginOTPSend: "发送验证码", LoginTrust: "确认受信任设备", LoginWebSession: "获取新会话", LoginValidate: "校验新会话", LoginSave: "保存新会话"}[s]
	if label == "" {
		return "登录"
	}
	return label
}

type LoginFailure uint8

const (
	LoginUnavailable LoginFailure = iota + 1
	LoginRejected
	LoginOTPRequired
	LoginOTPInvalid
	LoginTermsRequired
	LoginRateLimited
	LoginInvalidResponse
	LoginExpired
)

func (k LoginFailure) String() string {
	return map[LoginFailure]string{LoginUnavailable: "unavailable", LoginRejected: "rejected", LoginOTPRequired: "otp_required", LoginOTPInvalid: "otp_invalid", LoginTermsRequired: "terms_required", LoginRateLimited: "rate_limited", LoginInvalidResponse: "invalid_response", LoginExpired: "expired"}[k]
}

// LoginError 只携带枚举、状态码、安全数字错误码与脱敏 2FA 选项；不持有原始响应、密码、Cookie 或代理 URL。
type LoginError struct {
	Stage      LoginStage
	Kind       LoginFailure
	Status     int
	AppleCode  string
	RetryAfter string
	TwoFactor  *TwoFactorOptions
}

func (e *LoginError) Error() string {
	if e.AppleCode != "" {
		return fmt.Sprintf("icloud login stage=%s kind=%s upstream_status=%d apple_code=%s", e.Stage, e.Kind, e.Status, e.AppleCode)
	}
	return fmt.Sprintf("icloud login stage=%s kind=%s upstream_status=%d", e.Stage, e.Kind, e.Status)
}

// HTTPStatusError 不把可能含 Cookie/令牌的上游响应体放进错误字符串，仅保留可选纯数字 Apple 错误码。
type HTTPStatusError struct {
	StatusCode int
	AppleCode  string
	RetryAfter string
}

func (e *HTTPStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.StatusCode) }

// extractAppleErrorCode 仅提取 Apple JSON 响应中 serviceErrors[].code 的纯数字码（如 "-21669"），
// 绝不保留错误消息文本、邮箱或令牌。
func extractAppleErrorCode(body io.Reader) string {
	if body == nil {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(body, 16<<10))
	if err != nil || len(raw) == 0 {
		return ""
	}
	var payload struct {
		ServiceErrors []struct {
			Code json.RawMessage `json:"code"`
		} `json:"serviceErrors"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || len(payload.ServiceErrors) == 0 {
		return ""
	}
	for _, se := range payload.ServiceErrors {
		code := strings.TrimSpace(string(se.Code))
		code = strings.Trim(code, `"`)
		if isNumericAppleCode(code) {
			return code
		}
	}
	return ""
}

func isNumericAppleCode(s string) bool {
	if len(s) == 0 || len(s) > 12 {
		return false
	}
	start := 0
	if s[0] == '-' {
		if len(s) == 1 {
			return false
		}
		start = 1
	}
	for i := start; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// WrapLoginError 保留认证阶段，避免使用会话关键词去推断登录失败原因。
func WrapLoginError(stage LoginStage, err error) *LoginError {
	var login *LoginError
	if errors.As(err, &login) {
		return login
	}
	result := &LoginError{Stage: stage, Kind: LoginUnavailable}
	var response *HTTPStatusError
	if errors.As(err, &response) {
		result.Status = response.StatusCode
		result.AppleCode = response.AppleCode
		result.RetryAfter = NormalizeRetryAfter(response.RetryAfter)
		switch response.StatusCode {
		case 423, 429:
			result.Kind = LoginRateLimited
		case 401, 403, 421:
			result.Kind = LoginRejected
		}
		if stage == LoginOTP && (response.StatusCode == 400 || response.StatusCode == 401 || response.StatusCode == 403 || response.StatusCode == 422) {
			result.Kind = LoginOTPInvalid
		}
		if stage == LoginOTPSend && response.StatusCode == 400 {
			result.Kind = LoginRejected
		}
	}
	var upstream *UpstreamError
	if errors.As(err, &upstream) {
		result.Status = upstream.Status
		result.RetryAfter = NormalizeRetryAfter(upstream.RetryAfter)
		switch upstream.Kind {
		case UpstreamRateLimited:
			result.Kind = LoginRateLimited
		case UpstreamSessionExpired:
			result.Kind = LoginRejected
		case UpstreamInvalidResponse:
			result.Kind = LoginInvalidResponse
		}
	}
	return result
}
