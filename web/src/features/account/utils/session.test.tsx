import { QueryClient } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { StrictMode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../../api/client'
import { App } from '../../../app/App'
import { returnPath } from './returnTo'
import { accountSaved, logIn, logOut, readSession, refreshTimeLimit, sessionKey } from './session'
import { button, empty, fakeApi, field, heading, held, offline, openApp, problem } from './testApp'

const account = () => api.GET('/account')

describe('AC-WEB-01: the refresh of an expired access token', () => {
  it('refreshes once and sends the request again', async () => {
    const server = fakeApi({ session: 'expired' })

    const { data } = await account()

    expect(data?.email).toBe('ana@mail.example')
    expect(server.calls.map((call) => call.route)).toEqual(['GET /account', 'POST /auth/refresh', 'GET /account'])
  })

  it('keeps the body of what it sends again', async () => {
    const server = fakeApi({ session: 'expired' })
    server.on('PUT /account/password', () =>
      server.state.session === 'valid' ? empty() : problem(401, 'unauthenticated'),
    )
    const body = { currentPassword: 'one', newPassword: 'another-password' }

    await api.PUT('/account/password', { body })

    expect(server.sent('PUT /account/password').map((call) => call.body)).toEqual([body, body])
  })

  it('shares one refresh among the requests that fail together', async () => {
    const server = fakeApi({ session: 'expired' })
    const slow = held()
    server.on('POST /auth/refresh', slow.handler)
    const both = Promise.all([account(), account()])
    await waitFor(() => expect(server.sent('GET /account')).toHaveLength(2))
    server.state.session = 'valid'

    slow.answer(empty())
    await both

    expect(server.sent('POST /auth/refresh')).toHaveLength(1)
    expect(server.sent('GET /account')).toHaveLength(4)
  })

  it('only sends again what was refused before another refresh finished', async () => {
    const server = fakeApi({ session: 'expired' })
    const late = held()
    let first = true
    server.on('GET /account', () => {
      if (first) {
        first = false
        return late.handler()
      }
      return server.state.session === 'valid'
        ? Response.json({ firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', emailVerified: true })
        : problem(401, 'unauthenticated')
    })
    const slowOne = account()
    await account()

    late.answer(problem(401, 'unauthenticated'))
    await slowOne

    expect(server.sent('POST /auth/refresh')).toHaveLength(1)
  })

  it('never loops when the new attempt is refused too', async () => {
    const server = fakeApi({ session: 'expired' })
    server.on('GET /account', () => problem(401, 'unauthenticated'))

    await expect(account()).rejects.toMatchObject({ code: 'unauthenticated' })

    expect(server.calls.map((call) => call.route)).toEqual(['GET /account', 'POST /auth/refresh', 'GET /account'])
  })

  it.each([
    ['no network', offline, { kind: 'network' }],
    ['a 500', () => problem(500, 'internal_error'), { status: 500 }],
    ['a page of a proxy', () => new Response('<html>', { status: 502 }), { status: 502 }],
  ])('does not end the session after %s, and tries again the next time', async (_, handler, error) => {
    const server = fakeApi({ session: 'valid' })
    const { address, client } = openApp('/account')
    await heading('Account')
    server.state.session = 'expired'
    server.on('POST /auth/refresh', handler)

    await act(() => client.refetchQueries())

    await expect(account()).rejects.toMatchObject(error)
    // The cache tells the screens in a later task.
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(address()).toBe('/account')
    expect(screen.getByRole('link', { name: 'Ana Souza' })).toBeDefined()

    server.on('POST /auth/refresh', () => {
      server.state.session = 'valid'
      return empty()
    })
    await expect(account()).resolves.toBeDefined()
  })

  it('leads to the login when the session ended, and comes back to the page', async () => {
    const server = fakeApi({ session: 'valid' })
    const { address, client } = openApp('/account')
    await heading('Account')
    client.setQueryData(['links'], ['of ana'])
    server.state.session = 'none'

    await act(() => client.refetchQueries())

    expect(await screen.findByText('Your session has ended. Log in again.')).toBeDefined()
    expect(address()).toBe('/login?returnTo=%2Faccount')
    expect(client.getQueryData(['links'])).toBeUndefined()

    await userEvent.type(field('Email'), 'ana@mail.example')
    await userEvent.type(field('Password'), 'a-password-of-12')
    await userEvent.click(button('Log in'))
    await heading('Account')
    expect(address()).toBe('/account')
  })
})

describe('AC-WEB-01: without a session', () => {
  it('leads from the account to the login, which says nothing about a session', async () => {
    fakeApi()
    const { address } = openApp('/account')

    await heading('Log in')

    expect(address()).toBe('/login?returnTo=%2Faccount')
    expect(screen.queryByText(/session/)).toBeNull()
  })

  it('leads from the home page to the login, which comes back to it', async () => {
    fakeApi()
    const { address } = openApp('/')

    await heading('Log in')

    expect(address()).toBe('/login?returnTo=%2F')
  })
})

describe('AC-WEB-01: the return address of the login', () => {
  it.each([
    ['/account', '/account'],
    ['/links/1?tab=a', '/links/1?tab=a'],
    ['//evil.example', '/'],
    ['/\\evil.example', '/'],
    ['/\\evil.example/account', '/'],
    ['//evil.example/account', '/'],
    ['/\\/evil.example', '/'],
    ['\\\\evil.example', '/'],
    ['/\t/evil.example', '/'],
    ['/\n/evil.example', '/'],
    ['/.//evil.example', '/'],
    ['/..//evil.example', '/'],
    ['https://evil.example', '/'],
    ['https:evil.example', '/'],
    [`${window.location.origin}/account`, '/'],
    ['javascript:alert(1)', '/'],
    ['evil.example', '/'],
    ['', '/'],
  ])('accepts only a path of the application: %j', (value, path) => {
    expect(returnPath(`?${new URLSearchParams({ returnTo: value })}`)).toBe(path)
  })

  it.each(['//evil.example', '/\\evil.example', 'https://evil.example', 'javascript:alert(1)'])(
    'goes home after a login asked to go to %s',
    async (value) => {
      fakeApi()
      const { address } = openApp(`/login?${new URLSearchParams({ returnTo: value })}`)
      await userEvent.type(field('Email'), 'ana@mail.example')
      await userEvent.type(field('Password'), 'a-password-of-12')

      await userEvent.click(button('Log in'))

      await screen.findByRole('link', { name: 'Ana Souza' })
      expect(address()).toBe('/')
    },
  )
})

describe('AC-WEB-01: logout', () => {
  it('clears what was cached and leads to the login, without a return address', async () => {
    const server = fakeApi({ session: 'valid' })
    const { address, client } = openApp('/account')
    await heading('Account')
    client.setQueryData(['links'], ['of ana'])

    await userEvent.click(button('Log out'))

    await heading('Log in')
    expect(address()).toBe('/login')
    expect(server.sent('POST /auth/logout')).toHaveLength(1)
    expect(client.getQueryData(['links'])).toBeUndefined()
    expect(screen.queryByText('ana@mail.example')).toBeNull()
    expect(screen.queryByText(/session/)).toBeNull()
  })

  it('sends once and stays logged in when it fails', async () => {
    const server = fakeApi({ session: 'valid' })
    const slow = held()
    server.on('POST /auth/logout', slow.handler)
    openApp('/')
    await screen.findByRole('link', { name: 'Ana Souza' })

    await userEvent.click(button('Log out'))
    await userEvent.click(button('Log out'))
    expect(server.sent('POST /auth/logout')).toHaveLength(1)
    slow.answer(problem(500, 'internal_error'))

    expect((await screen.findByRole('alert')).textContent).toContain('Could not log out. You are still logged in.')
    expect(screen.getByRole('link', { name: 'Ana Souza' })).toBeDefined()

    // The message stays on the page where it happened.
    await userEvent.click(screen.getByRole('link', { name: 'Ana Souza' }))
    await heading('Account')
    expect(screen.queryByRole('alert')).toBeNull()
  })
})

describe('AC-WEB-06 (partial): the toast of a failed logout', () => {
  async function fail() {
    const server = fakeApi({ session: 'valid' })
    server.on('POST /auth/logout', () => problem(500, 'internal_error'))
    const app = openApp('/')
    await screen.findByRole('link', { name: 'Ana Souza' })
    await userEvent.click(button('Log out'))
    await screen.findByRole('alert')
    return { server, ...app }
  }
  const toast = () => document.querySelector('[data-toast]')

  it('is announced over the page, and the focus stays on the logout', async () => {
    await fail()

    expect(toast()?.contains(screen.getByRole('alert'))).toBe(true)
    expect(screen.getByRole('alert').textContent).toContain('Could not log out. You are still logged in.')
    expect(document.activeElement).toBe(button('Log out'))
    // Next in the order of the keyboard.
    await userEvent.tab()
    expect(document.activeElement).toBe(button('Close'))
  })

  it('leaves by keyboard with its button, which gives the focus back to the logout', async () => {
    await fail()
    await userEvent.tab()

    await userEvent.keyboard('{Enter}')

    expect(toast()).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(document.activeElement).toBe(button('Log out'))
  })

  it('does not leave by itself', async () => {
    // From before it appears, to reach any timer that it sets.
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await fail()

    await act(() => vi.advanceTimersByTimeAsync(10 * 60_000))

    expect(toast()).not.toBeNull()
    vi.useRealTimers()
  })

  it('leaves when a new attempt starts', async () => {
    const { server } = await fail()
    const slow = held()
    server.on('POST /auth/logout', slow.handler)

    await userEvent.click(button('Log out'))

    expect(toast()).toBeNull()
    slow.answer(problem(500, 'internal_error'))
    expect((await screen.findByRole('alert')).textContent).toContain('Could not log out. You are still logged in.')
  })

  it('leaves when the page changes', async () => {
    await fail()

    await userEvent.click(screen.getByRole('link', { name: 'Ana Souza' }))

    await heading('Account')
    expect(toast()).toBeNull()
  })
})

describe('AC-WEB-01: the header', () => {
  it('has no link to the login on the login page', async () => {
    fakeApi()
    openApp('/login')
    await heading('Log in')
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))

    expect(screen.queryByRole('link', { name: 'Log in' })).toBeNull()
  })

  it('shows only the name while the session is not known', async () => {
    const server = fakeApi()
    server.on('GET /account', held().handler)
    openApp('/')

    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))

    const header = screen.getByRole('navigation', { name: 'Main' })
    expect(header.textContent).toBe('URL Shortener')
    expect(header.querySelectorAll('a, button')).toHaveLength(1)
  })

  it('has a link to the login named by its icon', async () => {
    fakeApi()
    openApp('/')

    const link = await screen.findByRole('link', { name: 'Log in' })

    expect(link.querySelector('[data-icon="log-in"]')).not.toBeNull()
    expect(link.textContent).toBe('')
    expect(link.getAttribute('title')).toBeNull()
  })

  it('has a logout named by its icon, with the spinner in its place while it runs', async () => {
    const server = fakeApi({ session: 'valid' })
    const slow = held()
    server.on('POST /auth/logout', slow.handler)
    openApp('/')
    await screen.findByRole('link', { name: 'Ana Souza' })
    expect(button('Log out').querySelector('[data-icon="log-out"]')).not.toBeNull()
    expect(button('Log out').getAttribute('title')).toBeNull()

    await userEvent.click(button('Log out'))

    expect(button('Log out').getAttribute('aria-busy')).toBe('true')
    slow.answer(empty())
    await heading('Log in')
  })
})

describe('AC-WEB-06 (partial): the states that fill a page', () => {
  const page = () => document.querySelector('#content > [data-page-state]')

  it('centers the loading of a protected page, and then its error with a warning icon', async () => {
    const server = fakeApi({ session: 'valid' })
    const slow = held()
    server.on('GET /account', slow.handler)
    openApp('/account')
    await screen.findByText('Loading your account…')
    expect(page()?.querySelector('[role="status"]')?.textContent).toBe('Loading your account…')

    slow.answer(problem(503, 'internal_error'))

    await screen.findByRole('alert')
    expect(page()?.querySelector('[data-icon="warning"]')).not.toBeNull()
    expect(page()?.contains(button('Try again'))).toBe(true)
  })

  it('keeps the loading of the verification inside its card', async () => {
    const server = fakeApi()
    server.on('POST /auth/verify-email', held().handler)
    openApp('/verify-email#token=the-token')

    await screen.findByText('Verifying your email…')

    expect(page()).toBeNull()
  })

  it('gives the page that does not exist the same look', async () => {
    fakeApi()
    openApp('/nothing-here')

    await heading('Page not found')

    expect(page()?.querySelector('[data-icon="warning"]')).not.toBeNull()
    expect(screen.getByRole('link', { name: 'Go to the home page' }).getAttribute('href')).toBe('/')
  })
})

describe('AC-WEB-01: what another tab does', () => {
  // The other tab is another object on the same channel.
  const otherTab = () => new BroadcastChannel('session').postMessage('changed')

  it('leaves the old account for the login after its logout', async () => {
    const server = fakeApi({ session: 'valid' })
    const { address, client } = openApp('/account')
    await heading('Account')
    client.setQueryData(['links'], ['of ana'])
    server.state.session = 'none'

    otherTab()

    await heading('Log in')
    expect(address()).toBe('/login?returnTo=%2Faccount')
    expect(client.getQueryData(['links'])).toBeUndefined()
    expect(screen.queryByText('ana@mail.example')).toBeNull()
  })

  it('shows the account that logged in there, with nothing typed for the old one', async () => {
    const server = fakeApi({ session: 'valid' })
    const { client } = openApp('/account')
    await heading('Account')
    client.setQueryData(['links'], ['of ana'])
    await userEvent.type(field('Current password'), 'typed by ana')
    server.state.email = 'bia@mail.example'
    server.state.firstName = 'Bia'

    otherTab()

    await screen.findByRole('link', { name: 'Bia Souza' })
    expect(screen.queryByText('ana@mail.example')).toBeNull()
    expect(field('Current password').value).toBe('')
    expect(client.getQueryData(['links'])).toBeUndefined()
  })

  it('is told of a login and of a logout here', async () => {
    fakeApi()
    const heard: unknown[] = []
    const channel = new BroadcastChannel('session')
    channel.onmessage = (event: MessageEvent) => heard.push(event.data)
    openApp('/login')
    await userEvent.type(field('Email'), 'ana@mail.example')
    await userEvent.type(field('Password'), 'a-password-of-12')

    await userEvent.click(button('Log in'))
    await waitFor(() => expect(heard).toHaveLength(1))
    await userEvent.click(await screen.findByRole('button', { name: 'Log out' }))
    await waitFor(() => expect(heard).toHaveLength(2))
    channel.close()
  })
})

describe('AC-WEB-01: an email link in the browser', () => {
  it('leaves the address bar and the history at once', async () => {
    const server = fakeApi()
    server.on('POST /auth/verify-email', () => empty())
    window.history.pushState(null, '', '/verify-email#token=the-token')
    const entries = window.history.length

    render(<App />, { wrapper: StrictMode })

    await screen.findByText('Your email is verified.')
    expect(window.location.href).toBe(`${window.location.origin}/verify-email`)
    expect(window.history.length).toBe(entries)
    expect(server.sent('POST /auth/verify-email')).toHaveLength(1)
  })
})

// jsdom has no Web Locks: one lock that runs its callers in turn.
function withWebLocks() {
  let last: Promise<unknown> = Promise.resolve()
  const request = (_: string, run: () => Promise<unknown>) => {
    const next = last.then(run)
    last = next.catch(() => {})
    return next
  }
  Object.defineProperty(navigator, 'locks', { configurable: true, value: { request } })
}

describe('AC-WEB-01: one change of the cookies at a time', () => {
  afterEach(() => {
    Reflect.deleteProperty(navigator, 'locks')
    vi.useRealTimers()
  })

  it.each([
    ['logout', 'POST /auth/logout', () => logOut(new QueryClient())],
    ['login', 'POST /auth/login', () => logIn(new QueryClient(), 'ana@mail.example', 'a-password-of-12')],
  ])('sends a %s only after the refresh in progress answered', async (_, route, leave) => {
    withWebLocks()
    const server = fakeApi({ session: 'expired' })
    const slow = held()
    server.on('POST /auth/refresh', slow.handler)
    const reading = account().catch(() => {})
    await waitFor(() => expect(server.sent('POST /auth/refresh')).toHaveLength(1))

    const left = leave()
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(server.sent(route)).toEqual([])
    server.state.session = 'valid'
    slow.answer(empty())
    await Promise.all([reading, left])

    expect(server.sent(route)).toHaveLength(1)
  })

  it('gives up on a refresh that hangs, as on a lack of network, and frees the lock', async () => {
    withWebLocks()
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const server = fakeApi({ session: 'expired' })
    server.on(
      'POST /auth/refresh',
      (request) =>
        new Promise<Response>((_, reject) => request.signal.addEventListener('abort', () => reject(request.signal.reason))),
    )
    let failure: unknown
    const reading = account().catch((error: unknown) => {
      failure = error
    })
    await vi.advanceTimersByTimeAsync(0)
    const left = logOut(new QueryClient())

    await vi.advanceTimersByTimeAsync(refreshTimeLimit - 1)
    expect(failure).toBeUndefined()
    expect(server.sent('POST /auth/logout')).toEqual([])
    await vi.advanceTimersByTimeAsync(1)
    await Promise.all([reading, left])

    expect(failure).toMatchObject({ kind: 'network' })
    expect(server.sent('POST /auth/logout')).toHaveLength(1)
  })
})

describe('AC-WEB-01: nothing of before comes back', () => {
  it('ignores an account that was on its way when the person logged out', async () => {
    const server = fakeApi({ session: 'valid' })
    const { client } = openApp('/')
    await screen.findByRole('link', { name: 'Ana Souza' })
    const slow = held()
    server.on('GET /account', slow.handler)
    act(() => void client.refetchQueries())
    await waitFor(() => expect(server.sent('GET /account').length).toBeGreaterThan(1))

    await userEvent.click(button('Log out'))
    await heading('Log in')
    slow.answer(Response.json({ firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', emailVerified: true }))
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))

    expect(screen.queryByRole('link', { name: 'Ana Souza' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Log out' })).toBeNull()
  })

  it('drops what was cached before a login', async () => {
    fakeApi()
    const { client } = openApp('/login')
    client.setQueryData(['links'], ['of someone else'])
    await userEvent.type(field('Email'), 'ana@mail.example')
    await userEvent.type(field('Password'), 'a-password-of-12')

    await userEvent.click(button('Log in'))

    await screen.findByRole('link', { name: 'Ana Souza' })
    expect(client.getQueryData(['links'])).toBeUndefined()
  })
})

describe('AC-WEB-01: a second email link in the same tab', () => {
  it('is sent too, and leaves the address', async () => {
    const server = fakeApi()
    server.on('POST /auth/verify-email', () => empty())
    const { router, address } = openApp('/verify-email#token=first')
    await screen.findByText('Your email is verified.')

    await act(() => router.navigate('/verify-email#token=second'))

    await waitFor(() =>
      expect(server.sent('POST /auth/verify-email').map((call) => call.body)).toEqual([
        { token: 'first' },
        { token: 'second' },
      ]),
    )
    await waitFor(() => expect(address()).toBe('/verify-email'))
  })
})

describe('AC-WEB-01: an account that was verified', () => {
  it('shows as verified after the link, without waiting for the cache to age', async () => {
    const server = fakeApi({ session: 'valid', verified: false })
    server.on('POST /auth/verify-email', () => {
      server.state.verified = true
      return empty()
    })
    const { router } = openApp('/account')
    await screen.findByText('Not verified')

    await act(() => router.navigate('/verify-email#token=t'))
    await userEvent.click(await screen.findByRole('link', { name: 'Go to your account' }))

    expect(await screen.findByText('Verified')).toBeDefined()
  })

  it('tells the other tabs', async () => {
    const server = fakeApi()
    server.on('POST /auth/verify-email', () => empty())
    const heard: unknown[] = []
    const channel = new BroadcastChannel('session')
    channel.onmessage = (event: MessageEvent) => heard.push(event.data)

    openApp('/verify-email#token=t')

    await waitFor(() => expect(heard).toEqual(['verified']))
    channel.close()
  })

  it('in another tab, is read again without losing what was typed or cached', async () => {
    const server = fakeApi({ session: 'valid', verified: false })
    const { client } = openApp('/account')
    await screen.findByText('Not verified')
    client.setQueryData(['links'], ['of ana'])
    await userEvent.type(field('Current password'), 'half typed')
    server.state.verified = true

    new BroadcastChannel('session').postMessage('verified')

    expect(await screen.findByText('Verified')).toBeDefined()
    expect(field('Current password').value).toBe('half typed')
    expect(client.getQueryData(['links'])).toEqual(['of ana'])
  })
})

describe('AC-WEB-06 (partial): after a retry', () => {
  it('moves the focus to the result of a verification', async () => {
    const server = fakeApi()
    server.on('POST /auth/verify-email', offline)
    openApp('/verify-email#token=t')
    await screen.findByRole('alert')
    server.on('POST /auth/verify-email', () => empty())

    await userEvent.click(button('Try again'))

    await screen.findByText('Your email is verified.')
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1 }))
  })

  it('moves the focus to the card of a link that turns out not to work', async () => {
    const server = fakeApi()
    server.on('POST /auth/verify-email', offline)
    openApp('/verify-email#token=t')
    await screen.findByRole('alert')
    server.on('POST /auth/verify-email', () => problem(422, 'invalid_token'))

    await userEvent.click(button('Try again'))

    await screen.findByRole('button', { name: 'Resend email' })
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1 }))
  })

  it('removes the alert of a verification while retrying, to announce it again', async () => {
    const server = fakeApi()
    server.on('POST /auth/verify-email', offline)
    openApp('/verify-email#token=t')
    const first = await screen.findByRole('alert')
    const slow = held()
    server.on('POST /auth/verify-email', slow.handler)

    await userEvent.click(button('Try again'))
    expect(screen.queryByRole('alert')).toBeNull()
    slow.answer(problem(500, 'internal_error'))

    expect(await screen.findByRole('alert')).not.toBe(first)
    expect(document.activeElement).toBe(button('Try again'))
  })

  it('moves the focus to the content of the account', async () => {
    const server = fakeApi({ session: 'valid' })
    server.on('GET /account', () => problem(503, 'internal_error'))
    openApp('/account')
    await screen.findByRole('alert')
    server.on('GET /account', () => Response.json({ firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', emailVerified: true }))

    await userEvent.click(button('Try again'))

    await heading('Account')
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('main')))
  })

  it('keeps the message of the account while retrying, and announces the next failure', async () => {
    const server = fakeApi({ session: 'valid' })
    server.on('GET /account', () => problem(503, 'internal_error'))
    openApp('/account')
    const first = await screen.findByRole('alert')
    expect(first.textContent).toContain('Could not load your account')
    const slow = held()
    server.on('GET /account', slow.handler)

    await userEvent.click(button('Try again'))
    expect(screen.getByRole('alert')).toBe(first)
    expect(button('Try again').getAttribute('aria-busy')).toBe('true')
    // Both attempts of the query fail with the same answer as before.
    slow.answer(problem(503, 'internal_error'))

    await waitFor(() => expect(screen.getByRole('alert')).not.toBe(first))
    expect(screen.getByRole('alert').textContent).toContain('Something failed on the server.')
    expect(document.activeElement).toBe(button('Try again'))
  })

})

describe('AC-WEB-01: the account that a save answered, in the cache', () => {
  const ana = { firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', emailVerified: true }
  const renamed = { ...ana, lastName: 'Lima' }

  it('does not take the place of another account', async () => {
    const client = new QueryClient()
    const other = { account: { ...ana, email: 'bia@mail.example' } }
    client.setQueryData(sessionKey, other)

    await accountSaved(client, renamed)

    expect(client.getQueryData(sessionKey)).toEqual(other)
  })

  it('is not undone by a read that was on its way', async () => {
    const server = fakeApi({ session: 'valid' })
    const slow = held()
    server.on('GET /account', slow.handler)
    const client = new QueryClient()
    client.setQueryData(sessionKey, { account: ana })
    const read = client.fetchQuery({
      queryKey: sessionKey,
      queryFn: ({ signal }) => readSession(client, signal),
      staleTime: 0,
    })
    await waitFor(() => expect(server.sent('GET /account')).toHaveLength(1))

    await accountSaved(client, renamed)
    slow.answer(Response.json(ana))
    await read.catch(() => {})
    await new Promise((resolve) => setTimeout(resolve))

    expect(client.getQueryData(sessionKey)).toEqual({ account: renamed })
  })
})
