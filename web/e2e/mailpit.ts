import { expect, type APIRequestContext } from '@playwright/test'

// Mailpit receives the email of the local environment.
const mailpit = `http://127.0.0.1:${process.env.MAILPIT_PORT || 8025}/api/v1`

// The link to this page in an email sent to this address. Email is sent in the
// background, and an address gets more than one: this waits for the one that
// leads to the page, whatever the order.
export async function emailLink(
  request: APIRequestContext,
  address: string,
  page: '/verify-email' | '/reset-password',
): Promise<string> {
  let link: string | undefined
  await expect
    .poll(
      async () => {
        const response = await request.get(`${mailpit}/search`, { params: { query: `to:"${address}"` } })
        const { messages } = (await response.json()) as { messages: { ID: string }[] }
        for (const { ID } of messages) {
          const message = await request.get(`${mailpit}/message/${ID}`)
          const { Text } = (await message.json()) as { Text: string }
          const found = /http:\/\/\S+#token=\S+/.exec(Text)?.[0]
          if (found && new URL(found).pathname === page) {
            link = found
          }
        }
        // Not the link itself: a failure would show its token.
        return link !== undefined
      },
      { message: `no email with a link to ${page} arrived`, timeout: 15_000 },
    )
    .toBe(true)
  return link!
}
