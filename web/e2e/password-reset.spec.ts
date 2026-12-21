import { expect, test } from '@playwright/test'
import { expectProofNotPersisted, proofLink } from './mailbox'

test('recover a verified account and sign in again with the new password', async ({
  page,
  request,
}) => {
  const email = process.env.MINICODER_BROWSER_RECOVERY_EMAIL!
  // This API context represents a second device with an existing session.
  const session = await request.post('/api/v1/auth/login', {
    data: { username: 'recover-user', password: 'browser-old-password' },
  })
  expect(session.status()).toBe(200)

  await page.goto('/auth/login')
  await page.getByRole('link', { name: '忘记密码？' }).click()
  await page.getByLabel('邮箱', { exact: true }).fill(email)
  await page.getByRole('button', { name: '发送重置邮件' }).click()
  await expect(page.getByRole('status')).toContainText('如果该邮箱可用于找回密码')
  const link = await proofLink(request, email, '重置 mini_coder 密码', '/auth/reset-password')
  await page.goto(link)
  await expect(page).toHaveURL(/\/auth\/reset-password$/)
  await expectProofNotPersisted(page, link)
  await page.reload()
  await expect(page.getByText('链接缺少验证信息，请从邮件重新打开。')).toBeVisible()
  await expect(page.getByLabel('新密码')).toHaveCount(0)
  await page.goto(link)
  await expect(page).toHaveURL(/\/auth\/reset-password$/)
  await expectProofNotPersisted(page, link)
  expect((await request.get('/api/v1/auth/me')).status()).toBe(200)
  await page.getByLabel('新密码').fill('browser-recovered-password')
  await page.getByRole('button', { name: '保存新密码' }).click()
  await expect(page.getByRole('status')).toContainText('密码已重置')
  expect((await request.get('/api/v1/auth/me')).status()).toBe(401)
  expect(
    (await page.context().cookies()).some((cookie) => cookie.name === 'minicoder_session'),
  ).toBe(false)

  await page.getByRole('link', { name: '返回登录' }).click()
  await page.getByLabel('用户名', { exact: true }).fill('recover-user')
  await page.getByLabel('密码', { exact: true }).fill('browser-old-password')
  await page.getByRole('button', { name: '登录', exact: true }).click()
  await expect(page.getByRole('alert')).toContainText('用户名或密码错误')
  await page.getByLabel('密码', { exact: true }).fill('browser-recovered-password')
  await page.getByRole('button', { name: '登录', exact: true }).click()
  await expect(page).toHaveURL(/\/account$/)
  await expect(page.getByText(email)).toBeVisible()

  await page.goto(link)
  await page.getByLabel('新密码').fill('another-recovered-password')
  await page.getByRole('button', { name: '保存新密码' }).click()
  await expect(page.getByRole('alert')).toContainText('验证链接无效或已过期')
})
