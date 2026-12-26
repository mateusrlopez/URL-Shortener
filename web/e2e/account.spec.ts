import { expect, test, type Page } from '@playwright/test'
import { emailLink } from './mailpit'
import { logIn, newAccount, newPassword, signUp, type Account } from './steps'

// The two ways to a new password. Sign-up, verification, login and logout are
// in the journey.

// Ends the access token of this browser, as 15 minutes would, and opens the page
// again: only a session that was not revoked gets another (AC-AUT-11).
async function reopenWithoutAccessToken(page: Page) {
  await page.context().clearCookies({ name: 'access_token' })
  await page.reload()
}

const passwordChanged = 'Your password was changed and every session has ended. Log in with the new password.'

// On the login page: the old password is refused, and the new one works.
async function expectOnlyNewPassword(page: Page, old: Account, password: string) {
  await logIn(page, old)
  await expect(page.getByText('The email or the password is incorrect.')).toBeVisible()
  await logIn(page, { email: old.email, password })
  await expect(page.getByText('No links yet')).toBeVisible()
}

test('AC-WEB-01, AC-AUT-09, AC-AUT-11: recover a forgotten password', async ({ page, browser, request }) => {
  const account = newAccount()
  const password = newPassword()
  await signUp(page, request, account)

  const elsewhere = await (await browser.newContext()).newPage()
  await elsewhere.goto('/login')
  await logIn(elsewhere, account)
  await expect(elsewhere.getByText('No links yet')).toBeVisible()
  // The session is renewed while it is not revoked.
  await reopenWithoutAccessToken(elsewhere)
  await expect(elsewhere.getByText('No links yet')).toBeVisible()

  await page.goto('/login')
  await page.getByRole('link', { name: 'Forgot your password?' }).click()
  // The login has an Email field too: this waits until it is gone.
  await expect(page.getByRole('heading', { name: 'Reset your password' })).toBeVisible()
  await page.getByRole('textbox', { name: 'Email' }).fill(account.email)
  await page.getByRole('button', { name: 'Send reset email' }).click()
  await expect(page.getByRole('heading', { name: 'Check your email' })).toBeVisible()

  const link = await emailLink(request, account.email, '/reset-password')
  async function choose(chosen: string) {
    await page.goto(link)
    await page.getByLabel('New password', { exact: true }).fill(chosen)
    await page.getByLabel('Confirm new password', { exact: true }).fill(chosen)
    await page.getByRole('button', { name: 'Change password' }).click()
  }
  await choose(password)
  await expect(page.getByText(passwordChanged)).toBeVisible()

  await reopenWithoutAccessToken(elsewhere)
  await expect(elsewhere).toHaveURL('/login?returnTo=%2F')

  // The link works once.
  await choose(newPassword())
  await expect(page.getByText('This password reset email is no longer valid.')).toBeVisible()

  await page.getByRole('link', { name: 'Back to log in' }).click()
  await expectOnlyNewPassword(page, account, password)
})

test('AC-WEB-01, AC-AUT-10, AC-AUT-11: change the password', async ({ page, browser, request }) => {
  const account = newAccount()
  const password = newPassword()
  await signUp(page, request, account)
  await page.goto('/login')
  await logIn(page, account)
  await expect(page.getByText('No links yet')).toBeVisible()

  const elsewhere = await (await browser.newContext()).newPage()
  await elsewhere.goto('/login')
  await logIn(elsewhere, account)
  await expect(elsewhere.getByText('No links yet')).toBeVisible()
  // The session is renewed while it is not revoked.
  await reopenWithoutAccessToken(elsewhere)
  await expect(elsewhere.getByText('No links yet')).toBeVisible()

  // Who holds the cookies of this very session, to see that it ends too.
  const context = await browser.newContext()
  await context.addCookies(await page.context().cookies())
  const copy = await context.newPage()
  await copy.goto('/')
  await expect(copy.getByText('No links yet')).toBeVisible()
  // It holds what renews the session, and not only the access token.
  await reopenWithoutAccessToken(copy)
  await expect(copy.getByText('No links yet')).toBeVisible()

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: `${account.firstName} ${account.lastName}` }).click()
  await page.getByLabel('Current password', { exact: true }).fill(account.password)
  await page.getByLabel('New password', { exact: true }).fill(password)
  await page.getByLabel('Confirm new password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Change password' }).click()
  await expect(page.getByText(passwordChanged)).toBeVisible()
  // The cookies of this browser are cleared, so it has no session at once.
  await page.goto('/account')
  await expect(page).toHaveURL('/login?returnTo=%2Faccount')

  for (const other of [elsewhere, copy]) {
    await reopenWithoutAccessToken(other)
    await expect(other).toHaveURL('/login?returnTo=%2F')
  }

  await page.goto('/login')
  await expectOnlyNewPassword(page, account, password)
})
