// Package server - 账号管理 handler。
//
// 只做绑定、校验、调用 Backend 和响应映射;账号接口统一返回无秘密的
// account.Summary。任何响应不得包含 cookies、app_password、proxy。
package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"icloud-hme/internal/account"
)

// listAccountsHandler 处理 GET /api/accounts。
func (s *Server) listAccountsHandler(c *gin.Context) {
	ok(c, s.be.ListAccounts())
}

// addAccountReq 是 POST /api/accounts 请求体。
type addAccountReq struct {
	Name        string `json:"name"`
	ICloudEmail string `json:"icloud_email"`
	Cookies     string `json:"cookies"`
	Host        string `json:"host"`
	Proxy       string `json:"proxy"`
}

// addAccountHandler 处理 POST /api/accounts。
func (s *Server) addAccountHandler(c *gin.Context) {
	var req addAccountReq
	if err := c.ShouldBindJSON(&req); err != nil {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误")
		return
	}
	sum, err := s.be.AddAccount(account.AddAccountInput{
		Name:        req.Name,
		ICloudEmail: req.ICloudEmail,
		CookieInput: req.Cookies,
		Host:        req.Host,
		Proxy:       req.Proxy,
	})
	if err != nil {
		backendFail(c, err)
		return
	}
	c.JSON(http.StatusCreated, apiResp{Success: true, Data: sum})
}

// updateAccountReq 是 PATCH /api/accounts/:id 请求体。
type updateAccountReq struct {
	Name        *string `json:"name"`
	ICloudEmail *string `json:"icloud_email"`
	Host        *string `json:"host"`
}

// updateAccountHandler 处理 PATCH /api/accounts/:id。
func (s *Server) updateAccountHandler(c *gin.Context) {
	id := c.Param("id")
	var req updateAccountReq
	if err := c.ShouldBindJSON(&req); err != nil {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误")
		return
	}
	sum, err := s.be.UpdateAccount(id, account.UpdateAccountInput{
		Name:        req.Name,
		ICloudEmail: req.ICloudEmail,
		Host:        req.Host,
	})
	if err != nil {
		backendFail(c, err)
		return
	}
	ok(c, sum)
}

// proxyReq 是 PUT /api/accounts/:id/proxy 请求体。
type proxyReq struct {
	Proxy string `json:"proxy"`
}

// updateProxyHandler 处理 PUT /api/accounts/:id/proxy。
func (s *Server) updateProxyHandler(c *gin.Context) {
	id := c.Param("id")
	var req proxyReq
	if err := c.ShouldBindJSON(&req); err != nil {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误")
		return
	}
	sum, err := s.be.UpdateProxy(id, req.Proxy)
	if err != nil {
		backendFail(c, err)
		return
	}
	ok(c, sum)
}

// updateCookiesHandler 处理 PUT /api/accounts/:id/cookies。
//
// cookies 同时兼容字符串与对象;两种输入最终都交给 account.ParseCookieInput。
func (s *Server) updateCookiesHandler(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		Cookies json.RawMessage `json:"cookies"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Cookies) == 0 {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误: cookies 必填")
		return
	}

	var raw string
	var asText string
	if json.Unmarshal(req.Cookies, &asText) == nil {
		raw = asText
	} else {
		var asMap map[string]string
		if err := json.Unmarshal(req.Cookies, &asMap); err != nil {
			failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误: cookies 格式无效")
			return
		}
		raw = cookieInputToJSON(asMap)
	}

	sum, err := s.be.UpdateCookies(id, raw)
	if err != nil {
		backendFail(c, err)
		return
	}
	ok(c, sum)
}

// setAppPasswordReq 是 POST /api/accounts/:id/password 请求体。
type setAppPasswordReq struct {
	ICloudEmail string `json:"icloud_email"`
	AppPassword string `json:"app_password"`
}

// setAppPasswordHandler 处理 POST /api/accounts/:id/password。
func (s *Server) setAppPasswordHandler(c *gin.Context) {
	id := c.Param("id")
	var req setAppPasswordReq
	if err := c.ShouldBindJSON(&req); err != nil || req.ICloudEmail == "" || req.AppPassword == "" {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误: icloud_email, app_password 必填")
		return
	}
	sum, err := s.be.SetAppPassword(id, req.ICloudEmail, req.AppPassword)
	if err != nil {
		backendFail(c, err)
		return
	}
	ok(c, sum)
}

type setMailboxReq struct {
	Provider          string `json:"provider"`
	Email             string `json:"email"`
	IMAPHost          string `json:"imap_host"`
	IMAPPort          int    `json:"imap_port"`
	AuthorizationCode string `json:"authorization_code"`
}

func (s *Server) setMailboxHandler(c *gin.Context) {
	var req setMailboxReq
	if err := c.ShouldBindJSON(&req); err != nil || req.Email == "" || req.IMAPHost == "" || req.IMAPPort < 1 || req.AuthorizationCode == "" {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误: 收件邮箱、IMAP 服务器、端口和授权码必填")
		return
	}
	sum, err := s.be.SetMailbox(c.Param("id"), account.MailboxConfig{
		Provider: req.Provider, Email: req.Email, IMAPHost: req.IMAPHost, IMAPPort: req.IMAPPort, Password: req.AuthorizationCode,
	})
	if err != nil {
		backendFail(c, err)
		return
	}
	ok(c, sum)
}

// loginAccountReq 是 POST /api/accounts/:id/login 请求体。
type loginAccountReq struct {
	Password string `json:"password"`
	OTPCode  string `json:"otp_code"`
	Method   string `json:"method"`
	PhoneID  int    `json:"phone_id"`
}

func isValidTwoFactorMethod(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "", "trusteddevice", "sms", "voice":
		return true
	default:
		return false
	}
}

// loginAccountHandler 处理 POST /api/accounts/:id/login。
//
// 成功只返回 Summary,绝不返回 Cookies。
func (s *Server) loginAccountHandler(c *gin.Context) {
	id := c.Param("id")
	var req loginAccountReq
	if err := c.ShouldBindJSON(&req); err != nil || (req.Password == "" && req.OTPCode == "") {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误: 请输入密码或本次登录的验证码")
		return
	}
	if !isValidTwoFactorMethod(req.Method) || req.PhoneID < 0 {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误: 无效的验证方式")
		return
	}
	if req.OTPCode != "" {
		if len(req.OTPCode) != 6 || strings.IndexFunc(req.OTPCode, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "请输入 6 位数字验证码")
			return
		}
		// 兼容旧页面的请求，但续接只使用验证码，绝不重新提交密码。
		req.Password = ""
	}
	sum, err := s.be.LoginAccount(id, c.GetString("session_id"), req.Password, req.OTPCode, account.LoginOptions{
		Method:  strings.ToLower(strings.TrimSpace(req.Method)),
		PhoneID: req.PhoneID,
	})
	if err != nil {
		backendFail(c, err)
		return
	}
	ok(c, sum)
}

type sendLoginOTPReq struct {
	Method  string `json:"method"`
	PhoneID int    `json:"phone_id"`
}

// sendLoginOTPHandler 处理 POST /api/accounts/:id/login/send-code，
// 在进行中的 2FA 会话里切换或发送手机短信/语音/受信任设备验证码。
func (s *Server) sendLoginOTPHandler(c *gin.Context) {
	id := c.Param("id")
	var req sendLoginOTPReq
	if err := c.ShouldBindJSON(&req); err != nil {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误: 请选择验证方式")
		return
	}
	method := strings.ToLower(strings.TrimSpace(req.Method))
	if method == "" || !isValidTwoFactorMethod(method) || req.PhoneID < 0 {
		failCode(c, http.StatusBadRequest, "VALIDATION_ERROR", "参数错误: 验证方式仅支持 trusteddevice、sms 或 voice")
		return
	}
	opts, err := s.be.RequestLoginOTP(id, c.GetString("session_id"), method, req.PhoneID)
	if err != nil {
		backendFail(c, err)
		return
	}
	ok(c, opts)
}

// removeAccountHandler 处理 DELETE /api/accounts/:id。
func (s *Server) removeAccountHandler(c *gin.Context) {
	id := c.Param("id")
	if !s.be.RemoveAccount(id) {
		failCode(c, http.StatusNotFound, "ACCOUNT_NOT_FOUND", "账号不存在")
		return
	}
	ok(c, gin.H{"id": id})
}
