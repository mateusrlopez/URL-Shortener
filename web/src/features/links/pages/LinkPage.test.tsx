import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { aLink, button, fakeApi, findButton, held, offline, openApp, problem, rows, stubDialog } from '../utils/testApp'

const link = aLink('1', {
  key: undefined,
  alias: 'winter-menu',
  shortUrl: 'http://s.localhost:8080/a/winter-menu',
})
const deactivated = { ...link, status: 'deactivated' as const, deactivatedAt: '2026-12-25T16:40:00Z' }

const heading = () => screen.findByRole('heading', { level: 1, name: 's.localhost:8080/a/winter-menu' })
const fact = (name: string) => screen.queryByText(name, { selector: 'dt' })?.nextElementSibling?.textContent
const dialog = () => screen.getByRole('dialog', { name: 'Deactivate this link?' })
const ask = async () => userEvent.click(await findButton('Deactivate'))
const confirm = () => userEvent.click(button('Deactivate link'))
const failure = async () => (await within(dialog()).findByRole('alert')).textContent

function server(links = [link]) {
  const api = fakeApi({ links })
  // The page shows the metrics of the link: here, of one never visited.
  api.on('GET /links/1/metrics/summary', () => Response.json({ totalVisits: 0 }))
  api.on('GET /links/1/metrics/timeseries', () => Response.json({ interval: 'day', points: [] }))
  api.on('GET /links/1/metrics/rankings', () =>
    Response.json({ referrerDomains: [], browsers: [], operatingSystems: [], devices: [] }),
  )
  api.on('GET /links/1/metrics/events', () => Response.json({ items: [] }))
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

  const at = '31 January 2127 at 23:59 UTC'
  const expiresAt = '2127-01-31T23:59:00Z'
  const deactivatedAt = '2026-12-25T23:30:00Z'
  const when = '25 December 2026 at 23:30 UTC'
  it.each([
    ['active', { status: 'active' as const }, 'Never', undefined, undefined],
    ['active with an expiration', { status: 'active' as const, expiresAt }, at, undefined, undefined],
    ['expired', { status: 'expired' as const, expiresAt }, undefined, at, undefined],
    ['deactivated', { status: 'deactivated' as const, deactivatedAt }, undefined, undefined, when],
    [
      'deactivated with an expiration',
      { status: 'deactivated' as const, deactivatedAt, expiresAt },
      undefined,
      undefined,
      when,
    ],
    ['deactivated without the date', { status: 'deactivated' as const }, undefined, undefined, undefined],
  ])('AC-LNK-11: when %s, shows the right dates and actions', async (_, extra, expires, expired, ended) => {
    vi.stubEnv('TZ', 'Pacific/Auckland')
    server([{ ...link, ...extra }])
    openApp('/links/1')
    await heading()

    expect(fact('Created')).toBe('24 December 2026 at 14:05 UTC')
    expect(fact('Expires')).toBe(expires)
    expect(fact('Expired')).toBe(expired)
    expect(fact('Deactivated')).toBe(ended)
    expect(button('Copy address')).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Deactivate' }) !== null).toBe(extra.status === 'active')
  })

  it('AC-LNK-11: dates a deactivation in UTC in a browser behind it, just after midnight', async () => {
    vi.stubEnv('TZ', 'America/Sao_Paulo')
    server([{ ...link, status: 'deactivated', deactivatedAt: '2027-01-01T00:30:00Z' }])
    openApp('/links/1')
    await heading()

    expect(fact('Deactivated')).toBe('1 January 2027 at 00:30 UTC')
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

  it('has the address of 24 px at both widths', async () => {
    server()
    openApp('/links/1')

    const title = await heading()
    expect(title.className).toContain('text-2xl sm:text-2xl')
    expect(title.getAttribute('aria-label')).toBe('s.localhost:8080/a/winter-menu')
  })

  it('has a way back to the list above the address', async () => {
    server()
    const { address } = openApp('/links/1')
    const title = await heading()
    const back = screen.getByRole('link', { name: 'Your links' })

    expect(back.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(back.className).toContain('min-h-10')
    expect(back.className).toContain('text-muted')
    expect(back.querySelector('[data-icon="back"]')).not.toBeNull()
    await userEvent.click(back)

    expect(address()).toBe('/')
  })

  it('goes to the content when the retry works', async () => {
    const api = server()
    api.on('GET /links/1', offline)
    openApp('/links/1')
    const retry = await findButton('Try again')
    api.on('GET /links/1', () => Response.json(link))
    retry.focus()

    await userEvent.keyboard('{Enter}')

    await heading()
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('main')))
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

describe('AC-WEB-02: the read when a link expires', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  // Opened a minute before the expiration.
  async function expiring() {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const expiresAt = new Date(Date.now() + 60_000).toISOString()
    const api = server([{ ...link, expiresAt }])
    openApp('/links/1')
    await heading()
    let reads = 0
    const answer = { current: () => Response.json({ ...link, expiresAt }) as Response | Promise<Response> }
    api.on('GET /links/1', () => {
      reads++
      return answer.current()
    })
    const after = (seconds: number) => act(() => vi.advanceTimersByTimeAsync(seconds * 1000))
    const expired = () => Response.json({ ...link, expiresAt, status: 'expired' })
    return { answer, after, expired, reads: () => reads }
  }

  function hide(hidden: boolean) {
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(hidden)
    act(() => void document.dispatchEvent(new Event('visibilitychange')))
  }

  it('is repeated, each time after longer, until the status changes', async () => {
    const { answer, after, expired, reads } = await expiring()

    await after(63)
    expect(reads()).toBe(1)
    // 5 s after the first, then 10 s, then 20 s.
    await after(5)
    expect(reads()).toBe(2)
    await after(5)
    expect(reads()).toBe(2)
    await after(5)
    expect(reads()).toBe(3)
    await after(20)
    expect(reads()).toBe(4)
    answer.current = expired
    await after(40)
    expect(reads()).toBe(5)
    await after(600)
    expect(reads()).toBe(5)
    expect(screen.getByText('Expired', { selector: 'span' })).toBeDefined()
  })

  it('waits at most five minutes', async () => {
    const { after, reads } = await expiring()
    await after(62 + 5 + 10 + 20 + 40 + 80 + 160)
    const before = reads()

    await after(300 * 3)

    expect(reads() - before).toBe(3)
  })

  it('is repeated when it fails', async () => {
    const { answer, after, expired, reads } = await expiring()
    answer.current = offline

    await after(63)
    const failed = reads()
    answer.current = expired
    await after(6)

    expect(reads()).toBeGreaterThan(failed)
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Deactivate' })).toBeNull())
  })

  it('does not run while the tab is hidden, and runs as soon as it shows', async () => {
    const { after, reads } = await expiring()

    hide(true)
    await after(600)
    expect(reads()).toBe(0)
    hide(false)
    await after(0)

    expect(reads()).toBe(1)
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

  it('AC-LNK-11: runs once, then shows the status and the date of the server here and in the list', async () => {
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
    expect(screen.getByText('Deactivated', { selector: 'span' })).toBeDefined()
    expect(fact('Deactivated')).toBe('25 December 2026 at 16:40 UTC')
    expect(screen.queryByRole('button', { name: 'Deactivate' })).toBeNull()
    expect(document.activeElement).toBe(screen.getByRole('main'))

    // The list, before its next read answers.
    api.on('GET /links', held().handler)
    await act(async () => void (await router.navigate('/')))
    await screen.findByRole('list', { name: 'Your links' })
    expect(within(rows()[0]).getByText('Deactivated')).toBeDefined()
    expect(rows()[0].textContent).toContain('Created 24 Dec 2026, deactivated 25 Dec 2026')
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

  it.each([
    ['Cancel', () => userEvent.click(button('Cancel'))],
    ['Esc', () => userEvent.keyboard('{Escape}')],
  ])('reads the link and the list again when %s leaves a deactivation unconfirmed', async (_, close) => {
    const api = server()
    const { router } = openApp('/')
    await screen.findByRole('list', { name: 'Your links' })
    await userEvent.click(within(rows()[0]).getByRole('link'))
    await ask()
    api.on('GET /links/1', offline)
    await confirm()
    await failure()
    api.on('GET /links/1', () => Response.json(deactivated))
    const lists = api.sent('GET /links').length

    await close()

    expect(await screen.findByText('Deactivated', { selector: 'span' })).toBeDefined()
    expect(screen.queryByRole('button', { name: 'Deactivate' })).toBeNull()
    await act(async () => void (await router.navigate('/')))
    await waitFor(() => expect(api.sent('GET /links').length).toBeGreaterThan(lists))
  })

  it('closes by itself when the link stops being active, and moves the focus to the page', async () => {
    const api = server()
    const { client } = openApp('/links/1')
    await ask()
    api.state.links = [{ ...link, status: 'expired', expiresAt: '2026-01-01T00:00:00Z' }]

    await act(() => client.invalidateQueries({ queryKey: ['links'] }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(screen.getByText('Expired', { selector: 'span' })).toBeDefined()
    expect(document.activeElement).toBe(screen.getByRole('main'))
    expect(api.sent('POST /links/1/deactivate')).toHaveLength(0)
  })

  it('stays open while it runs, whatever the link becomes', async () => {
    const api = server()
    const { client } = openApp('/links/1')
    await ask()
    api.on('POST /links/1/deactivate', held().handler)
    await confirm()
    api.state.links = [deactivated]

    await act(() => client.invalidateQueries({ queryKey: ['links'] }))
    await screen.findByText('Deactivated', { selector: 'span' })

    expect(button('Deactivate link').getAttribute('aria-busy')).toBe('true')
  })

  it('moves the focus to the page when the link had expired before the deactivation', async () => {
    const api = server()
    openApp('/links/1')
    await ask()
    api.on('POST /links/1/deactivate', () => {
      api.state.links = [{ ...link, status: 'expired', expiresAt: '2026-01-01T00:00:00Z' }]
      return new Response(null, { status: 204 })
    })

    await confirm()

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('main')))
    expect(screen.queryByText(/Link deactivated/)).toBeNull()
  })

  it('brings the failure into sight where the dialog has to scroll', async () => {
    const scrolled = vi.fn()
    Element.prototype.scrollIntoView = scrolled
    server().on('POST /links/1/deactivate', offline)
    openApp('/links/1')
    await ask()

    await confirm()
    await failure()

    expect(scrolled).toHaveBeenCalledWith({ block: 'nearest' })
    delete (Element.prototype as Partial<Element>).scrollIntoView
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

describe('AC-WEB-04, AC-WEB-06: the metrics on the page of a link', () => {
  // The code of the chart loads where there is one, and slowly on a loaded
  // machine. A test that ends before it arrives would leave that work to the
  // next one, inside the time of its first wait.
  beforeAll(() => import('../../metrics/components/Plot'))

  it('shows the link as not found when a metric says that it is gone', async () => {
    const api = server()
    api.on('GET /links/1/metrics/rankings', () => problem(404, 'not_found'))
    api.on('GET /links/1/metrics/timeseries', () =>
      Response.json({ interval: 'day', points: [{ start: '2026-12-24T00:00:00Z', visits: 1 }] }),
    )
    openApp('/links/1')

    expect(await screen.findByRole('heading', { name: 'Link not found' })).toBeDefined()
  })

  it('leads to the login when the session ends while a metric is read', async () => {
    const api = server()
    const events = held()
    api.on('GET /links/1/metrics/events', events.handler)
    const { address } = openApp('/links/1')

    // The page of the link first, and then what takes its place.
    await heading()
    events.answer(problem(401, 'unauthenticated'))
    await screen.findByRole('heading', { name: 'Log in' })
    expect(address()).toBe('/login?returnTo=%2Flinks%2F1')
  })
})
