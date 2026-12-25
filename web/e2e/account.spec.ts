import { expect, test } from '@playwright/test'
import { emailLink } from './mailpit'

// The main flow of an account. The full journey and the recovery are slice 70.
test('AC-WEB-01: sign up, verify, log in, reload and log out', async ({ page, request }) => {
  // Unique to each run, since the environment keeps its data.
  const email = `e2e-${crypto.randomUUID()}@mail.example`
  const password = `e2e-${crypto.randomUUID()}`

  await page.goto('/signup')
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  // A password field has no role.
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByLabel('Confirm password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page.getByRole('heading', { name: 'Check your email' })).toBeVisible()

  await page.goto(await emailLink(request, email))
  await expect(page.getByText('Your email is verified.')).toBeVisible()
  await expect(page).toHaveURL('/verify-email')

  await page.getByRole('main').getByRole('link', { name: 'Log in' }).click()
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Log in' }).click()
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: email }).click()

  await page.reload()
  await expect(page.getByRole('heading', { name: 'Account' })).toBeVisible()
  await expect(page.getByRole('definition').filter({ hasText: email })).toBeVisible()
  await expect(page.getByRole('definition').filter({ hasText: /Verified$/ })).toBeVisible()

  await page.getByRole('button', { name: 'Log out' }).click()
  await expect(page.getByRole('heading', { name: 'Log in' })).toBeVisible()
  await page.goto('/account')
  await expect(page).toHaveURL('/login?returnTo=%2Faccount')
})
