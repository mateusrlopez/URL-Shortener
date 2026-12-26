import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createMemoryRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { describe, expect, it, vi } from 'vitest'
import { createQueryClient } from '../api/queryClient'
import { features } from './features'
import { createRoutes } from './routes'

const account = () => Response.json({ firstName: 'Ana', lastName: 'Souza', email: 'ana@mail.example', emailVerified: true })
const failure = () => new Response('<html>', { status: 502 })
const problem = (code: string) => () =>
  Response.json({ title: code, status: 401, code }, { status: 401, headers: { 'Content-Type': 'application/problem+json' } })
// What a visitor without a session gets.
const visitor = { 'GET /account': problem('unauthenticated'), 'POST /auth/refresh': problem('session_ended') }

// The app with a session, over answers that the test changes.
function openApp(answers: Record<string, () => Response | Promise<Response>>, path = '/account') {
  vi.stubGlobal('fetch', async (request: Request) => {
    const answer = answers[`${request.method} ${new URL(request.url).pathname.replace('/api/v1', '')}`]
    return (await answer()).clone()
  })
  const client = createQueryClient()
  client.setDefaultOptions({ queries: { ...client.getDefaultOptions().queries, retryDelay: 0 } })
  const router = createMemoryRouter(createRoutes(features), { initialEntries: [path] })
  render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
  return { client, router }
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'Account' })
const button = (name: string) => screen.getByRole('button', { name })

describe('AC-WEB-06 (partial): an error of the session that was solved', () => {
  it('does not come back while the session is read again', async () => {
    const answers = { 'GET /account': failure as () => Response | Promise<Response> }
    const { client } = openApp(answers)
    await screen.findByRole('alert')
    answers['GET /account'] = account
    await userEvent.click(button('Try again'))
    await heading()

    // What another tab does: the session is read again from nothing.
    let answer!: (response: Response) => void
    const slow = new Promise<Response>((resolve) => (answer = resolve))
    answers['GET /account'] = () => slow
    void client.resetQueries()

    expect(await screen.findByText('Loading your account…')).toBeDefined()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    answer(account())
    await heading()
  })
})

describe('AC-WEB-01: the toast of a failed logout', () => {
  it('does not come back with the Back button', async () => {
    const { router } = openApp({ 'GET /account': account, 'POST /auth/logout': failure })
    await heading()
    await userEvent.click(button('Log out'))
    await screen.findByText('Could not log out. You are still logged in.')

    await router.navigate('/')
    await waitFor(() => expect(screen.queryByText(/Could not log out/)).toBeNull())
    await router.navigate(-1)

    await heading()
    expect(router.state.location.pathname).toBe('/account')
    expect(screen.queryByText(/Could not log out/)).toBeNull()
  })
})

const login = () => screen.findByRole('heading', { level: 1, name: 'Log in' })
const main = () => screen.getByRole('main')
// The layout moves the focus in an effect, which may not have run yet when the
// page is found.
async function focused() {
  await act(async () => {})
  return document.activeElement
}
// An answer that the test sends when it wants to.
function held() {
  let answer!: (response: Response) => void
  const response = new Promise<Response>((resolve) => (answer = resolve))
  return { handler: () => response, answer }
}

describe('AC-WEB-05: the focus on a redirect', () => {
  it.each(['/', '/account', '/links/abc'])('stays on the body in a first load of %s without a session', async (path) => {
    const { router } = openApp(visitor, path)
    await login()

    expect(router.state.location.pathname).toBe('/login')
    expect(await focused()).toBe(document.body)
  })

  it('stays on the body when the session fails once and is retried by itself', async () => {
    let reads = 0
    openApp({ ...visitor, 'GET /account': () => (reads++ === 0 ? failure() : problem('unauthenticated')()) })
    await login()

    expect(reads).toBeGreaterThan(1)
    expect(await focused()).toBe(document.body)
  })

  it('moves to the content on the navigations after the redirect, back and forward included', async () => {
    const { router } = openApp(visitor)
    await login()

    await userEvent.click(screen.getByRole('link', { name: 'Create an account' }))
    expect(await focused()).toBe(main())

    for (const delta of [-1, 1]) {
      screen.getByRole<HTMLAnchorElement>('link', { name: 'URL Shortener' }).focus()
      await act(() => router.navigate(delta))
      expect(await focused()).toBe(main())
    }
  })

  it('moves to the content when the session ends on a page that was shown', async () => {
    const answers = { 'GET /account': account as () => Response | Promise<Response>, ...{ 'POST /auth/refresh': problem('session_ended') } }
    const { client } = openApp(answers)
    await heading()
    expect(await focused()).toBe(document.body)

    answers['GET /account'] = problem('unauthenticated')
    void client.invalidateQueries()

    await login()
    expect(await focused()).toBe(main())
  })

  it('moves to the content on logout', async () => {
    openApp({ 'GET /account': account, 'POST /auth/logout': () => new Response(null, { status: 204 }) })
    await heading()

    await userEvent.click(button('Log out'))

    await login()
    expect(await focused()).toBe(main())
  })

  it('moves to the content when the login leads to the requested page', async () => {
    const answers = {
      ...visitor,
      'POST /auth/login': () => {
        answers['GET /account'] = account
        return new Response(null, { status: 204 })
      },
    }
    openApp(answers)
    await login()

    await userEvent.type(screen.getByLabelText('Email'), 'ana@mail.example')
    await userEvent.type(screen.getByLabelText('Password'), 'correct horse battery')
    await userEvent.click(button('Log in'))

    await heading()
    expect(await focused()).toBe(main())
  })

  it('stays on the body when the login redirects a session in its first load', async () => {
    const { router } = openApp({ 'GET /account': account }, '/login')

    await screen.findByRole('heading', { level: 1, name: 'Create a link' })
    expect(router.state.location.pathname).toBe('/')
    expect(await focused()).toBe(document.body)
  })

  it('moves to the content after a login sent before the session was answered', async () => {
    const { handler, answer } = held()
    const answers = {
      'GET /account': handler as () => Response | Promise<Response>,
      'POST /auth/login': () => {
        answers['GET /account'] = account
        return new Response(null, { status: 204 })
      },
    }
    openApp(answers, '/login')

    await userEvent.type(screen.getByLabelText('Email'), 'ana@mail.example')
    await userEvent.type(screen.getByLabelText('Password'), 'correct horse battery')
    await userEvent.click(button('Log in'))

    await screen.findByRole('heading', { level: 1, name: 'Create a link' })
    expect(await focused()).toBe(main())
    answer(account())
  })

  it('moves to the content when the redirect removes the field being typed in', async () => {
    const { handler, answer } = held()
    openApp({ 'GET /account': handler }, '/login')
    await userEvent.type(screen.getByLabelText('Email'), 'ana')

    answer(account())

    await screen.findByRole('heading', { level: 1, name: 'Create a link' })
    expect(await focused()).toBe(main())
  })

  it('moves to the content when the redirect removes the focused "Try again"', async () => {
    const answers = { ...visitor, 'GET /account': failure as () => Response | Promise<Response> }
    const { client } = openApp(answers)
    await screen.findByRole('alert')
    button('Try again').focus()

    // Read again without the button, as on the return to the tab.
    answers['GET /account'] = problem('unauthenticated')
    void client.invalidateQueries()

    await login()
    expect(await focused()).toBe(main())
  })

  it('stays on a header link focused while the session is read', async () => {
    const { handler, answer } = held()
    openApp({ 'GET /account': handler }, '/login')
    const home = screen.getByRole('link', { name: 'URL Shortener' })
    // Left a field of the page that the redirect removes.
    screen.getByLabelText('Email').focus()
    home.focus()

    answer(account())

    await screen.findByRole('heading', { level: 1, name: 'Create a link' })
    expect(await focused()).toBe(home)
  })

  it('moves to the content when another tab logs in while the login is shown', async () => {
    const answers = { ...visitor, 'GET /account': problem('unauthenticated') as () => Response | Promise<Response> }
    const { client } = openApp(answers, '/login')
    // Answered that there is no session.
    await waitFor(() => expect(client.getQueryData(['session'])).toBeDefined())

    // What the message of the other tab does.
    answers['GET /account'] = account
    void client.resetQueries()

    await screen.findByRole('heading', { level: 1, name: 'Create a link' })
    expect(await focused()).toBe(main())
  })
})
