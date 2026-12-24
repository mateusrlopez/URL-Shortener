import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { StrictMode } from 'react'
import { describe, expect, it } from 'vitest'
import { api } from '../../api/client'
import { App } from '../../app/App'
import { returnPath } from './returnTo'
import { button, empty, fakeApi, field, heading, held, offline, openApp, problem } from './testApp'

const account = () => api.GET('/account')

describe('AC-WEB-01: the refresh of an expired access token', () => {
  it('refreshes once and sends the request again', async () => {
    const server = fakeApi({ session: 'expired' })

    const { data } = await account()

    expect(data?.email).toBe('ana@example.com')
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
        ? Response.json({ email: 'ana@example.com', emailVerified: true })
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
    expect(screen.getByRole('link', { name: 'ana@example.com' })).toBeDefined()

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

    await userEvent.type(field('Email'), 'ana@example.com')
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

  it('leaves the home page open, with the login in the header', async () => {
    fakeApi()
    const { address } = openApp('/')

    expect((await screen.findByRole('link', { name: 'Log in' })).getAttribute('href')).toBe('/login')
    expect(address()).toBe('/')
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
      await userEvent.type(field('Email'), 'ana@example.com')
      await userEvent.type(field('Password'), 'a-password-of-12')

      await userEvent.click(button('Log in'))

      await screen.findByRole('link', { name: 'ana@example.com' })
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
    expect(screen.queryByText('ana@example.com')).toBeNull()
    expect(screen.queryByText(/session/)).toBeNull()
  })

  it('sends once and stays logged in when it fails', async () => {
    const server = fakeApi({ session: 'valid' })
    const slow = held()
    server.on('POST /auth/logout', slow.handler)
    openApp('/')
    await screen.findByRole('link', { name: 'ana@example.com' })

    await userEvent.click(button('Log out'))
    await userEvent.click(button('Log out'))
    expect(server.sent('POST /auth/logout')).toHaveLength(1)
    slow.answer(problem(500, 'internal_error'))

    expect((await screen.findByRole('alert')).textContent).toContain('Something failed on the server.')
    expect(screen.getByRole('link', { name: 'ana@example.com' })).toBeDefined()

    // The message stays on the page where it happened.
    await userEvent.click(screen.getByRole('link', { name: 'ana@example.com' }))
    await heading('Account')
    expect(screen.queryByRole('alert')).toBeNull()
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
    expect(screen.queryByText('ana@example.com')).toBeNull()
  })

  it('shows the account that logged in there, with nothing typed for the old one', async () => {
    const server = fakeApi({ session: 'valid' })
    const { client } = openApp('/account')
    await heading('Account')
    client.setQueryData(['links'], ['of ana'])
    await userEvent.type(field('Current password'), 'typed by ana')
    server.state.email = 'bia@example.com'

    otherTab()

    await screen.findByRole('link', { name: 'bia@example.com' })
    expect(screen.queryByText('ana@example.com')).toBeNull()
    expect(field('Current password').value).toBe('')
    expect(client.getQueryData(['links'])).toBeUndefined()
  })

  it('is told of a login and of a logout here', async () => {
    fakeApi()
    const heard: unknown[] = []
    const channel = new BroadcastChannel('session')
    channel.onmessage = (event: MessageEvent) => heard.push(event.data)
    openApp('/login')
    await userEvent.type(field('Email'), 'ana@example.com')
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
