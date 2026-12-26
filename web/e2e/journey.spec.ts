import { expect, test } from '@playwright/test'
import { createLink, logIn, newAccount, signUp } from './steps'

// The full journey, from sign-up to a visit on the dashboard.
test('AC-WEB-01, AC-WEB-02, AC-WEB-04, AC-EVT-04: from sign-up to a visit on the dashboard', async ({
  page,
  context,
  request,
  baseURL,
}) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const account = newAccount()
  const alias = `e2e-${crypto.randomUUID().slice(0, 18)}`
  const { port } = new URL(baseURL!)
  const short = `s.localhost:${port}/a/${alias}`
  // A name of this machine that is not of the shortener, so that following the
  // redirect calls no outside address.
  const destination = `http://destination.localhost:${port}/e2e/${alias}?lang=en`

  await signUp(page, request, account)
  // The token has left the address.
  await expect(page).toHaveURL('/verify-email')
  await page.getByRole('main').getByRole('link', { name: 'Log in' }).click()
  await logIn(page, account)
  await expect(page.getByText('No links yet')).toBeVisible()

  await createLink(page, destination, alias)
  await expect(page.getByRole('status').filter({ hasText: 'Your link is ready.' })).toContainText(short)
  await page.getByRole('button', { name: 'Copy address' }).click()
  await expect(page.getByRole('button', { name: 'Copied' })).toBeVisible()
  const shortUrl = await page.evaluate(() => navigator.clipboard.readText())
  expect(shortUrl).toBe(`http://${short}`)

  await page.getByRole('list', { name: 'Your links' }).getByRole('link', { name: short }).click()
  await expect(page.getByRole('heading', { name: short })).toBeVisible()
  await expect(page.getByText(/^No visits since /)).toBeVisible()
  await expect(page.getByRole('group', { name: 'Group visits' })).toBeHidden()

  const summary = `/api/v1${new URL(page.url()).pathname}/metrics/summary`
  const visitor = await context.newPage()
  const redirect = visitor.waitForResponse(shortUrl)
  const arrival = visitor.goto(shortUrl)
  expect((await redirect).status()).toBe(302)
  const answered = Date.now()
  // The page reads once, so the API is asked until it has the visit, which is
  // what the page reads when it is opened again.
  await expect
    .poll(async () => ((await (await page.request.get(summary)).json()) as { totalVisits: number }).totalVisits, {
      // Longer than the limit, so that a late visit is measured and reported.
      timeout: 10_000,
      intervals: [50],
    })
    .toBe(1)
  const shown = Date.now() - answered
  console.log(`AC-EVT-04: the visit showed in the metrics ${shown} ms after the redirect`)
  expect(shown, 'milliseconds from the redirect to the visit in the metrics').toBeLessThanOrEqual(2000)
  await arrival
  await expect(visitor).toHaveURL(destination)

  await page.reload()
  await expect(page.getByText(/^1 visit since .*:\sit\swas\stoday\sat\s\d\d:\d\d\sUTC\.$/)).toBeVisible()
  await expect(page.getByText(/^1 visit from .* to .*, in UTC\.$/)).toBeVisible()
  await expect(page.getByRole('list', { name: 'Visits per day' }).getByRole('listitem').last()).toHaveText(
    /: 1 visit so far$/,
  )
  // The value over the last bar, which is at the edge, stays inside the chart.
  const chart = page.getByRole('group', { name: /^Visits per day\./ })
  await chart.focus()
  const value = (await chart.locator('[data-value]').boundingBox())!
  const bounds = (await chart.boundingBox())!
  expect(value.x + value.width).toBeLessThanOrEqual(bounds.x + bounds.width)
  await page.getByRole('button', { name: 'By hour' }).click()
  // Apart, because the hour may have turned between the visit and this read.
  const hours = page.getByRole('list', { name: /^Visits per hour on / }).getByRole('listitem')
  await expect(hours.filter({ hasText: /: 1 visit( so far)?$/ })).toHaveCount(1)
  await expect(hours.filter({ hasText: / so far$/ })).toHaveCount(1)
  await expect(page.getByRole('list', { name: 'Referrer domains' }).getByRole('listitem')).toHaveText(/No referrer.*1/)
  for (const name of ['Browsers', 'Operating systems', 'Devices']) {
    await expect(page.getByRole('list', { name }).getByRole('listitem')).toHaveCount(1)
  }
  const row = page.getByRole('region', { name: 'Individual visits' }).getByRole('row').nth(1)
  // The address is masked: what is hidden is an x (AC-DSH-05).
  await expect(row.getByRole('cell').first()).toHaveText(/^(\d+\.\d+\.\d+\.x|[0-9a-f:]+::x|x)$/)

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: account.email }).click()
  await expect(page.getByRole('heading', { name: 'Account' })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Account' })).toBeVisible()
  await expect(page.getByRole('definition').filter({ hasText: account.email })).toBeVisible()
  await expect(page.getByRole('definition').filter({ hasText: /Verified$/ })).toBeVisible()

  await page.getByRole('button', { name: 'Log out' }).click()
  await expect(page.getByRole('heading', { name: 'Log in' })).toBeVisible()
  await page.goto('/account')
  await expect(page).toHaveURL('/login?returnTo=%2Faccount')
})
