import { expect, type APIRequestContext } from '@playwright/test'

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
    const response = await request.get('/__test/mail', { params: { email } })
    expect(response.ok()).toBe(true)
    link = (await response.json()).link
  }
  const url = new URL(link)
  expect(url.origin).toBe(process.env.MINICODER_BROWSER_URL)
  expect(url.pathname).toBe(path)
  expect(url.hash.startsWith('#token=')).toBe(true)
  return link
}
