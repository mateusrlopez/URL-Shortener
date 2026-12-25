// The login and the verification screen, where they differ from the mockups.
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { button, empty, fakeApi, field, heading, held, offline, openApp, problem } from '../utils/testApp'
import { resentWithoutSession } from '../utils/words'

describe('AC-WEB-01: a verification email that expired or was used', () => {
  async function open(session?: 'valid') {
    const api = fakeApi({ session })
    api.on('POST /auth/verify-email', () => problem(422, 'invalid_token'))
    api.on('POST /auth/resend-verification', () => empty(202))
    openApp('/verify-email#token=used')
    await screen.findByText('This verification email has expired or was already used.')
    return api
  }

  it('is information, not an error, and leads to the login first', async () => {
    await open()

    const notice = screen.getByRole('status')
    expect(notice.textContent).toMatch(/^Already verified\? Log in/)
    expect(within(notice).getByRole('link', { name: 'Log in' }).getAttribute('href')).toBe('/login')
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Back to log in' })).toBeNull()
    expect(screen.queryByText(/is verified/)).toBeNull()
    expect(screen.getByText('If your email is not verified yet, send a new one.')).toBeDefined()
    expect(button('Resend email')).toBeDefined()
  })

  it('leads to the account with a session', async () => {
    await open('valid')

    const link = await screen.findByRole('link', { name: 'Go to your account' })
    expect(link.getAttribute('href')).toBe('/account')
    expect(screen.queryByRole('link', { name: 'Log in' })).toBeNull()
  })

  it('has the way to the login again once the notice gives way to another', async () => {
    await open()
    await userEvent.type(field('Email'), 'ana@mail.example')

    await userEvent.click(button('Resend email'))

    await screen.findByText(resentWithoutSession)
    expect(screen.getByRole('link', { name: 'Back to log in' })).toBeDefined()
  })
})

describe('AC-WEB-01: forgot password in the login', () => {
  it('is right below the password, after its error, and alone is the sign-up under the divider', async () => {
    fakeApi()
    openApp('/login')
    await heading('Log in')

    await userEvent.click(button('Log in'))

    const forgot = screen.getByRole('link', { name: 'Forgot your password?' })
    const follows = (first: Element, second: Element) =>
      !!(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING)
    expect(follows(screen.getByText('Enter your password.'), forgot)).toBe(true)
    expect(follows(forgot, button('Log in'))).toBe(true)
    expect(forgot.closest('form')).not.toBeNull()
    expect(screen.getByRole('link', { name: 'Create an account' }).closest('form')).toBeNull()
  })
})

describe('AC-WEB-06 (partial): a new attempt at verification', () => {
  it('shows the progress, announces the same failure again and keeps the focus', async () => {
    const api = fakeApi()
    api.on('POST /auth/verify-email', offline)
    openApp('/verify-email#token=t')
    const first = await screen.findByRole('alert')

    for (let attempt = 0; attempt < 2; attempt++) {
      const slow = held()
      api.on('POST /auth/verify-email', slow.handler)
      await userEvent.click(button('Try again'))

      expect(await screen.findByText('Verifying your email…')).toBeDefined()
      expect(screen.queryByRole('alert')).toBeNull()
      expect(document.activeElement).toBe(await heading('Verify your email'))
      slow.answer(problem(503, 'internal_error'))

      expect(await screen.findByRole('alert')).not.toBe(first)
      await waitFor(() => expect(document.activeElement).toBe(button('Try again')))
    }
  })
})
