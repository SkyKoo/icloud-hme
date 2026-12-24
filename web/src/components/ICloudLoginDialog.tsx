import { useState } from 'react'
import Dialog from './Dialog'
import { request, ApiError } from '../api/client'
import type { TwoFactorOptions } from '../api/types'

interface ICloudLoginDialogProps {
  accountId: string
  open: boolean
  onClose: () => void
  onSaved: () => void
}

function parseTwoFactorOptions(raw: unknown): TwoFactorOptions | null {
  if (!raw || typeof raw !== 'object') return null
  const obj = raw as Partial<TwoFactorOptions>
  if (typeof obj.active_method !== 'string') return null
  return {
    has_trusted_devices: obj.has_trusted_devices !== false,
    trusted_phone_numbers: Array.isArray(obj.trusted_phone_numbers) ? obj.trusted_phone_numbers : [],
    active_method: obj.active_method,
    active_phone_id: typeof obj.active_phone_id === 'number' ? obj.active_phone_id : 0,
    code_length: typeof obj.code_length === 'number' ? obj.code_length : 6,
    auto_sent: Boolean(obj.auto_sent),
  }
}

/** iCloud 密码登录对话框:支持受信任设备与手机短信 OTP 两阶段 */
export default function ICloudLoginDialog({
  accountId,
  open,
  onClose,
  onSaved,
}: ICloudLoginDialogProps) {
  const [password, setPassword] = useState('')
  const [otp, setOtp] = useState('')
  const [otpRequired, setOtpRequired] = useState(false)
  const [twoFactor, setTwoFactor] = useState<TwoFactorOptions | null>(null)
  const [method, setMethod] = useState<'trusteddevice' | 'sms' | 'voice'>('trusteddevice')
  const [phoneId, setPhoneId] = useState<number>(0)
  const [sendNotice, setSendNotice] = useState('')
  const [sendingCode, setSendingCode] = useState(false)
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)

  function resetState() {
    setPassword('')
    setOtp('')
    setOtpRequired(false)
    setTwoFactor(null)
    setMethod('trusteddevice')
    setPhoneId(0)
    setSendNotice('')
    setSendingCode(false)
    setError('')
  }

  function handleClose() {
    resetState()
    onClose()
  }

  function applyTwoFactor(opts: TwoFactorOptions | null) {
    setTwoFactor(opts)
    if (!opts) {
      setMethod('trusteddevice')
      setPhoneId(0)
      return
    }
    const nextMethod = opts.active_method === 'sms' || opts.active_method === 'voice'
      ? opts.active_method
      : 'trusteddevice'
    setMethod(nextMethod)
    const phones = opts.trusted_phone_numbers ?? []
    const defaultPhone = opts.active_phone_id && opts.active_phone_id > 0
      ? opts.active_phone_id
      : phones[0]?.id ?? 0
    setPhoneId(defaultPhone)
    if (nextMethod !== 'trusteddevice' && opts.auto_sent) {
      const matched = phones.find((p) => p.id === defaultPhone)
      setSendNotice(matched ? `已向 ${matched.number_with_dial_code} 发送短信验证码` : '已发送短信验证码，请查收')
    } else {
      setSendNotice('')
    }
  }

  async function handleSendCode(targetMethod: 'trusteddevice' | 'sms' | 'voice', targetPhoneId = phoneId) {
    if (sendingCode || submitting) return
    setSendingCode(true)
    setError('')
    setSendNotice('')
    try {
      const updated = await request<TwoFactorOptions>(`/api/accounts/${accountId}/login/send-code`, {
        method: 'POST',
        body: JSON.stringify(
          targetMethod === 'trusteddevice'
            ? { method: 'trusteddevice' }
            : { method: targetMethod, phone_id: targetPhoneId },
        ),
      })
      setMethod(targetMethod)
      if (targetPhoneId > 0) setPhoneId(targetPhoneId)
      if (updated) {
        setTwoFactor((prev) => ({
          ...(prev ?? updated),
          ...updated,
          trusted_phone_numbers: updated.trusted_phone_numbers?.length
            ? updated.trusted_phone_numbers
            : prev?.trusted_phone_numbers ?? [],
        }))
      }
      if (targetMethod === 'trusteddevice') {
        setSendNotice('已重新向受信任 Apple 设备推送验证码')
      } else {
        const phones = twoFactor?.trusted_phone_numbers ?? []
        const matched = phones.find((p) => p.id === targetPhoneId)
        setSendNotice(
          matched
            ? `短信验证码已发送至 ${matched.number_with_dial_code}`
            : '短信验证码已发送，请查收手机短信',
        )
      }
    } catch (err) {
      if (err instanceof ApiError && err.code === 'ICLOUD_LOGIN_EXPIRED') {
        resetState()
      }
      setError(err instanceof ApiError ? err.message : '发送验证码失败，请稍后重试')
    } finally {
      setSendingCode(false)
    }
  }

  async function handleSubmit() {
    if (submitting || sendingCode) return
    setSubmitting(true)
    setError('')
    try {
      const payload = !otpRequired
        ? { password }
        : method === 'sms' || method === 'voice'
          ? { otp_code: otp, method, phone_id: phoneId }
          : { otp_code: otp }

      await request(`/api/accounts/${accountId}/login`, {
        method: 'POST',
        body: JSON.stringify(payload),
      })
      resetState()
      onSaved()
    } catch (err) {
      if (err instanceof ApiError && err.code === 'OTP_REQUIRED') {
        setPassword('')
        setOtpRequired(true)
        applyTwoFactor(parseTwoFactorOptions(err.data))
      } else {
        if (otpRequired && !(err instanceof ApiError && err.code === 'OTP_INVALID')) {
          resetState()
        }
        setError(err instanceof ApiError ? err.message : '网络连接失败，请检查服务状态')
      }
    } finally {
      setSubmitting(false)
    }
  }

  const phones = twoFactor?.trusted_phone_numbers ?? []
  const hasTrustedDevices = twoFactor ? twoFactor.has_trusted_devices : true
  const showMethodSwitch = otpRequired && phones.length > 0

  return (
    <Dialog
      title="iCloud 登录"
      open={open}
      onClose={handleClose}
    >
      <p>请输入 Apple 账户的登录密码；App 专用密码仅用于收信。登录成功后会自动更新 Cookie。</p>
      {error && (
        <div className="alert-error" role="alert">
          {error}
        </div>
      )}
      {otpRequired && (
        <div className="alert-info">
          {!hasTrustedDevices && phones.length > 0
            ? '该账号未绑定受信任 Apple 设备，请通过手机短信获取 6 位验证码。'
            : method === 'sms' || method === 'voice'
              ? '当前使用手机短信验证；如尚未收到，请点击下方「发送短信验证码」。'
              : '该账号启用了双重认证，请输入验证码。'}
        </div>
      )}
      {sendNotice && (
        <div className="alert-info" role="status">
          {sendNotice}
        </div>
      )}
      {!otpRequired && (
        <div className="form-field">
          <label htmlFor="icloud-login-password">密码</label>
          <input
            id="icloud-login-password"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </div>
      )}
      {showMethodSwitch && (
        <div className="form-field">
          <span id="icloud-login-method-label" className="twofa-label">验证方式</span>
          <div className="twofa-methods" role="group" aria-labelledby="icloud-login-method-label">
            {hasTrustedDevices && (
              <button
                type="button"
                className={method === 'trusteddevice' ? 'primary' : ''}
                disabled={sendingCode || submitting}
                onClick={() => {
                  setMethod('trusteddevice')
                  setSendNotice('')
                  setError('')
                }}
              >
                受信任设备
              </button>
            )}
            <button
              type="button"
              className={method === 'sms' || method === 'voice' ? 'primary' : ''}
              disabled={sendingCode || submitting}
              onClick={() => {
                const targetPhone = phoneId || phones[0]?.id || 0
                setMethod('sms')
                setPhoneId(targetPhone)
                setError('')
              }}
            >
              手机短信
            </button>
          </div>
        </div>
      )}
      {otpRequired && (method === 'sms' || method === 'voice') && phones.length > 0 && (
        <div className="form-field">
          <label htmlFor="icloud-login-phone">接收短信手机号</label>
          <div className="twofa-phone-row">
            <select
              id="icloud-login-phone"
              value={phoneId}
              disabled={sendingCode || submitting}
              onChange={(e) => setPhoneId(Number(e.target.value))}
            >
              {phones.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.number_with_dial_code || `受信任手机号 #${p.id}`}
                </option>
              ))}
            </select>
            <button
              type="button"
              disabled={sendingCode || submitting || phoneId <= 0}
              onClick={() => void handleSendCode('sms', phoneId)}
            >
              {sendingCode ? '发送中…' : '发送短信验证码'}
            </button>
          </div>
        </div>
      )}
      {otpRequired && method === 'trusteddevice' && hasTrustedDevices && phones.length > 0 && (
        <div className="twofa-resend-row">
          <button
            type="button"
            disabled={sendingCode || submitting}
            onClick={() => void handleSendCode('trusteddevice', 0)}
          >
            {sendingCode ? '推送中…' : '重新推送到设备'}
          </button>
        </div>
      )}
      {otpRequired && (
        <div className="form-field">
          <label htmlFor="icloud-login-otp">验证码</label>
          <input
            id="icloud-login-otp"
            type="text"
            inputMode="numeric"
            maxLength={6}
            value={otp}
            onChange={(e) => setOtp(e.target.value.replace(/\D/g, ''))}
            autoComplete="one-time-code"
          />
        </div>
      )}
      <div className="form-actions">
        <button onClick={handleClose}>取消</button>
        <button className="primary" onClick={() => void handleSubmit()} disabled={submitting || sendingCode}>
          {submitting ? '登录中…' : otpRequired ? '验证' : '登录'}
        </button>
      </div>
    </Dialog>
  )
}
