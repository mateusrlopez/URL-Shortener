import { expect, test } from '@playwright/test'
import { emailLink } from './mailpit'

// The main flow of the metrics.
test('AC-WEB-04: a visit of a link shows in the sentence, the chart, the rankings and the list', async ({
  page,
  context,
  request,
  baseURL,
}) => {
  // Unique to each run, since the environment keeps its data.
  const run = crypto.randomUUID().slice(0, 18)
  const email = `e2e-${run}@mail.example`
  const password = `e2e-${crypto.randomUUID()}`
  const alias = `e2e-${run}`
  const { port } = new URL(baseURL!)
  // A name of this machine that is not of the shortener, so that following the
  // redirect calls no outside address.
  const destination = `http://destination.localhost:${port}/e2e/${run}`

  await page.goto('/signup')
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByLabel('Confirm password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page.getByRole('heading', { name: 'Check your email' })).toBeVisible()
  await page.goto(await emailLink(request, email))
  await expect(page.getByText('Your email is verified.')).toBeVisible()
  await page.goto('/login')
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Log in' }).click()
  await expect(page.getByText('No links yet')).toBeVisible()

  await page.getByRole('textbox', { name: 'Destination' }).fill(destination)
  await page.getByRole('button', { name: 'Add alias or expiration' }).click()
  await page.getByRole('textbox', { name: 'Alias' }).fill(alias)
  await page.getByRole('button', { name: 'Create link' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Your link is ready.' })).toBeVisible()
  await page.getByRole('list', { name: 'Your links' }).getByRole('link').first().click()
  await expect(page.getByText(/^No visits since /)).toBeVisible()
  await expect(page.getByRole('group', { name: 'Group visits' })).toBeHidden()

  const visitor = await context.newPage()
  await visitor.goto(`http://s.localhost:${port}/a/${alias}`)
  await expect(visitor).toHaveURL(destination)

  // The page reads once, so it is opened again when the visit is stored, which
  // takes up to 2 s (AC-EVT-04).
  const summary = `/api/v1${new URL(page.url()).pathname}/metrics/summary`
  await expect
    .poll(async () => ((await (await page.request.get(summary)).json()) as { totalVisits: number }).totalVisits, {
      timeout: 5000,
      intervals: [250],
    })
    .toBe(1)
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
  await expect(
    page
      .getByRole('list', { name: /^Visits per hour on / })
      .getByRole('listitem')
      .filter({ hasText: ': 1 visit so far' }),
  ).toHaveCount(1)
  await expect(page.getByRole('list', { name: 'Referrer domains' }).getByRole('listitem')).toHaveText(/No referrer.*1/)
  for (const name of ['Browsers', 'Operating systems', 'Devices']) {
    await expect(page.getByRole('list', { name }).getByRole('listitem')).toHaveCount(1)
  }
  const row = page.getByRole('region', { name: 'Individual visits' }).getByRole('row').nth(1)
  // The address is masked: what is hidden is an x (AC-DSH-05).
  await expect(row.getByRole('cell').first()).toHaveText(/^(\d+\.\d+\.\d+\.x|[0-9a-f:]+::x|x)$/)
})
