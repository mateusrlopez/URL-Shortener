import { expect, test } from '@playwright/test'
import { emailLink } from './mailpit'

// The main flow of the links.
test('AC-WEB-02, AC-WEB-03: create a link, copy it, visit it, find it and deactivate it', async ({
  page,
  context,
  request,
  baseURL,
}) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  // Unique to each run, since the environment keeps its data.
  const run = crypto.randomUUID().slice(0, 18)
  const email = `e2e-${run}@mail.example`
  const password = `e2e-${crypto.randomUUID()}`
  const alias = `e2e-${run}`
  const { port } = new URL(baseURL!)
  const short = `s.localhost:${port}/a/${alias}`
  // A name of this machine that is not of the shortener, so that following the
  // redirect calls no outside address.
  const destination = `http://destination.localhost:${port}/e2e/${run}?lang=en`

  await page.goto('/signup')
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByLabel('Confirm password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page.getByRole('heading', { name: 'Check your email' })).toBeVisible()
  await page.goto(await emailLink(request, email))
  await expect(page.getByText('Your email is verified.')).toBeVisible()

  await page.goto('/')
  await expect(page).toHaveURL('/login?returnTo=%2F')
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Log in' }).click()
  await expect(page.getByText('No links yet')).toBeVisible()

  await page.getByRole('textbox', { name: 'Destination' }).fill(destination)
  await page.getByRole('button', { name: 'Add alias or expiration' }).click()
  await page.getByRole('textbox', { name: 'Alias' }).fill(alias)
  await page.getByRole('button', { name: 'Create link' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Your link is ready.' })).toContainText(short)
  await page.getByRole('button', { name: 'Copy address' }).click()
  await expect(page.getByRole('button', { name: 'Copied' })).toBeVisible()
  const shortUrl = await page.evaluate(() => navigator.clipboard.readText())
  expect(shortUrl).toBe(`http://${short}`)

  const visitor = await context.newPage()
  await visitor.goto(shortUrl)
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
    .poll(async () => (await visitor.goto(shortUrl))?.status(), { timeout: 5000, intervals: [250] })
    .toBe(410)

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'URL Shortener' }).click()
  await expect(
    page.getByRole('listitem').filter({ has: page.getByRole('link', { name: short }) }),
  ).toContainText('Deactivated')
})
