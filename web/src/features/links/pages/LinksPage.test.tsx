import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  aLink,
  button,
  fakeApi,
  field,
  findButton,
  held,
  invalid,
  offline,
  openApp,
  page,
  problem,
  rows,
} from '../utils/testApp'

const destination = 'https://cafe.example/menus'
const created = aLink('9', { alias: 'winter-menu', key: undefined, shortUrl: 'http://s.localhost:8080/a/winter-menu' })
const answerCreated = () => Response.json(created, { status: 201 })

const form = async () => await findButton('Create link')
const type = async (value: string) => {
  await userEvent.click(field('Destination'))
  await userEvent.paste(value)
}
const submit = () => userEvent.click(button('Create link'))
const openOptions = () => userEvent.click(button('Add alias or expiration'))
const alert = async () => (await screen.findByRole('alert')).textContent

afterEach(() => vi.unstubAllEnvs())

describe('AC-WEB-02: the list', () => {
  it('shows that it is loading, and then that there is none', async () => {
    const server = fakeApi()
    const slow = held()
    server.on('GET /links', slow.handler)
    openApp()

    expect(await screen.findByText('Loading your links…')).toBeDefined()
    slow.answer(page([]))

    expect(await screen.findByText('No links yet')).toBeDefined()
    expect(screen.getByText('Paste a destination above to create your first link.')).toBeDefined()
  })

  it('shows each link with its address, destination, dates and status', async () => {
    vi.stubEnv('TZ', 'Pacific/Auckland')
    fakeApi({
      links: [
        aLink('1', { expiresAt: '2127-01-31T23:00:00Z' }),
        aLink('2', { status: 'expired', expiresAt: '2026-01-01T00:00:00Z', destination: 'http://forms.example/r' }),
        aLink('3', { status: 'deactivated', expiresAt: '2127-01-01T00:00:00Z' }),
      ],
    })
    openApp()
    await screen.findByRole('list', { name: 'Your links' })

    const [active, expired, deactivated] = rows()
    expect(within(active).getByRole('link', { name: 's.localhost:8080/key1xxx' }).getAttribute('href')).toBe('/links/1')
    // "https://" is apart, for the narrow screen to leave out.
    expect(active.textContent).toContain('https://cafe.example/1')
    expect(within(active).getByText('https://').className).toContain('hidden sm:inline')
    expect(within(active).getByText(/24 Dec 2026/).parentElement?.textContent).toBe('24 Dec 2026, expires 31 Jan 2127')
    expect(within(active).getByText('Active')).toBeDefined()
    expect(within(expired).getByText('Expired')).toBeDefined()
    expect(within(expired).getByText('http://forms.example/r')).toBeDefined()
    expect(expired.textContent).not.toContain('expires')
    expect(within(deactivated).getByText('Deactivated')).toBeDefined()
    expect(deactivated.textContent).not.toContain('expires')
    // The link and the copy are side by side, never one inside the other.
    for (const row of rows()) {
      expect(row.querySelector('a button, button a')).toBeNull()
    }
  })

  it('keeps the failure and the focus while retrying, and then shows the list', async () => {
    const server = fakeApi({ links: [aLink('1')] })
    server.on('GET /links', offline)
    openApp()
    expect(await alert()).toBe('Could not load your links. Check your connection and try again.')
    // The form is usable all along.
    expect(button('Create link')).toBeDefined()

    const slow = held()
    server.on('GET /links', slow.handler)
    await userEvent.click(button('Try again'))

    expect(screen.getByRole('alert').textContent).toContain('Could not load your links.')
    expect(button('Try again').getAttribute('aria-busy')).toBe('true')
    expect(document.activeElement).toBe(button('Try again'))
    slow.answer(page([aLink('1')]))
    await screen.findByRole('list', { name: 'Your links' })
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('says what the server answered when it is not the connection', async () => {
    const server = fakeApi()
    server.on('GET /links', () => problem(500, 'internal_error'))
    openApp()

    expect(await alert()).toBe('Could not load your links. Something failed on the server. Try again in a moment.')
  })

  it('loads one page at a time by the cursor, without repeating a row', async () => {
    const server = fakeApi()
    const slow = held()
    server.on('GET /links', (request) =>
      new URL(request.url).search === '?cursor=abc' ? slow.handler() : page([aLink('1'), aLink('2')], 'abc'),
    )
    openApp()
    const more = await findButton('Load more')

    fireEvent.click(more)
    fireEvent.click(more)
    await waitFor(() => expect(more.getAttribute('aria-busy')).toBe('true'))
    await userEvent.click(more)
    slow.answer(page([aLink('2'), aLink('3')]))

    await waitFor(() => expect(rows()).toHaveLength(3))
    expect(server.sent('GET /links').filter((call) => call.query === '?cursor=abc')).toHaveLength(1)
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull()
    // To the first new row.
    await waitFor(() => expect(document.activeElement).toBe(within(rows()[2]).getByRole('link')))
  })

  it('keeps the rows when the next page fails, and offers it again', async () => {
    const server = fakeApi()
    let broken = true
    server.on('GET /links', (request) => {
      if (new URL(request.url).search === '') return page([aLink('1')], 'abc')
      return broken ? offline() : page([aLink('2')])
    })
    openApp()

    await userEvent.click(await findButton('Load more'))

    expect(await alert()).toBe('Could not load more links. Check your connection and try again.')
    expect(rows()).toHaveLength(1)
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull()
    broken = false
    await userEvent.click(button('Try again'))
    await waitFor(() => expect(rows()).toHaveLength(2))
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('copies the whole short address, and confirms on the icon', async () => {
    const user = userEvent.setup()
    fakeApi({ links: [aLink('1')] })
    openApp()

    await user.click(await findButton('Copy s.localhost:8080/key1xxx'))

    expect(await navigator.clipboard.readText()).toBe('http://s.localhost:8080/key1xxx')
    expect(button('Copy s.localhost:8080/key1xxx').querySelector('[data-icon="check"]')).not.toBeNull()
    await screen.findByText('Copied to the clipboard.')
  })

  it('says in a toast that copying failed', async () => {
    const user = userEvent.setup()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'))
    fakeApi({ links: [aLink('1')] })
    openApp()
    const copy = await findButton('Copy s.localhost:8080/key1xxx')

    await user.click(copy)

    expect(await alert()).toBe('Copying failed. Open the link and copy its address by hand.')
    expect(copy.querySelector('[data-icon="copy"]')).not.toBeNull()
    await user.click(button('Close'))
    expect(screen.queryByRole('alert')).toBeNull()
    expect(document.activeElement).toBe(copy)
  })

  it('reads the list again when an active link on it expires', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const expiresAt = new Date(Date.now() + 60_000).toISOString()
    const server = fakeApi({ links: [aLink('1', { expiresAt })] })
    openApp()
    await screen.findByText('Active')
    server.state.links = [aLink('1', { expiresAt, status: 'expired' })]

    await act(() => vi.advanceTimersByTimeAsync(61_000))

    expect(await screen.findByText('Expired')).toBeDefined()
    vi.useRealTimers()
  })
})

describe('AC-WEB-02: creation', () => {
  it('sends the destination without the spaces at its ends, and nothing else', async () => {
    const server = fakeApi()
    server.on('POST /links', answerCreated)
    openApp()
    await form()

    await type('  https://cafe.example/A b?x=1  ')
    await submit()

    await screen.findByText('Your link is ready.')
    expect(server.sent('POST /links')[0].body).toEqual({ destination: 'https://cafe.example/A b?x=1' })
  })

  it('shows the whole destination as text, with its domain in bold', async () => {
    fakeApi()
    openApp()
    await form()
    expect(screen.getByText('Check it well: the destination cannot be changed later.')).toBeDefined()

    await type('https://bank.example@evil.example/<img src=x>')

    const hint = document.getElementById(field('Destination').getAttribute('aria-describedby')!)!
    expect(hint.textContent).toBe(
      'Goes to https://bank.example@evil.example/<img src=x>. It cannot be changed later.',
    )
    expect(hint.querySelector('.font-semibold')?.textContent).toBe('evil.example')
    expect(hint.querySelector('a, img')).toBeNull()
  })

  it('sends the alias and the expiration in UTC, as the hints say', async () => {
    vi.stubEnv('TZ', 'America/Sao_Paulo')
    const server = fakeApi()
    server.on('POST /links', answerCreated)
    openApp()
    await form()
    await type(destination)

    await openOptions()
    expect(document.activeElement).toBe(field('Alias'))
    expect(screen.getByText(/Optional, in your local time \(UTC−03:00\)/)).toBeDefined()
    await userEvent.type(field('Alias'), 'Winter-Menu')
    fireEvent.change(field('Expiration'), { target: { value: '2126-12-31T23:59' } })

    expect(screen.getByText('/a/winter-menu')).toBeDefined()
    expect(screen.getByText('1 January 2127 at 02:59 UTC')).toBeDefined()
    await submit()
    await screen.findByText('Your link is ready.')
    expect(server.sent('POST /links')[0].body).toEqual({
      destination,
      alias: 'Winter-Menu',
      expiresAt: '2127-01-01T02:59:00.000Z',
    })
  })

  it('sends once, however it is asked', async () => {
    const server = fakeApi()
    const slow = held()
    server.on('POST /links', slow.handler)
    openApp()
    await form()
    await type(destination)

    await userEvent.keyboard('{Enter}{Enter}')
    await submit()

    expect(button('Create link').getAttribute('aria-busy')).toBe('true')
    slow.answer(answerCreated())
    await screen.findByText('Your link is ready.')
    expect(server.sent('POST /links')).toHaveLength(1)
  })

  it('shows the address, focuses its copy, empties the form and puts the link first', async () => {
    const user = userEvent.setup()
    const server = fakeApi({ links: [aLink('1')] })
    const reading = held()
    server.on('POST /links', () => {
      // The read after the creation has not answered yet.
      server.on('GET /links', reading.handler)
      return answerCreated()
    })
    openApp()
    await screen.findByRole('list', { name: 'Your links' })
    await openOptions()
    await type(destination)

    await submit()

    const copy = await findButton('Copy address')
    expect(document.activeElement).toBe(copy)
    expect(field('Destination').value).toBe('')
    expect(screen.queryByLabelText('Alias')).toBeNull()
    await waitFor(() => expect(rows()).toHaveLength(2))
    expect(within(rows()[0]).getByRole('link').textContent).toBe('s.localhost:8080/a/winter-menu')
    await user.click(copy)
    expect(await navigator.clipboard.readText()).toBe('http://s.localhost:8080/a/winter-menu')

    // The server has it too: still once.
    reading.answer(page([created, aLink('1')]))
    await waitFor(() => expect(server.sent('GET /links').length).toBeGreaterThan(1))
    expect(rows()).toHaveLength(2)
  })

  it('reads the list again after a creation', async () => {
    const server = fakeApi()
    server.on('POST /links', () => {
      // Another one, created meanwhile in another tab.
      server.state.links = [aLink('10'), created]
      return answerCreated()
    })
    openApp()
    await screen.findByText('No links yet')
    await type(destination)

    await submit()

    await waitFor(() => expect(rows()).toHaveLength(2))
  })

  it('says that copying the new address failed', async () => {
    const user = userEvent.setup()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'))
    fakeApi().on('POST /links', answerCreated)
    openApp()
    await form()
    await type(destination)
    await submit()

    await user.click(await findButton('Copy address'))

    expect(await screen.findByText('Copying failed. Select the address and copy it by hand.')).toBeDefined()
    expect(button('Not copied')).toBeDefined()
  })
})

describe('AC-WEB-06 (partial): the errors of a creation', () => {
  async function refused(answer: () => Response | Promise<Response>, { alias = 'winter-menu' } = {}) {
    const server = fakeApi()
    server.on('POST /links', answer)
    openApp()
    await form()
    await type(destination)
    await openOptions()
    await userEvent.type(field('Alias'), alias)
    fireEvent.change(field('Expiration'), { target: { value: '2126-12-31T23:59' } })
    await submit()
    return server
  }
  const errorOf = (label: string) =>
    document.getElementById(field(label).getAttribute('aria-describedby')!)!.textContent
  const kept = () => {
    expect(field('Destination').value).toBe(destination)
    expect(field('Alias').value).toBe('winter-menu')
    expect(field('Expiration').value).toBe('2126-12-31T23:59')
  }

  it('puts an alias that is not available on its field, with the focus', async () => {
    await refused(() => problem(409, 'alias_unavailable'))

    await waitFor(() => expect(field('Alias').getAttribute('aria-invalid')).toBe('true'))
    expect(errorOf('Alias')).toBe('This alias is not available. Choose another one.')
    expect(document.activeElement).toBe(field('Alias'))
    expect(screen.queryByRole('alert')).toBeNull()
    kept()
  })

  it.each([
    ['destination', 'required', 'Destination', 'Enter the address this link should lead to.'],
    ['destination', 'invalid_format', 'Destination', 'Enter a full address that starts with http:// or https://.'],
    ['destination', 'too_long', 'Destination', 'This address is longer than 2,048 characters. Use a shorter one.'],
    ['destination', 'own_domain', 'Destination', 'Links cannot lead back to this service. Use another address.'],
    ['destination', 'blocked_domain', 'Destination', 'This domain is blocked. Use another address.'],
    ['alias', 'too_short', 'Alias', 'Use at least 3 characters, or leave it empty.'],
    ['alias', 'too_long', 'Alias', 'Use at most 32 characters.'],
    ['alias', 'invalid_format', 'Alias', 'Use only letters, digits and hyphens, with no spaces.'],
    ['expiresAt', 'invalid_format', 'Expiration', 'Enter a full date and time, or leave it empty.'],
    ['expiresAt', 'not_in_future', 'Expiration', 'Choose a date and time in the future.'],
  ])('shows %s %s on its field', async (name, code, label, message) => {
    await refused(() => invalid(name, code))

    await waitFor(() => expect(field(label).getAttribute('aria-invalid')).toBe('true'))
    expect(errorOf(label)).toBe(message)
    expect(document.activeElement).toBe(field(label))
    kept()
  })

  it.each([
    [
      'the limit',
      () => problem(429, 'rate_limited', {}, { 'Retry-After': '2040' }),
      'Too many requests. Try again in 34 minutes.',
    ],
    ['another origin', () => problem(403, 'origin_not_allowed'), 'This request was refused because it came from another site.'],
    ['a failure of the server', () => problem(500, 'internal_error'), 'Something failed on the server. Try again in a moment.'],
    [
      'a proxy',
      () => new Response('<html>', { status: 502 }),
      'The server could not answer this request (status 502). Try again in a moment.',
    ],
    ['no network', offline, 'The server could not be reached. Check your connection and try again.'],
  ])('says what happened after %s, and sends nothing again', async (_, answer, message) => {
    const server = await refused(answer)

    expect(await alert()).toBe(message)
    kept()
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(server.sent('POST /links')).toHaveLength(1)
  })

  it('reads the list again when the link may have been created', async () => {
    const server = fakeApi()
    server.on('POST /links', () => {
      server.state.links = [created]
      return offline()
    })
    openApp()
    await screen.findByText('No links yet')
    await type(destination)

    await submit()

    await waitFor(() => expect(rows()).toHaveLength(1))
    expect(server.sent('POST /links')).toHaveLength(1)
  })

  it('stops what the browser knows the server refuses, on every field at once', async () => {
    const server = fakeApi()
    openApp()
    await form()
    await openOptions()
    await userEvent.type(field('Destination'), 'ftp://files.example')
    await userEvent.type(field('Alias'), 'wm')

    await submit()

    expect(errorOf('Destination')).toContain('starts with http://')
    expect(errorOf('Alias')).toContain('at least 3')
    expect(document.activeElement).toBe(field('Destination'))
    expect(server.sent('POST /links')).toHaveLength(0)
  })
})

describe('AC-WEB-02: an account that is not verified', () => {
  it('has the notice and the resend, without form or list', async () => {
    const server = fakeApi({ verified: false })
    server.on('POST /auth/resend-verification', () => new Response(null, { status: 202 }))
    openApp()

    expect(await screen.findByText('Verify your email to create links.')).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Create link' })).toBeNull()
    expect(screen.queryByText('Your links')).toBeNull()
    await userEvent.click(button('Resend email'))

    expect(await screen.findByText('Verification email sent again.')).toBeDefined()
    expect(server.sent('POST /auth/resend-verification')[0].body).toEqual({ email: 'ana@mail.example' })
    expect(server.sent('GET /links')).toHaveLength(0)
  })

  it('gets the form once it is verified elsewhere', async () => {
    const server = fakeApi({ verified: false })
    const { client } = openApp()
    await screen.findByText('Verify your email to create links.')

    // What the message of another tab does.
    server.state.verified = true
    await act(() => client.invalidateQueries({ queryKey: ['session'] }))

    expect(await form()).toBeDefined()
    expect(await screen.findByText('No links yet')).toBeDefined()
  })

  it('follows the server when it says so, and keeps what was typed for later', async () => {
    const server = fakeApi()
    server.on('POST /links', () => {
      server.state.verified = false
      return problem(403, 'email_not_verified')
    })
    const { client } = openApp()
    await form()
    await type(destination)

    await submit()

    expect(await screen.findByText('Verify your email to create links.')).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Create link' })).toBeNull()
    server.state.verified = true
    await act(() => client.invalidateQueries({ queryKey: ['session'] }))
    await form()
    expect(field('Destination').value).toBe(destination)
  })
})

describe('AC-WEB-02: another account in the same browser', () => {
  it('never sees the links of the one before', async () => {
    const server = fakeApi({ links: [aLink('1')] })
    const { client, address } = openApp()
    await screen.findByRole('list', { name: 'Your links' })

    await userEvent.click(button('Log out'))
    await screen.findByRole('heading', { name: 'Log in' })
    expect(JSON.stringify(client.getQueryCache().getAll().map((query) => query.state.data))).not.toContain('cafe.example')

    server.state.email = 'bia@mail.example'
    server.state.links = []
    const slow = held()
    server.on('GET /links', slow.handler)
    await userEvent.type(field('Email'), 'bia@mail.example')
    await userEvent.type(field('Password'), 'a-password-of-12')
    await userEvent.click(button('Log in'))
    await screen.findByText('Loading your links…')

    expect(address()).toBe('/')
    expect(screen.queryByText(/cafe\.example/)).toBeNull()
  })

  it('keeps them apart even when the account changes without a logout', async () => {
    const server = fakeApi({ links: [aLink('1')] })
    const { client } = openApp()
    await screen.findByRole('list', { name: 'Your links' })

    server.state.email = 'bia@mail.example'
    server.on('GET /links', held().handler)
    await act(() => client.invalidateQueries({ queryKey: ['session'] }))

    await screen.findByText('Loading your links…')
    expect(screen.queryByText(/cafe\.example/)).toBeNull()
  })

  it('leads to the login without a session, which comes back here', async () => {
    const server = fakeApi()
    server.state.session = false
    const { address } = openApp('/links/7?x=1')

    await screen.findByRole('heading', { name: 'Log in' })

    expect(address()).toBe('/login?returnTo=%2Flinks%2F7%3Fx%3D1')
  })
})
