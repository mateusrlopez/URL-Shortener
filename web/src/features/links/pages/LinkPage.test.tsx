import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { aLink, button, fakeApi, findButton, held, offline, openApp, problem, rows, stubDialog } from '../utils/testApp'

const link = aLink('1', {
  key: undefined,
  alias: 'winter-menu',
  shortUrl: 'http://s.localhost:8080/a/winter-menu',
})
const deactivated = { ...link, status: 'deactivated' as const }

const heading = () => screen.findByRole('heading', { level: 1, name: 's.localhost:8080/a/winter-menu' })
const fact = (name: string) => screen.queryByText(name, { selector: 'dt' })?.nextElementSibling?.textContent
const dialog = () => screen.getByRole('dialog', { name: 'Deactivate this link?' })
const ask = async () => userEvent.click(await findButton('Deactivate'))
const confirm = () => userEvent.click(button('Deactivate link'))
const failure = async () => (await within(dialog()).findByRole('alert')).textContent

function server(links = [link]) {
  const api = fakeApi({ links })
  api.on('POST /links/1/deactivate', () => {
    api.state.links = [deactivated]
    return new Response(null, { status: 204 })
  })
  return api
}

beforeAll(stubDialog)
afterEach(() => vi.unstubAllEnvs())

describe('AC-WEB-02: the page of a link', () => {
  it('shows that it is loading, and then the link with its dates in UTC', async () => {
    vi.stubEnv('TZ', 'Pacific/Auckland')
    const api = server()
    const slow = held()
    api.on('GET /links/1', slow.handler)
    openApp('/links/1')

    expect(await screen.findByText('Loading the link…')).toBeDefined()
    slow.answer(Response.json(link))

    await heading()
    expect(screen.getByText('Active')).toBeDefined()
    expect(fact('Destination')).toBe('https://cafe.example/1')
    expect(fact('Created')).toBe('24 December 2026 at 14:05 UTC')
    expect(fact('Expires')).toBe('Never')
    // Untrusted: text, never a link to follow.
    expect(screen.queryByRole('link', { name: /cafe\.example/ })).toBeNull()
  })

  it.each([
    ['active' as const, 'Expires', '31 January 2127 at 23:59 UTC', true],
    ['expired' as const, 'Expired', '31 January 2127 at 23:59 UTC', false],
    ['deactivated' as const, 'Expires', undefined, false],
  ])('when %s, shows the right dates and actions', async (status, name, value, offers) => {
    server([{ ...link, status, expiresAt: '2127-01-31T23:59:00Z' }])
    openApp('/links/1')
    await heading()

    expect(fact(name)).toBe(value)
    expect(button('Copy address')).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Deactivate' }) !== null).toBe(offers)
  })

  it('keeps the failure and the focus while retrying', async () => {
    const api = server()
    api.on('GET /links/1', offline)
    openApp('/links/1')
    expect(await screen.findByRole('heading', { name: 'Could not load this link' })).toBeDefined()
    expect(screen.getByRole('alert').textContent).toContain('The server could not be reached.')

    const slow = held()
    api.on('GET /links/1', slow.handler)
    await userEvent.click(button('Try again'))

    expect(button('Try again').getAttribute('aria-busy')).toBe('true')
    slow.answer(Response.json(link))
    await heading()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  // Another account's, unknown and invalid ones are all the same 404.
  it.each(['/links/2', '/links/not-an-id'])('shows not found for %s', async (path) => {
    const api = server()
    openApp(path)

    expect(await screen.findByRole('heading', { name: 'Link not found' })).toBeDefined()
    expect(screen.getByRole('alert').textContent).toContain('It does not exist, or it belongs to another account.')
    expect(screen.getByRole('link', { name: 'Go to your links' }).getAttribute('href')).toBe('/')
    expect(api.sent(`GET ${path}`).length).toBeLessThanOrEqual(2)
  })

  it('copies the whole short address', async () => {
    const user = userEvent.setup()
    server()
    openApp('/links/1')

    await user.click(await findButton('Copy address'))

    expect(await navigator.clipboard.readText()).toBe('http://s.localhost:8080/a/winter-menu')
  })

  it('reads the link again when it expires', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const expiresAt = new Date(Date.now() + 60_000).toISOString()
    const api = server([{ ...link, expiresAt }])
    openApp('/links/1')
    await heading()
    api.state.links = [{ ...link, expiresAt, status: 'expired' }]

    await act(() => vi.advanceTimersByTimeAsync(61_000))

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Deactivate' })).toBeNull())
    expect(screen.getByText('Expired', { selector: 'span' })).toBeDefined()
    vi.useRealTimers()
  })
})

describe('AC-WEB-03: deactivation', () => {
  it('asks first, warning that it is permanent and may take up to 5 s', async () => {
    const api = server()
    openApp('/links/1')

    await ask()

    expect(dialog().textContent).toContain(
      's.localhost:8080/a/winter-menu will stop redirecting. This can take up to 5 seconds.',
    )
    expect(dialog().textContent).toContain('This is permanent. The link cannot be activated again.')
    expect(dialog().textContent).toContain('After 90 days, anyone can create a new link with the alias winter-menu.')
    expect(document.activeElement).toBe(button('Cancel'))
    await userEvent.click(button('Cancel'))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(api.sent('POST /links/1/deactivate')).toHaveLength(0)
  })

  it('says nothing about reuse for a key, which is never reused', async () => {
    server([aLink('1')])
    openApp('/links/1')

    await ask()

    expect(dialog().textContent).not.toContain('90 days')
  })

  it('runs once, then shows the status of the server here and in the list', async () => {
    const api = server()
    const { router } = openApp('/')
    await screen.findByRole('list', { name: 'Your links' })
    await userEvent.click(within(rows()[0]).getByRole('link'))
    await ask()
    const slow = held()
    api.on('POST /links/1/deactivate', slow.handler)

    await confirm()
    await confirm()
    await userEvent.keyboard('{Escape}')

    expect(button('Deactivate link').getAttribute('aria-busy')).toBe('true')
    expect(button('Cancel').disabled).toBe(true)
    api.state.links = [deactivated]
    slow.answer(new Response(null, { status: 204 }))

    expect(await screen.findByText('Link deactivated. It stops redirecting within 5 seconds.')).toBeDefined()
    expect(api.sent('POST /links/1/deactivate')).toHaveLength(1)
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.getByText('Deactivated')).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Deactivate' })).toBeNull()
    expect(document.activeElement).toBe(screen.getByRole('main'))

    // The list, before its next read answers.
    api.on('GET /links', held().handler)
    await act(async () => void (await router.navigate('/')))
    await screen.findByRole('list', { name: 'Your links' })
    expect(within(rows()[0]).getByText('Deactivated')).toBeDefined()
  })

  it('reads the list again afterwards', async () => {
    const api = server()
    const { router } = openApp('/')
    await screen.findByRole('list', { name: 'Your links' })
    await userEvent.click(within(rows()[0]).getByRole('link'))
    await ask()
    await confirm()
    await screen.findByText(/Link deactivated/)
    const reads = api.sent('GET /links').length

    await act(async () => void (await router.navigate('/')))

    await waitFor(() => expect(api.sent('GET /links').length).toBeGreaterThan(reads))
  })

  it.each([
    ['no network', offline, 'Could not confirm the deactivation. The link may still be active. Try again.'],
    [
      'a failure of the server',
      () => problem(500, 'internal_error'),
      'Could not confirm the deactivation. The link may still be active. Try again.',
    ],
    [
      'another origin',
      () => problem(403, 'origin_not_allowed'),
      'This request was refused because it came from another site.',
    ],
  ])('keeps the dialog open after %s', async (_, answer, message) => {
    const api = server()
    api.on('POST /links/1/deactivate', answer)
    openApp('/links/1')
    await ask()

    await confirm()

    expect(await failure()).toBe(message)
    expect(screen.getByText('Active')).toBeDefined()
    // Closed and asked again, the old failure is gone.
    await userEvent.click(button('Cancel'))
    await ask()
    expect(within(dialog()).queryByRole('alert')).toBeNull()
  })

  it('is not confirmed until the new status is read, and can be repeated', async () => {
    const api = server()
    openApp('/links/1')
    await ask()
    api.on('GET /links/1', offline)

    await confirm()

    expect(await failure()).toContain('Could not confirm the deactivation.')
    api.on('GET /links/1', () => Response.json(deactivated))
    await confirm()
    expect(await screen.findByText(/Link deactivated/)).toBeDefined()
  })

  it('says that the link is gone', async () => {
    const api = server()
    api.on('POST /links/1/deactivate', () => problem(404, 'not_found'))
    openApp('/links/1')
    await ask()

    await confirm()

    expect(await screen.findByRole('heading', { name: 'Link not found' })).toBeDefined()
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
