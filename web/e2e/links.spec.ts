import { expect, test } from '@playwright/test'
import { createLink, logIn, newAccount, signUp } from './steps'

// The end of a link. Its creation and copy are in the journey.
test('AC-WEB-02, AC-WEB-03: find a link in the list and deactivate it', async ({
  page,
  context,
  request,
  baseURL,
}) => {
  const account = newAccount()
  const alias = `e2e-${crypto.randomUUID().slice(0, 18)}`
  const { port } = new URL(baseURL!)
  const short = `s.localhost:${port}/a/${alias}`
  // A name of this machine that is not of the shortener, so that following the
  // redirect calls no outside address.
  const destination = `http://destination.localhost:${port}/e2e/${alias}`

  await signUp(page, request, account)
  await page.goto('/')
  await expect(page).toHaveURL('/login?returnTo=%2F')
  await logIn(page, account)
  await expect(page.getByText('No links yet')).toBeVisible()
  await createLink(page, destination, alias)
  await expect(page.getByRole('status').filter({ hasText: 'Your link is ready.' })).toBeVisible()

  // It redirects, and is cached, before it is deactivated.
  const visitor = await context.newPage()
  await visitor.goto(`http://${short}`)
  await expect(visitor).toHaveURL(destination)

  await page.reload()
  await page.getByRole('list', { name: 'Your links' }).getByRole('link', { name: short }).click()
  await expect(page.getByRole('heading', { name: short })).toBeVisible()
  await expect(page.getByRole('definition').filter({ hasText: destination })).toBeVisible()
  await page.getByRole('button', { name: 'Deactivate' }).click()
  const dialog = page.getByRole('dialog', { name: 'Deactivate this link?' })
  await expect(dialog).toContainText('This is permanent.')
  await expect(dialog).toContainText('up to 5 seconds')
  await dialog.getByRole('button', { name: 'Deactivate link' }).click()
  await expect(page.getByText('Link deactivated.')).toBeVisible()
  await expect(page.getByRole('main').getByText('Deactivated', { exact: true }).filter({ visible: true })).toHaveCount(2)
  await expect(page.getByRole('button', { name: 'Deactivate' })).toBeHidden()

  // Within 5 s of the confirmation (AC-RED-07).
  await expect
    .poll(async () => (await visitor.goto(`http://${short}`))?.status(), { timeout: 5000, intervals: [250] })
    .toBe(410)

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'URL Shortener' }).click()
  await expect(
    page.getByRole('listitem').filter({ has: page.getByRole('link', { name: short }) }),
  ).toContainText('Deactivated')
})
