import { basePath } from '../basePath'
import type { ApiResponse } from './types'

/** CSRF token,仅存 React 内存状态 */
let csrfToken: string | null = null

/** 全局 401 回调(由 AuthProvider 注册,避免循环 import) */
let unauthorizedHandler: (() => void) | null = null

/** 注册全局 401 回调 */
export function registerUnauthorizedHandler(handler: (() => void) | null): void {
  unauthorizedHandler = handler
}

/** 设置内存 CSRF token(由 AuthProvider 管理) */
export function setCSRFToken(token: string | null): void {
  csrfToken = token
}

/** ApiError 携带 HTTP 状态、稳定错误码与可选结构化数据（如 2FA 通道） */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly data?: unknown

  constructor(status: number, code: string, message: string, data?: unknown) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.data = data
  }
}

interface RequestOptions extends Omit<RequestInit, 'body'> {
  body?: unknown
  signal?: AbortSignal
}

/**
 * 唯一的 fetch 入口。
 *
 * 统一设置 Accept、JSON Content-Type 与 credentials: same-origin;
 * 非 GET/HEAD/OPTIONS 自动携带 X-CSRF-Token;管理台会话失效时触发 onUnauthorized。
 */
export async function request<T>(
  path: string,
  init?: RequestOptions,
  onUnauthorized?: () => void,
): Promise<T> {
  const headers = new Headers(init?.headers)
  headers.set('Accept', 'application/json')
  headers.set('Content-Type', 'application/json')

  const method = (init?.method ?? 'GET').toUpperCase()
  if (method !== 'GET' && method !== 'HEAD' && method !== 'OPTIONS' && csrfToken) {
    headers.set('X-CSRF-Token', csrfToken)
  }

  let body: BodyInit | undefined
  if (init?.body !== undefined) {
    body = typeof init.body === 'string' ? init.body : JSON.stringify(init.body)
  }

  let resp: Response
  try {
    resp = await fetch(basePath() + path.replace(/^\//, ''), {
      ...init,
      method,
      headers,
      body,
      credentials: 'same-origin',
    })
  } catch {
    throw new ApiError(0, 'NETWORK_ERROR', '网络连接失败，请检查服务状态')
  }

  let payload: ApiResponse<T> | null = null
  try {
    const parsed: unknown = await resp.json()
    if (parsed !== null && typeof parsed === 'object' && !Array.isArray(parsed)) {
      payload = parsed as ApiResponse<T>
    }
  } catch {
    // 代理可能返回 HTML 错误页，仍按 HTTP 状态提供可操作的提示。
  }

  // iCloud 与管理台是两套会话；更新 iCloud 凭据需要继续保留管理台登录。
  if (resp.status === 401 && !['UPSTREAM_UNAUTHORIZED', 'OTP_INVALID', 'ICLOUD_LOGIN_REJECTED'].includes(payload?.code ?? '')) {
    onUnauthorized?.()
    unauthorizedHandler?.()
  }

  if (!resp.ok || payload?.success === false) {
    const gatewayError = resp.status >= 500
    throw new ApiError(
      resp.status,
      typeof payload?.code === 'string' ? payload.code : gatewayError ? 'GATEWAY_ERROR' : 'INTERNAL_ERROR',
      typeof payload?.message === 'string' && payload.message
        ? payload.message
        : gatewayError ? `服务暂时不可用（HTTP ${resp.status}），请稍后重试` : '请求失败',
      payload?.data,
    )
  }
  if (payload?.success !== true) {
    throw new ApiError(resp.status, 'INVALID_RESPONSE', '服务返回了无效响应，请刷新后重试')
  }
  return payload.data as T
}
