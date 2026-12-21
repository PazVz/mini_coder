import { expect, type APIRequestContext, type Page } from '@playwright/test'

export const useMailpit = process.env.MINICODER_BROWSER_MAILPIT === '1'
const mailpitAPI = 'http://127.0.0.1:8025/api/v1'

interface MessageSummary {
  ID: string
  Subject: string
}

export async function readMailpitText(
  request: APIRequestContext,
  email: string,
  subject: string,
): Promise<string> {
  let id = ''
  await expect(async () => {
    const result = await request.get(mailpitAPI + '/search', { params: { query: 'to:' + email } })
    expect(result.ok()).toBe(true)
    const { messages }: { messages: MessageSummary[] } = await result.json()
    const matching = messages.filter((message) => message.Subject === subject)
    expect(matching).toHaveLength(1)
    id = matching[0]!.ID
  }).toPass({ timeout: 5000 })

  const response = await request.get(mailpitAPI + '/message/' + id)
  expect(response.ok()).toBe(true)
  const message = await response.json()
  expect(message.From.Address).toBe('no-reply@example.test')
  expect(message.To.map((to: { Address: string }) => to.Address)).toEqual([email])
  return message.Text
}

export async function expectProofNotPersisted(page: Page, link: string) {
  const savedState = await page.evaluate(() =>
    JSON.stringify({
      local: Object.entries(localStorage),
      session: Object.entries(sessionStorage),
      history: history.state,
    }),
  )
  // Vue Router may persist scroll positions; email proofs must never be persisted.
  expect(savedState).not.toContain(new URLSearchParams(new URL(link).hash.slice(1)).get('token'))
}

export async function proofLink(
  request: APIRequestContext,
  email: string,
  subject: string,
  path: string,
): Promise<string> {
  let link: string
  if (useMailpit) {
    const body = await readMailpitText(request, email, subject)
    const urls = body.split(/\r?\n/).filter((line) => line.startsWith('http://'))
    expect(urls).toHaveLength(1)
    link = urls[0]!
  } else {
    link = ''
    await expect(async () => {
      const response = await request.get('/__test/mail', { params: { email } })
      expect(response.ok()).toBe(true)
      link = (await response.json()).link
      expect(link).not.toBe('')
    }).toPass({ timeout: 5000 })
  }
  const url = new URL(link)
  expect(url.origin).toBe(process.env.MINICODER_BROWSER_URL)
  expect(url.pathname).toBe(path)
  expect(url.hash.startsWith('#token=')).toBe(true)
  return link
}
