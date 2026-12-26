// What more than one test does, through the interface as a person does it.
import { expect, type APIRequestContext, type Page } from '@playwright/test'
import { emailLink } from './mailpit'

export interface Account {
  firstName: string
  lastName: string
  email: string
  password: string
}

// Unique to each run, since the environment keeps its data.
export function newPassword(): string {
  return `e2e-${crypto.randomUUID()}`
}

export function newAccount(): Account {
  return { firstName: 'Mariana', lastName: 'Costa', email: `e2e-${crypto.randomUUID()}@mail.example`, password: newPassword() }
}

// Ends on the page that says that the email is verified, without a session.
export async function signUp(page: Page, request: APIRequestContext, account: Account) {
  const { firstName, lastName, email, password } = account
  await page.goto('/signup')
  await page.getByRole('textbox', { name: 'First name' }).fill(firstName)
  await page.getByRole('textbox', { name: 'Last name' }).fill(lastName)
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  // A password field has no role.
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByLabel('Confirm password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page.getByRole('heading', { name: 'Check your email' })).toBeVisible()

  await page.goto(await emailLink(request, email, '/verify-email'))
  await expect(page.getByText('Your email is verified.')).toBeVisible()
}

// Sends the login form of the page, which may be refused: the caller says what
// it expects next.
export async function logIn(page: Page, { email, password }: Pick<Account, 'email' | 'password'>) {
  await page.getByRole('textbox', { name: 'Email' }).fill(email)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Log in' }).click()
}

// Sends the creation form of the links, with an alias.
export async function createLink(page: Page, destination: string, alias: string) {
  await page.getByRole('textbox', { name: 'Destination' }).fill(destination)
  await page.getByRole('button', { name: 'Add alias or expiration' }).click()
  await page.getByRole('textbox', { name: 'Alias' }).fill(alias)
  await page.getByRole('button', { name: 'Create link' }).click()
}
