import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { button, empty, fakeApi, field, heading, openApp, problem } from '../utils/testApp'

const password = 'a-password-of-12'
const difference = 'The passwords differ. Type the same one in both fields.'

interface Screen {
  path: string
  title: string
  session: 'none' | 'valid'
  first: string
  second: string
  others: Record<string, string>
  passwords: string[]
  submit: string
  route: string
  body: object
}

// The three screens that set a password.
const screens: Screen[] = [
  {
    path: '/signup',
    title: 'Sign up',
    session: 'none',
    first: 'Password',
    second: 'Confirm password',
    others: { 'First name': 'Ana', 'Last name': 'Souza', Email: 'ana@mail.example' },
    passwords: ['Password', 'Confirm password'],
    submit: 'Create account',
    route: 'POST /auth/signup',
    body: { firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', password },
  },
  {
    path: '/reset-password#token=the-token',
    title: 'Choose a new password',
    session: 'none',
    first: 'New password',
    second: 'Confirm new password',
    others: {},
    passwords: ['New password', 'Confirm new password'],
    submit: 'Change password',
    route: 'POST /auth/password-reset',
    body: { token: 'the-token', password },
  },
  {
    path: '/account',
    title: 'Account',
    session: 'valid',
    first: 'New password',
    second: 'Confirm new password',
    others: { 'Current password': 'the-current-one' },
    passwords: ['Current password', 'New password', 'Confirm new password'],
    submit: 'Change password',
    route: 'PUT /account/password',
    body: { currentPassword: 'the-current-one', newPassword: password },
  },
]

async function type(values: Record<string, string>) {
  for (const [label, value] of Object.entries(values)) {
    await userEvent.type(field(label), value)
  }
}

describe.each(screens)('AC-WEB-01: the passwords of $path', (page) => {
  async function open() {
    const api = fakeApi({ session: page.session })
    // Fails, so that the form stays on the screen.
    api.on(page.route, () => problem(500, 'internal_error'))
    openApp(page.path)
    await heading(page.title)
    await type(page.others)
    return api
  }

  it('are hidden at first, and each has a button that shows and hides it alone', async () => {
    const api = await open()

    for (const label of page.passwords) {
      const name = label.toLowerCase()
      expect(field(label).type).toBe('password')
      const autocomplete = field(label).autocomplete
      await userEvent.type(field(label), 'typed')
      field(label).setSelectionRange(2, 2)
      field(label).focus()

      await userEvent.click(button(`Show ${name}`))

      expect(field(label).type).toBe('text')
      expect(field(label).value).toContain('typed')
      expect(field(label).autocomplete).toBe(autocomplete)
      expect(field(label).getAttribute('spellcheck')).toBe('false')
      expect(document.activeElement).toBe(field(label))
      expect(field(label).selectionStart).toBe(2)
      expect(screen.getByText(`The ${name} is shown.`).getAttribute('role')).toBe('status')
      for (const other of page.passwords.filter((candidate) => candidate !== label)) {
        expect(field(other).type).toBe('password')
      }

      await userEvent.click(button(`Hide ${name}`))

      expect(field(label).type).toBe('password')
      expect(screen.getByText(`The ${name} is hidden.`)).toBeDefined()
    }
    expect(api.sent(page.route)).toEqual([])
    expect(screen.queryByText(difference)).toBeNull()
  })

  it('are shown by keyboard, and hidden again when the form is sent', async () => {
    await open()
    await type(Object.fromEntries(page.passwords.filter((label) => label !== 'Current password').map((l) => [l, password])))
    const toggle = button(`Show ${page.first.toLowerCase()}`)
    toggle.focus()

    await userEvent.keyboard('{Enter}')

    expect(field(page.first).type).toBe('text')
    expect(document.activeElement).toBe(toggle)
    await userEvent.click(button(page.submit))
    await screen.findByRole('alert')
    expect(field(page.first).type).toBe('password')
    expect(field(page.first).value).toBe(password)
  })

  it('must be the same: the difference is next to the second one and nothing is sent', async () => {
    const api = await open()
    await type({ [page.first]: password, [page.second]: `${password}x` })

    await userEvent.click(button(page.submit))

    expect(field(page.second).getAttribute('aria-invalid')).toBe('true')
    expect(field(page.first).getAttribute('aria-invalid')).toBeNull()
    expect(screen.getByText(difference)).toBeDefined()
    expect(document.activeElement).toBe(field(page.second))
    expect(api.sent(page.route)).toEqual([])

    // The message leaves once corrected, and the focus stays where it is.
    await userEvent.type(field(page.second), '{Backspace}')
    expect(screen.queryByText(difference)).toBeNull()
    expect(document.activeElement).toBe(field(page.second))

    api.on(page.route, () => empty(page.path === '/signup' ? 202 : 204))
    await userEvent.click(button(page.submit))
    await waitFor(() => expect(api.sent(page.route)).toEqual([{ route: page.route, body: page.body }]))
  })

  it('reports an error of the first one before a difference', async () => {
    const api = await open()
    await type({ [page.first]: 'short', [page.second]: 'another' })

    await userEvent.click(button(page.submit))

    expect(screen.getByText('Use at least 12 characters.')).toBeDefined()
    expect(screen.queryByText(difference)).toBeNull()
    expect(document.activeElement).toBe(field(page.first))
    expect(api.sent(page.route)).toEqual([])
  })

  it('asks for each of the two when both are empty', async () => {
    const api = await open()

    await userEvent.click(button(page.submit))

    expect(screen.getByText('Choose a password.')).toBeDefined()
    expect(screen.getByText('Type the new password again.')).toBeDefined()
    expect(api.sent(page.route)).toEqual([])
  })

  it('asks for the second one', async () => {
    const api = await open()
    await type({ [page.first]: password })

    await userEvent.click(button(page.submit))

    expect(screen.getByText('Type the new password again.')).toBeDefined()
    expect(api.sent(page.route)).toEqual([])
  })
})

describe('AC-WEB-01: the login', () => {
  it('has neither a button to show the password nor a second one', async () => {
    fakeApi()
    openApp('/login')
    await heading('Log in')

    expect(field('Password').type).toBe('password')
    expect(screen.queryByRole('button', { name: /^(Show|Hide)/ })).toBeNull()
    expect(screen.queryByLabelText(/^Confirm/)).toBeNull()
  })
})

describe('AC-WEB-01: correcting the second password', () => {
  it('leaves the focus there while another field still has an error', async () => {
    fakeApi()
    openApp('/signup')
    await heading('Sign up')
    await type({ 'First name': 'Ana', 'Last name': 'Souza', Password: password, 'Confirm password': password.slice(0, -1) })
    await userEvent.click(button('Create account'))
    expect(document.activeElement).toBe(field('Email'))

    await userEvent.type(field('Confirm password'), password.slice(-1))

    expect(screen.queryByText(difference)).toBeNull()
    expect(screen.getByText('Enter your email.')).toBeDefined()
    expect(document.activeElement).toBe(field('Confirm password'))
  })
})
