// Package server - 可替换业务接口与 Manager 适配器。
//
// Backend 边界固定为高层业务动作,不把具体 *hme.Client 或 *mail.Client 暴露给 handler。
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"icloud-hme/internal/account"
	"icloud-hme/internal/hme"
	"icloud-hme/internal/mail"
)

// BackendError 是后端返回的稳定错误,携带 HTTP 状态码与稳定错误码。
type BackendError struct {
	Status         int
	Code           string
	Message        string
	Stage          string
	UpstreamStatus int
	AppleCode      string
	RetryAfter     string
	Data           any
}

func (e *BackendError) Error() string { return e.Message }

// InboxQuery 是收件箱查询参数。
type InboxQuery struct {
	Folder    string
	AccountID string
	Alias     string
	Limit     int
	Days      int
}

// InboxResult 是收件箱查询结果。
type InboxResult struct {
	Folder    string         `json:"folder"`
	AccountID string         `json:"account_id"`
	Alias     string         `json:"alias,omitempty"`
	Count     int            `json:"count"`
	Messages  []mail.Message `json:"messages"`
	Method    string         `json:"method"`
}

// Backend 是可替换的业务接口;handler 只依赖本接口,测试使用内存 fake。
type Backend interface {
	ListAccounts() []account.Summary
	AddAccount(account.AddAccountInput) (account.Summary, error)
	UpdateAccount(string, account.UpdateAccountInput) (account.Summary, error)
	UpdateProxy(string, string) (account.Summary, error)
	UpdateCookies(string, string) (account.Summary, error)
	SetAppPassword(string, string, string) (account.Summary, error)
	SetMailbox(string, account.MailboxConfig) (account.Summary, error)
	LoginAccount(string, string, string, string, account.LoginOptions) (account.Summary, error)
	RequestLoginOTP(string, string, string, int) (*hme.TwoFactorOptions, error)
	RemoveAccount(string) bool
	CreateAlias(string, string) (*hme.CreateResult, error)
	ListAliases(string) ([]hme.Alias, error)
	SetAliasActive(string, string, bool) (bool, error)
	DeleteAlias(string, string) error
	ListInbox(InboxQuery) (InboxResult, error)
	GetMessage(string, uint32, string) (*mail.FullMessage, error)
	GetWebMessage(string, uint32, string) (*mail.FullMessage, error)
	DeleteMessage(string, uint32, string) error
	Reload() error
}

// managerBackend 是生产 Backend,包装 *account.Manager。
type managerBackend struct {
	mgr *account.Manager
}

// ListAccounts 返回账号安全摘要列表。
func (b *managerBackend) ListAccounts() []account.Summary {
	return b.mgr.ListSummaries()
}

// AddAccount 添加账号。
func (b *managerBackend) AddAccount(in account.AddAccountInput) (account.Summary, error) {
	sum, err := b.mgr.AddAccountWithInput(in)
	if err != nil {
		return account.Summary{}, &BackendError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: err.Error()}
	}
	return sum, nil
}

// UpdateAccount 编辑账号基本信息。
func (b *managerBackend) UpdateAccount(id string, in account.UpdateAccountInput) (account.Summary, error) {
	sum, err := b.mgr.UpdateMetadata(id, in)
	if err != nil {
		return account.Summary{}, mapAccountErr(err)
	}
	return sum, nil
}

// UpdateProxy 更新或清除账号代理。
func (b *managerBackend) UpdateProxy(id, proxy string) (account.Summary, error) {
	sum, err := b.mgr.UpdateProxy(id, proxy)
	if err != nil {
		return account.Summary{}, mapAccountErr(err)
	}
	return sum, nil
}

// UpdateCookies 更新账号 Cookie。cookies 为原始文本(Header String 或 JSON)。
func (b *managerBackend) UpdateCookies(id, cookies string) (account.Summary, error) {
	parsed, err := account.ParseCookieInput(cookies)
	if err != nil {
		return account.Summary{}, &BackendError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: err.Error()}
	}
	if err := b.mgr.UpdateCookies(id, parsed); err != nil {
		return account.Summary{}, mapAccountErr(err)
	}
	sum, ok := b.mgr.GetAccount(id)
	if !ok {
		return account.Summary{}, &BackendError{Status: http.StatusNotFound, Code: "ACCOUNT_NOT_FOUND", Message: "账号不存在"}
	}
	return sum.Summary(), nil
}

// SetAppPassword 设置 iCloud 邮箱与 App 专用密码并测试 IMAP 连接。
func (b *managerBackend) SetAppPassword(id, icloudEmail, appPassword string) (account.Summary, error) {
	if err := b.mgr.SetAppPassword(id, icloudEmail, appPassword); err != nil {
		msg := err.Error()
		if strings.Contains(msg, "账号不存在") {
			return account.Summary{}, &BackendError{Status: http.StatusNotFound, Code: "ACCOUNT_NOT_FOUND", Message: "账号不存在"}
		}
		if strings.Contains(msg, "不能为空") {
			return account.Summary{}, &BackendError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: msg}
		}
		// IMAP 连接失败属于上游错误,不拼接详细错误
		return account.Summary{}, &BackendError{Status: http.StatusBadGateway, Code: "UPSTREAM_FAILURE", Message: "IMAP 验证失败,请检查邮箱与 App 专用密码"}
	}
	sum, ok := b.mgr.GetAccount(id)
	if !ok {
		return account.Summary{}, &BackendError{Status: http.StatusNotFound, Code: "ACCOUNT_NOT_FOUND", Message: "账号不存在"}
	}
	return sum.Summary(), nil
}

// SetMailbox configures and verifies an external IMAP mailbox.
func (b *managerBackend) SetMailbox(id string, config account.MailboxConfig) (account.Summary, error) {
	if err := b.mgr.SetMailbox(id, config); err != nil {
		if strings.Contains(err.Error(), "账号不存在") {
			return account.Summary{}, &BackendError{Status: http.StatusNotFound, Code: "ACCOUNT_NOT_FOUND", Message: "账号不存在"}
		}
		return account.Summary{}, &BackendError{Status: http.StatusBadGateway, Code: "UPSTREAM_FAILURE", Message: "收件邮箱验证失败,请检查邮箱、授权码和 IMAP 配置"}
	}
	sum, ok := b.mgr.GetAccount(id)
	if !ok {
		return account.Summary{}, &BackendError{Status: http.StatusNotFound, Code: "ACCOUNT_NOT_FOUND", Message: "账号不存在"}
	}
	return sum.Summary(), nil
}

// LoginAccount 使用 iCloud 密码登录账号,成功只返回 Summary,绝不返回 Cookies。
func (b *managerBackend) LoginAccount(id, sessionID, password, otpCode string, opts account.LoginOptions) (account.Summary, error) {
	sum, err := b.mgr.LoginAccountWithOptions(id, sessionID, password, otpCode, opts)
	if err != nil {
		logLoginFailure(err)
		failure := classifyLoginErr(err)
		var login *hme.LoginError
		if errors.As(err, &login) {
			failure.Stage = login.Stage.String()
			failure.UpstreamStatus = login.Status
			failure.AppleCode = login.AppleCode
			failure.RetryAfter = hme.NormalizeRetryAfter(login.RetryAfter)
		}
		return account.Summary{}, failure
	}
	return sum, nil
}

// RequestLoginOTP 在进行中的 2FA 登录会话里触发发送或切换验证码通道。
func (b *managerBackend) RequestLoginOTP(id, sessionID, method string, phoneID int) (*hme.TwoFactorOptions, error) {
	opts, err := b.mgr.RequestLoginOTP(id, sessionID, method, phoneID)
	if err != nil {
		logLoginFailure(err)
		failure := classifyLoginErr(err)
		var login *hme.LoginError
		if errors.As(err, &login) {
			failure.Stage = login.Stage.String()
			failure.UpstreamStatus = login.Status
			failure.AppleCode = login.AppleCode
			failure.RetryAfter = hme.NormalizeRetryAfter(login.RetryAfter)
		}
		return nil, failure
	}
	return opts, nil
}

// classifyLoginErr 把 iCloud 登录错误映射为稳定错误。
func classifyLoginErr(err error) *BackendError {
	var failure *hme.LoginError
	if errors.As(err, &failure) {
		detail := failure.Stage.Label()
		if failure.Status != 0 {
			detail += fmt.Sprintf("，Apple HTTP %d", failure.Status)
		}
		if failure.AppleCode != "" {
			detail += fmt.Sprintf("，错误码 %s", failure.AppleCode)
		}
		switch failure.Kind {
		case hme.LoginOTPRequired:
			msg := "请输入 Apple 受信任设备上的验证码"
			if failure.TwoFactor != nil {
				if !failure.TwoFactor.HasTrustedDevices && len(failure.TwoFactor.TrustedPhoneNumbers) > 0 {
					msg = "该账号未绑定受信任 Apple 设备，请输入手机短信验证码"
				} else if len(failure.TwoFactor.TrustedPhoneNumbers) > 0 {
					msg = "请输入 Apple 受信任设备上的验证码，或切换为手机短信验证"
				}
			}
			return &BackendError{Status: 409, Code: "OTP_REQUIRED", Message: msg, Data: failure.TwoFactor}
		case hme.LoginExpired:
			return &BackendError{Status: 409, Code: "ICLOUD_LOGIN_EXPIRED", Message: "本次登录已结束或超时，请重新输入 Apple 账户密码获取新验证码"}
		case hme.LoginOTPInvalid:
			msg := "Apple 未接受验证码，请确认验证方式与最新 6 位验证码后重试"
			if failure.AppleCode != "" {
				msg += fmt.Sprintf("（错误码 %s）", failure.AppleCode)
			}
			return &BackendError{Status: 401, Code: "OTP_INVALID", Message: msg}
		case hme.LoginTermsRequired:
			return &BackendError{Status: 400, Code: "ICLOUD_LOGIN_ACTION_REQUIRED", Message: "请先在 Apple 官方网站登录并完成账户提示或条款确认"}
		case hme.LoginRateLimited:
			return &BackendError{Status: 429, Code: "ICLOUD_LOGIN_RATE_LIMITED", Message: "Apple 暂时限制了登录尝试，请稍后再试（" + detail + "）"}
		case hme.LoginRejected:
			return &BackendError{Status: 401, Code: "ICLOUD_LOGIN_REJECTED", Message: "Apple 拒绝了本次登录（" + detail + "）；请检查 Apple 账户登录信息，或在 iCloud 官网登录确认账户状态"}
		case hme.LoginInvalidResponse:
			return &BackendError{Status: 502, Code: "ICLOUD_LOGIN_PROTOCOL_ERROR", Message: "iCloud 登录响应不符合预期（" + detail + "），请稍后重试"}
		default:
			return &BackendError{Status: 502, Code: "ICLOUD_LOGIN_FAILED", Message: "iCloud 登录未完成（" + detail + "），请稍后重试"}
		}
	}
	if err.Error() == "账号不存在" || strings.HasPrefix(err.Error(), "账号不存在:") {
		return &BackendError{Status: 404, Code: "ACCOUNT_NOT_FOUND", Message: "账号不存在"}
	}
	return &BackendError{Status: 502, Code: "ICLOUD_LOGIN_FAILED", Message: "iCloud 登录未完成，请检查账号配置或稍后重试"}
}

// 不记录原始 error：它可能含邮箱、代理密码、URL 参数或 Apple 响应体；仅附加纯数字 Apple 错误码。
func logLoginFailure(err error) {
	var failure *hme.LoginError
	if errors.As(err, &failure) {
		if failure.AppleCode != "" {
			log.Printf("icloud_login_failed stage=%s kind=%s upstream_status=%d apple_code=%s", failure.Stage, failure.Kind, failure.Status, failure.AppleCode)
			return
		}
		log.Printf("icloud_login_failed stage=%s kind=%s upstream_status=%d", failure.Stage, failure.Kind, failure.Status)
		return
	}
	log.Print("icloud_login_failed stage=account_setup kind=unknown")
}

// RemoveAccount 删除账号。
func (b *managerBackend) RemoveAccount(id string) bool {
	return b.mgr.RemoveAccount(id)
}

// CreateAlias 创建 HME 别名。
func (b *managerBackend) CreateAlias(accountID, label string) (*hme.CreateResult, error) {
	client, err := b.mgr.HMEClient(accountID, false)
	if err != nil {
		return nil, mapAccountErr(err)
	}
	result, err := client.CreateAlias(label, 5)
	_ = b.mgr.SaveCookies(accountID, client.Cookies)
	if err != nil {
		return nil, classifyUpstreamErr("创建邮箱失败", err)
	}
	return result, nil
}

// ListAliases 列出账号的 HME 别名。
func (b *managerBackend) ListAliases(accountID string) ([]hme.Alias, error) {
	client, err := b.mgr.HMEClient(accountID, false)
	if err != nil {
		return nil, mapAccountErr(err)
	}
	aliases, err := client.ListAliases()
	_ = b.mgr.SaveCookies(accountID, client.Cookies)
	if err != nil {
		return nil, classifyUpstreamErr("获取别名列表失败", err)
	}
	return aliases, nil
}

// SetAliasActive 停用或激活别名。
func (b *managerBackend) SetAliasActive(accountID, anonymousID string, active bool) (bool, error) {
	client, err := b.mgr.HMEClient(accountID, false)
	if err != nil {
		return false, mapAccountErr(err)
	}
	var success bool
	if active {
		success, err = client.ReactivateHME(anonymousID)
	} else {
		success, err = client.DeactivateHME(anonymousID)
	}
	_ = b.mgr.SaveCookies(accountID, client.Cookies)
	if err != nil {
		msg := "操作失败"
		if !active {
			msg = "停用失败"
		} else {
			msg = "激活失败"
		}
		return false, classifyUpstreamErr(msg, err)
	}
	return success, nil
}

// DeleteAlias 删除别名。
func (b *managerBackend) DeleteAlias(accountID, anonymousID string) error {
	client, err := b.mgr.HMEClient(accountID, false)
	if err != nil {
		return mapAccountErr(err)
	}
	err = client.Delete(anonymousID)
	_ = b.mgr.SaveCookies(accountID, client.Cookies)
	if err != nil {
		return classifyUpstreamErr("删除失败", err)
	}
	return nil
}

// ListInbox 读取收件箱摘要:IMAP (App Password) 优先,Web API (Cookie) 回退。
func (b *managerBackend) ListInbox(q InboxQuery) (InboxResult, error) {
	scope := q.Folder
	if scope == "" {
		scope = mail.FolderAll
	}
	if !mail.ValidFolder(scope, true) {
		return InboxResult{}, &BackendError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: "无效邮件范围"}
	}
	var messages []mail.Message
	poolErr := b.mgr.WithMailClient(q.AccountID, func(mc *mail.Client) error {
		var err error
		messages, err = mail.CollectMessages(scope, q.Limit, q.Days, func(folder string) ([]mail.Message, error) {
			if q.Alias != "" {
				return mc.FindByRecipient(q.Alias, q.Limit, q.Days, folder)
			}
			return mc.ListInbox(q.Limit, q.Days, folder)
		})
		return err
	})
	method := "imap"
	if poolErr != nil {
		wmc, err := b.mgr.WebMailClient(q.AccountID)
		if err != nil {
			return InboxResult{}, &BackendError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: "无可用邮件客户端: 需要 App Password 或 Cookie"}
		}
		messages, err = mail.CollectMessages(scope, q.Limit, q.Days, func(folder string) ([]mail.Message, error) {
			if q.Alias != "" {
				return wmc.FindByAlias(q.Alias, q.Limit, folder)
			}
			return wmc.ListInbox(q.Limit, folder)
		})
		if err != nil {
			return InboxResult{}, classifyUpstreamErr("读取邮件失败，请稍后重试", err)
		}
		method = "web_api"
	}
	return InboxResult{AccountID: q.AccountID, Alias: q.Alias, Folder: scope, Count: len(messages), Messages: messages, Method: method}, nil
}

func (b *managerBackend) GetMessage(accountID string, uid uint32, folder string) (*mail.FullMessage, error) {
	mc, err := b.mgr.MailClient(accountID)
	if err != nil {
		return nil, mapAccountErr(err)
	}
	if err := mc.Connect(); err != nil {
		return nil, &BackendError{Status: http.StatusBadGateway, Code: "UPSTREAM_FAILURE", Message: "读取邮件失败"}
	}
	defer mc.Disconnect()
	message, err := mc.GetFull(uid, folder)
	if err != nil {
		return nil, &BackendError{Status: http.StatusBadGateway, Code: "UPSTREAM_FAILURE", Message: "读取邮件详情失败"}
	}
	message.Folder = folder
	return message, nil
}

func (b *managerBackend) GetWebMessage(accountID string, uid uint32, folder string) (*mail.FullMessage, error) {
	mc, err := b.mgr.WebMailClient(accountID)
	if err != nil {
		return nil, mapAccountErr(err)
	}
	message, err := mc.GetFull(uid, folder)
	if err != nil {
		return nil, classifyUpstreamErr("读取邮件详情失败，邮件可能已移动或暂时无法读取", err)
	}
	return message, nil
}

func (b *managerBackend) DeleteMessage(accountID string, uid uint32, folder string) error {
	mc, err := b.mgr.MailClient(accountID)
	if err != nil {
		return mapAccountErr(err)
	}
	if err := mc.Connect(); err != nil {
		return &BackendError{Status: http.StatusBadGateway, Code: "UPSTREAM_FAILURE", Message: "删除邮件失败"}
	}
	defer mc.Disconnect()
	if err := mc.Delete(uid, folder); err != nil {
		return &BackendError{Status: http.StatusBadGateway, Code: "UPSTREAM_FAILURE", Message: "删除邮件失败"}
	}
	return nil
}

// Reload 重新加载配置。
func (b *managerBackend) Reload() error {
	if err := b.mgr.Reload(); err != nil {
		return &BackendError{Status: http.StatusInternalServerError, Code: "INTERNAL_ERROR", Message: "重新加载配置失败"}
	}
	return nil
}

// mapAccountErr 把账号管理器错误映射为稳定错误。
func mapAccountErr(err error) *BackendError {
	msg := err.Error()
	if strings.Contains(msg, "账号不存在") {
		return &BackendError{Status: http.StatusNotFound, Code: "ACCOUNT_NOT_FOUND", Message: "账号不存在"}
	}
	if strings.Contains(msg, "Cookie") && strings.Contains(msg, "未配置") {
		return &BackendError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: "账号未配置 Cookie"}
	}
	return &BackendError{Status: http.StatusBadRequest, Code: "VALIDATION_ERROR", Message: msg}
}

// classifyUpstreamErr 先使用类型化元数据；未知错误不推断为限流。
func classifyUpstreamErr(fixedMsg string, err error) *BackendError {
	if err == nil {
		return nil
	}
	var upstream *hme.UpstreamError
	if errors.As(err, &upstream) {
		result := &BackendError{Status: 502, Code: "UPSTREAM_FAILURE", Message: fixedMsg,
			Stage: upstream.Stage.String(), UpstreamStatus: upstream.Status, RetryAfter: hme.NormalizeRetryAfter(upstream.RetryAfter)}
		switch upstream.Kind {
		case hme.UpstreamRateLimited:
			result.Status, result.Code, result.Message = 429, "UPSTREAM_RATE_LIMITED", "iCloud 暂时限制了请求，请等待后再试"
		case hme.UpstreamSessionExpired:
			// 保留旧错误码，兼容已有客户端，避免退出 HME 管理员会话。
			result.Status, result.Code, result.Message = 401, "UPSTREAM_UNAUTHORIZED", "iCloud 会话已失效，请到「账号」更新 Cookie 或重新登录 iCloud"
		case hme.UpstreamUnavailable:
			result.Status, result.Code, result.Message = 503, "UPSTREAM_UNAVAILABLE", "iCloud 服务暂时不可用，请稍后重试"
		case hme.UpstreamNetwork:
			result.Code, result.Message = "UPSTREAM_NETWORK_ERROR", "HME 连接 iCloud 失败，请稍后重试"
		case hme.UpstreamTimeout:
			result.Status, result.Code, result.Message = 504, "UPSTREAM_TIMEOUT", "HME 请求 iCloud 超时，请稍后重试"
		case hme.UpstreamInvalidResponse:
			result.Code, result.Message = "UPSTREAM_INVALID_RESPONSE", "iCloud 返回了无法识别的响应，请稍后重试"
		case hme.UpstreamRejected:
			result.Code = "UPSTREAM_REJECTED"
			if upstream.Stage == hme.StageGenerate || upstream.Stage == hme.StageReserve {
				result.Code, result.Message = "ALIAS_CREATE_FAILED", "iCloud 未完成别名创建；当前响应不能确定是否限流"
			}
		}
		result.Message += "（" + upstream.Stage.Label()
		if upstream.Status != 0 {
			result.Message += fmt.Sprintf("，Apple HTTP %d", upstream.Status)
		}
		result.Message += "）"
		if result.RetryAfter != "" {
			result.Message += "；重试等待：" + result.RetryAfter
		}
		return result
	}
	// 旧 Web 邮件客户端尚未提供结构化错误，保留其会话失效识别。
	if isSessionError(err.Error()) {
		return &BackendError{Status: 401, Code: "UPSTREAM_UNAUTHORIZED", Message: "iCloud 会话已失效，请到「账号」更新 Cookie 或重新登录 iCloud"}
	}
	return &BackendError{Status: 502, Code: "UPSTREAM_FAILURE", Message: fixedMsg}
}

// isSessionError 判断错误是否由会话失效引起。
func isSessionError(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "401") || strings.Contains(m, "403") || strings.Contains(m, "http 421") ||
		strings.Contains(m, "session") || strings.Contains(m, "cookie") ||
		strings.Contains(m, "unauthorized") || strings.Contains(m, "认证") ||
		strings.Contains(m, "会话校验失败")
}

// asBackendError 提取 BackendError,非 BackendError 统一为 INTERNAL_ERROR。
func asBackendError(err error) *BackendError {
	var be *BackendError
	if errors.As(err, &be) {
		return be
	}
	return &BackendError{Status: http.StatusInternalServerError, Code: "INTERNAL_ERROR", Message: "内部错误"}
}

// cookieInputToJSON 把 handler 解析出的 map 转回 JSON 文本,交给 ParseCookieInput。
func cookieInputToJSON(cookies map[string]string) string {
	raw, err := json.Marshal(cookies)
	if err != nil {
		return ""
	}
	return string(raw)
}
