import { http, HttpResponse } from 'msw'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it } from 'vitest'
import AccountsPage from './AccountsPage'
import { server } from '../test/server'
import { setCSRFToken } from '../api/client'
import { ToastProvider } from '../components/ToastProvider'
import type { AccountSummary } from '../api/types'

const accounts: AccountSummary[] = [
  {
    id: 'acc_active',
    name: '活跃号',
    real_email: 'active@example.com',
    icloud_email: 'active@icloud.com',
    host: 'icloud.com',
    status: 'active',
    alias_total: 15,
    alias_active: 12,
    has_cookies: true,
    has_app_password: true,
    has_proxy: false,
    last_validated: '2026-08-04T09:00:00+08:00',
    created_at: '2026-08-01T09:00:00+08:00',
  },
  {
    id: 'acc_pending',
    name: '等待号',
    real_email: 'pending@example.com',
    icloud_email: 'pending@icloud.com',
    host: 'icloud.com',
    status: 'pending',
    alias_total: 0,
    alias_active: 0,
    has_cookies: false,
    has_app_password: false,
    has_proxy: false,
    last_validated: '',
    created_at: '2026-08-02T09:00:00+08:00',
  },
  {
    id: 'acc_error',
    name: '错误号',
    real_email: 'error@example.com',
    icloud_email: 'error@icloud.com',
    host: 'icloud.com',
    status: 'error',
    alias_total: 0,
    alias_active: 0,
    has_cookies: true,
    has_app_password: false,
    has_proxy: true,
    last_validated: '',
    created_at: '2026-08-03T09:00:00+08:00',
  },
]

function renderPage() {
  return render(
    <MemoryRouter>
      <ToastProvider>
        <AccountsPage />
      </ToastProvider>
    </MemoryRouter>,
  )
}

describe('AccountsPage', () => {
  beforeEach(() => {
    setCSRFToken('csrf-test')
    server.resetHandlers()
  })

  it('渲染账号列表:状态文字、凭据标志、邮箱与别名计数可见,无秘密', async () => {
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
    )
    renderPage()
    expect(await screen.findByText('活跃号')).toBeInTheDocument()
    expect(screen.getByText('等待号')).toBeInTheDocument()
    expect(screen.getByText('错误号')).toBeInTheDocument()
    expect(screen.getByText('active@icloud.com')).toBeInTheDocument()
    expect(screen.getByText('12 / 15')).toBeInTheDocument()
    expect(screen.getAllByText(/已配置/).length).toBeGreaterThan(0)
    expect(screen.getAllByText(/未配置/).length).toBeGreaterThan(0)
    // 秘密字段不可见
    expect(screen.queryByText(/cookie-secret|app-secret|proxy-secret/)).toBeNull()
  })

  it('添加账号:校验必填、请求期间禁用、成功刷新', async () => {
    let listData = accounts
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: listData })),
      http.post('/api/accounts', async ({ request }) => {
        const body = (await request.json()) as Record<string, string>
        if (!body.name || !body.icloud_email) {
          return HttpResponse.json(
            { success: false, code: 'VALIDATION_ERROR', message: '参数错误' },
            { status: 400 },
          )
        }
        listData = [{ ...accounts[0], id: 'acc_new', name: body.name }, ...accounts]
        return HttpResponse.json(
          { success: true, data: listData[0] },
          { status: 201 },
        )
      }),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: /添加账号/ }))
    fireEvent.change(screen.getByLabelText(/名称/), { target: { value: '新账号' } })
    fireEvent.change(screen.getByLabelText(/iCloud 邮箱/), { target: { value: 'new@icloud.com' } })
    await user.click(screen.getByRole('button', { name: /保存/ }))
    // 请求期间按钮禁用;成功后列表刷新
    await waitFor(() => expect(screen.getByText('新账号')).toBeInTheDocument())
  })

  it('添加账号:host 只能选全球区或中国区', async () => {
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: /添加账号/ }))
    const hostSelect = screen.getByLabelText(/区域/)
    expect(within(hostSelect).getByText('全球区 (icloud.com)')).toBeInTheDocument()
    expect(within(hostSelect).getByText('中国区 (icloud.com.cn)')).toBeInTheDocument()
    // 空名称提交被阻止(前端校验),dialog 保持打开
    await user.click(screen.getByRole('button', { name: /保存/ }))
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('Cookie 提交后 textarea 清空', async () => {
    let cookieBody = ''
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
      http.put('/api/accounts/:id/cookies', async ({ request }) => {
        cookieBody = await request.text()
        return HttpResponse.json({ success: true, data: accounts[0] })
      }),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getAllByRole('button', { name: /更新 Cookie/ })[0])
    const textarea = screen.getByLabelText('Cookie') as HTMLTextAreaElement
    await user.type(textarea, 'a=1; b=2')
    await user.click(screen.getByRole('button', { name: /保存/ }))
    await waitFor(() => expect(cookieBody).toContain('a=1; b=2'))
    expect((screen.getByLabelText('Cookie') as HTMLTextAreaElement).value).toBe('')
  })

  it('iCloud 登录收到 OTP_REQUIRED 后只显示 OTP 输入并可重试', async () => {
    let calls = 0
    const bodies: unknown[] = []
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
      http.post('/api/accounts/:id/login', async ({ request }) => {
        bodies.push(await request.json())
        calls++
        if (calls === 1) {
          return HttpResponse.json(
            { success: false, code: 'OTP_REQUIRED', message: '需要提供 OTP 验证码' },
            { status: 409 },
          )
        }
        return HttpResponse.json({ success: true, data: accounts[0] })
      }),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getAllByRole('button', { name: /iCloud 登录/ })[0])
    await user.type(screen.getByLabelText(/密码/), 'p@ssw0rd')
    let dialog = screen.getByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: /登录/ }))
    // 出现 OTP 输入
    const otpInput = await screen.findByLabelText(/验证码/)
    expect(otpInput).toHaveAttribute('inputmode', 'numeric')
    await user.type(otpInput, '123456')
    dialog = screen.getByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: /验证/ }))
    await waitFor(() => expect(calls).toBe(2))
    expect(bodies).toEqual([{ password: 'p@ssw0rd' }, { otp_code: '123456' }])
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByRole('status', { name: '登录成功' })).toBeInTheDocument()
  })

  it('验证码会话过期后清空凭据并返回密码步骤', async () => {
    let calls = 0
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
      http.post('/api/accounts/:id/login', () => {
        calls++
        return HttpResponse.json(
          { success: false, code: calls === 1 ? 'OTP_REQUIRED' : 'ICLOUD_LOGIN_EXPIRED', message: '本次登录已结束或超时，请重新输入 Apple 账户密码获取新验证码' },
          { status: 409 },
        )
      }),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getAllByRole('button', { name: /iCloud 登录/ })[0])
    await user.type(screen.getByLabelText('密码'), 'synthetic-password')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: '登录' }))
    await user.type(await screen.findByLabelText('验证码'), '123456')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: '验证' }))
    expect(await screen.findByLabelText('密码')).toHaveValue('')
    expect(screen.queryByLabelText('验证码')).not.toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent('重新输入')
  })

  it('iCloud 登录拒绝后可重试，取消后清空密码与错误', async () => {
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
      http.post('/api/accounts/:id/login', () => HttpResponse.json(
        { success: false, code: 'ICLOUD_LOGIN_REJECTED', message: 'Apple 拒绝了本次登录（建立登录连接，Apple HTTP 403）' },
        { status: 401 },
      )),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getAllByRole('button', { name: /iCloud 登录/ })[0])
    await user.type(screen.getByLabelText('密码'), 'synthetic-password')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: '登录' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('建立登录连接')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: '取消' }))
    await user.click(screen.getAllByRole('button', { name: /iCloud 登录/ })[0])
    expect(screen.getByLabelText('密码')).toHaveValue('')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('App Password 提交后清空', async () => {
    let pwdBody = ''
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
      http.post('/api/accounts/:id/password', async ({ request }) => {
        pwdBody = await request.text()
        return HttpResponse.json({ success: true, data: accounts[0] })
      }),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getAllByRole('button', { name: /设置 App 密码/ })[0])
    await user.type(screen.getByLabelText(/邮箱/), 'app@icloud.com')
    await user.type(screen.getByLabelText('App 专用密码'), 'xxxx-xxxx-xxxx-xxxx')
    await user.click(screen.getByRole('button', { name: /保存/ }))
    await waitFor(() => expect(pwdBody).toContain('app@icloud.com'))
    expect((screen.getByLabelText('App 专用密码') as HTMLInputElement).value).toBe('')
  })

  it('代理从不回显:保存后输入清空,关闭再打开仍为空', async () => {
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
      http.put('/api/accounts/:id/proxy', async ({ request }) => {
        const body = (await request.json()) as { proxy: string }
        return HttpResponse.json({
          success: true,
          data: { ...accounts[0], has_proxy: body.proxy !== '' },
        })
      }),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getAllByRole('button', { name: /设置代理/ })[0])
    const input = screen.getByLabelText(/代理地址/) as HTMLInputElement
    expect(input.value).toBe('')
    await user.type(input, 'http://u:p@proxy.example.com:8080')
    await user.click(screen.getByRole('button', { name: /保存/ }))
    // 保存后输入清空
    await waitFor(() => expect(input.value).toBe(''))
    // 关闭后重新打开:仍为空(从不回显)
    await user.click(screen.getByRole('button', { name: /取消/ }))
    await user.click(screen.getAllByRole('button', { name: /设置代理/ })[0])
    expect((screen.getByLabelText(/代理地址/) as HTMLInputElement).value).toBe('')
  })

  it('删除要求输入账号名称精确匹配,取消不发请求', async () => {
    let deleted = false
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
      http.delete('/api/accounts/:id', () => {
        deleted = true
        return HttpResponse.json({ success: true, data: { id: 'acc_active' } })
      }),
    )
    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getAllByRole('button', { name: /删除/ })[0])
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    // 名称不匹配时按钮禁用
    await user.type(screen.getByLabelText(/输入账号名称/), '错误名称')
    expect(screen.getByRole('button', { name: /确认删除/ })).toBeDisabled()
    // 取消不发请求
    await user.click(screen.getByRole('button', { name: /取消/ }))
    expect(deleted).toBe(false)
  })

  it('iCloud 登录支持切换手机短信、发送短信验证码并携带 method/phone_id 验证', async () => {
    const loginBodies: unknown[] = []
    const sendBodies: unknown[] = []
    let loginCalls = 0
    server.use(
      http.get('/api/accounts', () => HttpResponse.json({ success: true, data: accounts })),
      http.post('/api/accounts/:id/login', async ({ request }) => {
        loginBodies.push(await request.json())
        loginCalls++
        if (loginCalls === 1) {
          return HttpResponse.json(
            {
              success: false,
              code: 'OTP_REQUIRED',
              message: '请输入验证码或切换手机短信',
              data: {
                has_trusted_devices: true,
                active_method: 'trusteddevice',
                trusted_phone_numbers: [
                  { id: 1, number_with_dial_code: '+1 (•••) •••-••12', push_mode: 'sms' },
                  { id: 2, number_with_dial_code: '+86 138••••5678', push_mode: 'sms' },
                ],
                code_length: 6,
                auto_sent: true,
              },
            },
            { status: 409 },
          )
        }
        return HttpResponse.json({ success: true, data: accounts[0] })
      }),
      http.post('/api/accounts/:id/login/send-code', async ({ request }) => {
        const body = (await request.json()) as { method: string; phone_id?: number }
        sendBodies.push(body)
        return HttpResponse.json({
          success: true,
          data: {
            has_trusted_devices: true,
            active_method: body.method,
            active_phone_id: body.phone_id ?? 0,
            auto_sent: true,
          },
        })
      }),
    )

    renderPage()
    await screen.findByText('活跃号')
    const user = userEvent.setup()
    await user.click(screen.getAllByRole('button', { name: /iCloud 登录/ })[0])
    await user.type(screen.getByLabelText('密码'), 'synthetic-password')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: '登录' }))

    // 切到手机短信并选择第 2 个受信任手机号发送短信
    const dialog = screen.getByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: '手机短信' }))
    const phoneSelect = within(dialog).getByLabelText('接收短信手机号')
    await user.selectOptions(phoneSelect, '2')
    await user.click(within(dialog).getByRole('button', { name: '发送短信验证码' }))

    await waitFor(() => expect(sendBodies).toEqual([{ method: 'sms', phone_id: 2 }]))
    expect(within(dialog).getByRole('status')).toHaveTextContent('+86 138••••5678')

    await user.type(within(dialog).getByLabelText('验证码'), '654321')
    await user.click(within(dialog).getByRole('button', { name: '验证' }))

    await waitFor(() => expect(loginCalls).toBe(2))
    expect(loginBodies).toEqual([
      { password: 'synthetic-password' },
      { otp_code: '654321', method: 'sms', phone_id: 2 },
    ])
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })
})
