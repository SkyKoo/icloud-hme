/**
 * API 类型定义——与 internal/server 冻结契约保持一致。
 */

/** 统一响应包裹 */
export interface ApiResponse<T> {
  success: boolean
  data?: T
  code?: string
  message?: string
}

/** 账号安全摘要(无秘密字段) */
export interface AccountSummary {
  id: string
  name: string
  real_email: string
  icloud_email: string
  host: string
  status: 'active' | 'pending' | 'error' | string
  alias_total: number
  alias_active: number
  has_cookies: boolean
  has_app_password: boolean
  has_proxy: boolean
  mailbox?: MailboxSummary
  last_validated: string
  status_message?: string
  created_at: string
}

export interface MailboxSummary {
  provider: string
  email: string
  imap_host: string
  imap_port: number
}

/** HME 别名(iCloud 返回字段风格为 camelCase) */
export interface Alias {
  email: string
  anonymousId: string
  label: string
  active: boolean
  createdAt?: string
}

export type MailFolder = 'inbox' | 'junk'
export type MailFolderScope = MailFolder | 'all'

/** 邮件摘要 */
export interface InboxMessage {
  folder?: MailFolder
  id: string
  from: string
  to: string
  subject: string
  date: string
  preview: string
}

export interface FullMessage extends InboxMessage {
  body: string
  content_type: string
}

/** 收件箱查询结果 */
export interface InboxResult {
  folder?: MailFolderScope
  account_id: string
  alias?: string
  count: number
  messages: InboxMessage[]
  method: 'imap' | 'web_api'
}

/** 登录响应 */
export interface LoginResult {
  csrf_token: string
  expires_at: string
}

/** Apple 受信任手机号（脱敏） */
export interface TrustedPhone {
  id: number
  number_with_dial_code: string
  push_mode?: 'sms' | 'voice' | string
}

/** Apple 2FA 可用通道 */
export interface TwoFactorOptions {
  has_trusted_devices: boolean
  trusted_phone_numbers?: TrustedPhone[]
  active_method: 'trusteddevice' | 'sms' | 'voice' | string
  active_phone_id?: number
  code_length?: number
  auto_sent?: boolean
}
