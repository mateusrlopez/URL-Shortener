import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { button, empty, fakeApi, field, heading, held, invalid, offline, openApp, problem } from '../utils/testApp'
import { resentWithoutSession } from '../utils/words'

const password = 'a-password-of-12'
const names = { 'First name': 'Ana', 'Last name': 'Souza' }

async function fill(values: Record<string, string>) {
  for (const [label, value] of Object.entries(values)) {
    await userEvent.type(field(label), value)
  }
}

interface Form {
  path: string
  title: string
  route: string
  values: Record<string, string>
  submit: string
  body: object
  session?: 'valid'
}

// Each screen that sends a form, with what fills it and where it sends.
const forms: Form[] = [
  {
    path: '/login',
    title: 'Log in',
    route: 'POST /auth/login',
    values: { Email: 'ana@mail.example', Password: password },
    submit: 'Log in',
    body: { email: 'ana@mail.example', password },
  },
  {
    path: '/signup',
    title: 'Sign up',
    route: 'POST /auth/signup',
    values: { 'First name': 'Ana', 'Last name': 'Souza', Email: 'ana@mail.example', Password: password, 'Confirm password': password },
    submit: 'Create account',
    body: { firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', password },
  },
  {
    path: '/forgot-password',
    title: 'Reset your password',
    route: 'POST /auth/password-recovery',
    values: { Email: 'ana@mail.example' },
    submit: 'Send reset email',
    body: { email: 'ana@mail.example' },
  },
  {
    path: '/reset-password#token=the-token',
    title: 'Choose a new password',
    route: 'POST /auth/password-reset',
    values: { 'New password': password, 'Confirm new password': password },
    submit: 'Change password',
    body: { token: 'the-token', password },
  },
  {
    path: '/account',
    title: 'Account',
    route: 'PUT /account/password',
    values: { 'Current password': 'the-current-one', 'New password': password, 'Confirm new password': password },
    submit: 'Change password',
    body: { currentPassword: 'the-current-one', newPassword: password },
    session: 'valid',
  },
]

describe.each(forms)('AC-WEB-01, AC-WEB-06 (partial): $path', ({ path, title, route, values, submit, body, session }) => {
  async function open() {
    const api = fakeApi({ session })
    const app = openApp(path)
    await heading(title)
    return { api, ...app }
  }

  it('is in progress while it waits, and a second submission sends nothing', async () => {
    const { api } = await open()
    const slow = held()
    api.on(route, slow.handler)
    await fill(values)

    await userEvent.click(button(submit))
    await userEvent.click(button(submit))
    await userEvent.type(field(Object.keys(values)[0]), '{Enter}')

    expect(button(submit).getAttribute('aria-busy')).toBe('true')
    expect(api.sent(route)).toEqual([{ route, body }])
    slow.answer(problem(500, 'internal_error'))
    await screen.findByRole('alert')
    expect(button(submit).getAttribute('aria-busy')).toBeNull()
  })

  it.each([
    ['429', () => problem(429, 'rate_limited', {}, { 'Retry-After': '600' }), 'Try again in 10 minutes.'],
    ['403 of origin', () => problem(403, 'origin_not_allowed'), 'it came from another site'],
    ['503', () => problem(503, 'internal_error'), 'Something failed on the server.'],
    ['400', () => problem(400, 'invalid_request'), 'The request was not understood.'],
    ['page of a proxy', () => new Response('<html>', { status: 502 }), 'status 502'],
    ['lack of network', offline, 'The server could not be reached.'],
  ])('says what happened after a %s, and keeps what was typed', async (_, handler, message) => {
    const { api } = await open()
    api.on(route, handler)
    await fill(values)

    await userEvent.click(button(submit))

    expect((await screen.findByRole('alert')).textContent).toContain(message)
    for (const [label, value] of Object.entries(values)) {
      expect(field(label).value).toBe(value)
    }
  })

  it('puts each error next to its field, without sending anything', async () => {
    const { api } = await open()

    await userEvent.click(button(submit))

    // The second password waits for the first one to be right.
    for (const label of Object.keys(values).filter((name) => !name.startsWith('Confirm'))) {
      expect(field(label).getAttribute('aria-invalid')).toBe('true')
      expect(document.getElementById(field(label).getAttribute('aria-describedby')!.split(' ').at(-1)!)?.textContent).toMatch(
        /^(Enter|Choose) /,
      )
    }
    expect(document.activeElement).toBe(field(Object.keys(values)[0]))
    expect(api.sent(route)).toEqual([])
  })
})

describe('AC-WEB-06 (partial): the errors of each field', () => {
  it.each([
    ['not-an-email', 'short', 'Enter an address such as name@mail.example.', 'Use at least 12 characters.'],
    [`${'a'.repeat(250)}@b.co`, 'p'.repeat(129), 'Use at most 254 characters.', 'Use at most 128 characters.'],
  ])('are found before sending', async (address, secret, emailError, passwordError) => {
    const api = fakeApi()
    openApp('/signup')
    await fill({ 'First name': 'Ana', 'Last name': 'Souza', Email: address, Password: secret, 'Confirm password': secret })

    await userEvent.click(button('Create account'))

    expect(screen.getByText(emailError)).toBeDefined()
    expect(screen.getByText(passwordError)).toBeDefined()
    expect(api.sent('POST /auth/signup')).toEqual([])
  })

  it('counts characters as the server does, not UTF-16 units', async () => {
    fakeApi()
    openApp('/signup')
    await fill({
      'First name': 'Ana',
      'Last name': 'Souza',
      Email: 'ana@mail.example',
      Password: '😀'.repeat(11),
      'Confirm password': '😀'.repeat(11),
    })

    await userEvent.click(button('Create account'))

    expect(screen.getByText('Use at least 12 characters.')).toBeDefined()
  })

  it.each([
    ['/signup', 'Create account', 'POST /auth/signup', 'email', 'invalid_format', 'Enter an address such as name@mail.example.'],
    ['/signup', 'Create account', 'POST /auth/signup', 'password', 'too_short', 'Use at least 12 characters.'],
    ['/signup', 'Create account', 'POST /auth/signup', 'password', 'blocked_domain', 'This domain is blocked.'],
  ])('come from the server too: %s %s %s %s %s', async (path, submit, route, name, code, message) => {
    const api = fakeApi()
    api.on(route, () => invalid(name, code))
    openApp(path)
    await fill({ ...names, Email: 'ana@mail.example', Password: password, 'Confirm password': password })

    await userEvent.click(button(submit))

    const target = field(name === 'email' ? 'Email' : 'Password')
    await waitFor(() => expect(document.activeElement).toBe(target))
    expect(screen.getByText(message)).toBeDefined()
    // Said next to the field only.
    expect(screen.queryByRole('alert')).toBeNull()
  })
})

describe('AC-WEB-01: fields that password managers understand', () => {
  it.each([
    ['/login', { Email: 'username', Password: 'current-password' }],
    ['/signup', { 'First name': 'given-name', 'Last name': 'family-name', Email: 'username', Password: 'new-password', 'Confirm password': 'new-password' }],
    ['/forgot-password', { Email: 'email' }],
    ['/reset-password#token=t', { 'New password': 'new-password', 'Confirm new password': 'new-password' }],
    ['/account', { 'First name': 'given-name', 'Last name': 'family-name', 'Current password': 'current-password', 'New password': 'new-password', 'Confirm new password': 'new-password' }],
  ])('%s', async (path, expected) => {
    fakeApi({ session: path === '/account' ? 'valid' : 'none' })
    openApp(path)
    await screen.findByRole('heading', { level: 1 })
    await screen.findByLabelText(Object.keys(expected)[0])

    for (const [label, autocomplete] of Object.entries(expected)) {
      expect(field(label).autocomplete).toBe(autocomplete)
    }
  })
})

describe('AC-WEB-01: log in', () => {
  it('says that the email or the password is wrong', async () => {
    const api = fakeApi()
    api.on('POST /auth/login', () => problem(401, 'invalid_credentials'))
    openApp('/login')
    await fill({ Email: 'ana@mail.example', Password: password })

    await userEvent.click(button('Log in'))

    expect((await screen.findByRole('alert')).textContent).toBe('The email or the password is incorrect.')
    // Not an expired access token: nothing to refresh.
    expect(api.sent('POST /auth/refresh')).toHaveLength(1)
    expect(api.sent('POST /auth/login')).toHaveLength(1)
  })

  it('leads to the home page, with the account in the header', async () => {
    fakeApi()
    const { address } = openApp('/login')
    await fill({ Email: 'ana@mail.example', Password: password })

    await userEvent.click(button('Log in'))

    expect((await screen.findByRole('link', { name: 'Ana Souza' })).getAttribute('href')).toBe('/account')
    expect(address()).toBe('/')
  })

  it('does not stay on the screen with a session', async () => {
    fakeApi({ session: 'valid' })
    const { address } = openApp('/login')

    await waitFor(() => expect(address()).toBe('/'))
  })
})

// The same words for an address with an account and one without (AC-AUT-03):
// the answer is the same, and nothing else is read.
describe('AC-AUT-03: nothing says whether an email has an account', () => {
  it('after sign-up, and after sending the link again', async () => {
    const api = fakeApi()
    api.on('POST /auth/signup', () => empty(202))
    api.on('POST /auth/resend-verification', () => empty(202))
    openApp('/signup')
    await fill({ ...names, Email: 'ana@mail.example', Password: password, 'Confirm password': password })

    await userEvent.click(button('Create account'))

    const title = await heading('Check your email')
    expect(document.activeElement).toBe(title)
    expect(screen.getByText('We sent an email to ana@mail.example with what to do next.')).toBeDefined()
    await userEvent.click(button('Resend email'))
    expect(
      await screen.findByText(resentWithoutSession),
    ).toBeDefined()
    expect(api.sent('POST /auth/resend-verification')[0].body).toEqual({ email: 'ana@mail.example' })
  })

  it('after asking for recovery', async () => {
    const api = fakeApi()
    api.on('POST /auth/password-recovery', () => empty(202))
    openApp('/forgot-password')
    await fill({ Email: 'nobody@mail.example' })

    await userEvent.click(button('Send reset email'))

    await heading('Check your email')
    expect(screen.getByText(/^If this address has an account, we sent it a password reset email/)).toBeDefined()
  })

  it('reports a failed resend after sign-up', async () => {
    const api = fakeApi()
    api.on('POST /auth/signup', () => empty(202))
    api.on('POST /auth/resend-verification', () => problem(429, 'rate_limited', {}, { 'Retry-After': '30' }))
    openApp('/signup')
    await fill({ ...names, Email: 'ana@mail.example', Password: password, 'Confirm password': password })
    await userEvent.click(button('Create account'))
    await heading('Check your email')

    await userEvent.click(button('Resend email'))

    expect((await screen.findByRole('alert')).textContent).toBe('Too many requests. Try again in 30 seconds.')
  })
})

describe('AC-WEB-01: verification', () => {
  it('sends the token once, in strict mode too, and takes it out of the address', async () => {
    const api = fakeApi()
    const slow = held()
    api.on('POST /auth/verify-email', slow.handler)
    const { client, address } = openApp('/verify-email#token=the-token')

    await heading('Verify your email')
    expect(await screen.findByText('Verifying your email…')).toBeDefined()
    expect(address()).toBe('/verify-email')
    slow.answer(empty())

    expect(await screen.findByText('Your email is verified.')).toBeDefined()
    expect(screen.getByRole('main').querySelector('a[href="/login"]')).not.toBeNull()
    expect(api.sent('POST /auth/verify-email')).toEqual([
      { route: 'POST /auth/verify-email', body: { token: 'the-token' } },
    ])
    const keys = client.getQueryCache().getAll().map((query) => JSON.stringify(query.queryKey))
    expect(keys.join()).not.toContain('the-token')
    expect(client.getMutationCache().getAll()).toEqual([])
    expect(JSON.stringify({ ...localStorage, ...sessionStorage })).not.toContain('the-token')
  })

  it('offers the account to whoever is logged in', async () => {
    const api = fakeApi({ session: 'valid' })
    api.on('POST /auth/verify-email', () => empty())
    openApp('/verify-email#token=t')

    expect(await screen.findByRole('link', { name: 'Go to your account' })).toBeDefined()
  })

  it('says what to do after a link that does not work', async () => {
    const api = fakeApi()
    api.on('POST /auth/verify-email', () => problem(422, 'invalid_token'))
    api.on('POST /auth/resend-verification', () => empty(202))
    openApp('/verify-email#token=used')

    await screen.findByRole('link', { name: 'Already verified? Log in' })
    await fill({ Email: 'ana@mail.example' })
    await userEvent.click(button('Resend email'))

    expect(await screen.findByText(resentWithoutSession)).toBeDefined()
  })

  it('sends the same link again after a failure that did not use it', async () => {
    const api = fakeApi()
    api.on('POST /auth/verify-email', offline)
    openApp('/verify-email#token=the-token')
    expect((await screen.findByRole('alert')).textContent).toContain('could not be reached')
    api.on('POST /auth/verify-email', () => empty())

    await userEvent.click(button('Try again'))

    expect(await screen.findByText('Your email is verified.')).toBeDefined()
    expect(api.sent('POST /auth/verify-email').map((call) => call.body)).toEqual([
      { token: 'the-token' },
      { token: 'the-token' },
    ])
  })

  it('says how to go on without a token', async () => {
    const api = fakeApi()
    openApp('/verify-email')

    expect(await screen.findByText('Open the verification email again, or ask for a new one.')).toBeDefined()
    expect(button('Resend email')).toBeDefined()
    expect(api.sent('POST /auth/verify-email')).toEqual([])
  })
})

describe('AC-WEB-01: a new password with the link', () => {
  beforeEach(() => vi.restoreAllMocks())

  it('takes the token out of the address and leads to the login, with no session', async () => {
    const api = fakeApi({ session: 'valid' })
    api.on('POST /auth/password-reset', () => {
      api.state.session = 'none'
      return empty()
    })
    const { client, address } = openApp('/reset-password#token=the-token')
    await heading('Choose a new password')
    await screen.findByRole('link', { name: 'Ana Souza' })
    expect(address()).toBe('/reset-password')
    client.setQueryData(['links'], ['of ana'])
    await fill({ 'New password': password, 'Confirm new password': password })

    await userEvent.click(button('Change password'))

    expect(await screen.findByText(/every session has ended/)).toBeDefined()
    expect(address()).toBe('/login')
    expect(screen.queryByRole('link', { name: 'Ana Souza' })).toBeNull()
    expect(client.getQueryData(['links'])).toBeUndefined()
  })

  it('asks for another link when this one does not work', async () => {
    const api = fakeApi()
    api.on('POST /auth/password-reset', () => problem(422, 'invalid_token'))
    openApp('/reset-password#token=expired')
    await fill({ 'New password': password, 'Confirm new password': password })

    await userEvent.click(button('Change password'))

    expect((await screen.findByRole('alert')).textContent).toContain('This password reset email is no longer valid.')
    expect(screen.getByRole('link', { name: 'Ask for a new email' }).getAttribute('href')).toBe('/forgot-password')
  })

  it('says how to go on without a token', async () => {
    fakeApi()
    openApp('/reset-password')

    expect(await screen.findByRole('link', { name: 'Ask for a new email' })).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Change password' })).toBeNull()
  })
})

describe('AC-WEB-01: the account', () => {
  it('loads, then shows the email and that it is verified', async () => {
    const api = fakeApi({ session: 'valid' })
    const slow = held()
    api.on('GET /account', slow.handler)
    openApp('/account')
    expect(await screen.findByText('Loading your account…')).toBeDefined()

    slow.answer(Response.json({ firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', emailVerified: true }))

    await heading('Account')
    expect(screen.getByText('Verified')).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Resend email' })).toBeNull()
  })

  it('shows the error with a retry, which stays while it runs', async () => {
    const api = fakeApi({ session: 'valid' })
    api.on('GET /account', () => problem(503, 'internal_error'))
    openApp('/account')
    expect((await screen.findByRole('alert')).textContent).toContain('Something failed on the server.')
    const slow = held()
    api.on('GET /account', slow.handler)

    await userEvent.click(button('Try again'))

    expect(button('Try again').getAttribute('aria-busy')).toBe('true')
    expect(document.activeElement).toBe(button('Try again'))
    slow.answer(Response.json({ firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', emailVerified: true }))
    await heading('Account')
  })

  it('sends the verification link again for an unverified account', async () => {
    const api = fakeApi({ session: 'valid', verified: false })
    api.on('POST /auth/resend-verification', () => empty(202))
    openApp('/account')
    await heading('Account')
    expect(screen.getByText('Not verified')).toBeDefined()

    await userEvent.click(button('Resend email'))

    expect(await screen.findByText('Verification email sent again.')).toBeDefined()
    expect(api.sent('POST /auth/resend-verification')[0].body).toEqual({ email: 'ana@mail.example' })
  })

  it('says that the current password is wrong next to it', async () => {
    const api = fakeApi({ session: 'valid' })
    api.on('PUT /account/password', () => problem(422, 'current_password_incorrect'))
    openApp('/account')
    await heading('Account')
    await fill({ 'Current password': 'wrong', 'New password': password, 'Confirm new password': password })

    await userEvent.click(button('Change password'))

    await waitFor(() => expect(document.activeElement).toBe(field('Current password')))
    expect(screen.getByText('The current password is incorrect.')).toBeDefined()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('leads to the login after the change, with nothing of the account left', async () => {
    const api = fakeApi({ session: 'valid' })
    api.on('PUT /account/password', () => {
      api.state.session = 'none'
      return empty()
    })
    const { client, address } = openApp('/account')
    await heading('Account')
    client.setQueryData(['links'], ['of ana'])
    await fill({ 'Current password': 'the-current-one', 'New password': password, 'Confirm new password': password })

    await userEvent.click(button('Change password'))

    expect(await screen.findByText(/every session has ended/)).toBeDefined()
    expect(address()).toBe('/login')
    expect(client.getQueryData(['links'])).toBeUndefined()
    expect(screen.queryByText('ana@mail.example')).toBeNull()
  })
})
