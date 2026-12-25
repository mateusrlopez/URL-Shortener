import { expect, type APIRequestContext } from '@playwright/test'

// Mailpit receives the email of the local environment.
const mailpit = `http://127.0.0.1:${process.env.MAILPIT_PORT || 8025}/api/v1`

// The link of the email sent to this address, which is sent in the background.
export async function emailLink(request: APIRequestContext, address: string): Promise<string> {
  let id: string | undefined
  await expect
    .poll(
      async () => {
        const response = await request.get(`${mailpit}/search`, { params: { query: `to:"${address}"` } })
        const { messages } = (await response.json()) as { messages: { ID: string }[] }
        id = messages[0]?.ID
        return id
      },
      { message: 'no email arrived', timeout: 15_000 },
    )
    .toBeDefined()
  const response = await request.get(`${mailpit}/message/${id}`)
  const { Text } = (await response.json()) as { Text: string }
  const link = /http:\/\/\S+#token=\S+/.exec(Text)?.[0]
  if (!link) {
    throw new Error('the email has no link')
  }
  return link
}
