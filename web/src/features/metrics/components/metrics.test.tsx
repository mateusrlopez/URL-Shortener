import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { focusManager, onlineManager } from '@tanstack/react-query'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import {
  alerts,
  bodyRows,
  button,
  daily,
  fakeApi,
  findButton,
  held,
  hourly,
  items,
  json,
  offline,
  problem,
  rankings,
  show,
  visit,
} from '../utils/testApp'

// The code of the chart is loaded once, so that no test waits for it to be
// compiled.
beforeAll(() => import('./Plot'))

afterEach(() => {
  vi.unstubAllEnvs()
  vi.useRealTimers()
})

const nothing = () => screen.findByText(/No visits from 25 November to 24 December/)
// The text of the sentence, with plain spaces.
const sentence = async (text: RegExp) =>
  (await screen.findByText((_, el) => el?.tagName === 'P' && text.test(el.textContent!.replaceAll('\u00a0', ' ')))).textContent!.replaceAll('\u00a0', ' ')
const chartList = async (name = 'Visits per day') => {
  await screen.findByRole('list', { name })
  return items(name)
}
const byHour = () => userEvent.click(button('By hour'))

describe('AC-WEB-04: the sentence that opens a link', () => {
  it.each([
    [{ totalVisits: 4812, lastVisitAt: '2026-12-24T14:32:00Z' }, '4,812 visits since 3 November, the last one today at 14:32 UTC.'],
    [{ totalVisits: 1, lastVisitAt: '2026-12-24T14:32:00Z' }, '1 visit since 3 November: it was today at 14:32 UTC.'],
    [{ totalVisits: 1, lastVisitAt: '2026-12-23T23:58:00Z' }, '1 visit since 3 November: it was yesterday at 23:58 UTC.'],
    [{ totalVisits: 1, lastVisitAt: '2026-12-13T09:05:00Z' }, '1 visit since 3 November: it was on 13 December at 09:05 UTC.'],
    [{ totalVisits: 2, lastVisitAt: '2026-12-23T23:58:00Z' }, '2 visits since 3 November, the last one yesterday at 23:58 UTC.'],
    [{ totalVisits: 2, lastVisitAt: '2026-12-22T00:00:00Z' }, '2 visits since 3 November, the last one on 22 December at 00:00 UTC.'],
    [{ totalVisits: 9_876_543_210, lastVisitAt: '2026-12-24T00:00:00Z' }, '9,876,543,210 visits since 3 November, the last one today at 00:00 UTC.'],
    [{ totalVisits: 0 }, 'No visits since 3 November.'],
  ])('says %o', async (summary, text) => {
    // A zone and a clock that are wrong: neither counts.
    vi.stubEnv('TZ', 'Pacific/Auckland')
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2001-05-05T05:05:00Z'))
    fakeApi().on('summary', () => json(summary))
    show()

    expect(await sentence(/since/)).toBe(text)
  })

  it('writes the year when it is not the current one', async () => {
    fakeApi().on('summary', () => json({ totalVisits: 5, lastVisitAt: '2025-11-12T09:05:00Z' }))
    show({ createdAt: '2025-11-03T09:12:00Z' })

    expect(await sentence(/since/)).toBe('5 visits since 3 November 2025, the last one on 12 November 2025 at 09:05 UTC.')
  })

  it('loads, fails and is retried on its own, keeping the failure and the focus', async () => {
    const api = fakeApi()
    const first = held()
    api.on('summary', first.handler)
    show()
    expect(await screen.findByText('Loading visits…')).toBeDefined()
    api.on('summary', offline)
    first.answer(problem(500, 'internal_error'))
    expect(await screen.findByText(/Could not load the visit total\. The server could not be reached/)).toBeDefined()
    expect(await chartList()).toHaveLength(30)

    const slow = held()
    api.on('summary', slow.handler)
    await userEvent.click(button('Try again'))
    expect(button('Try again').getAttribute('aria-busy')).toBe('true')
    expect(alerts()).toHaveLength(1)
    expect(document.activeElement).toBe(button('Try again'))

    slow.answer(json({ totalVisits: 0 }))
    await sentence(/No visits since/)
    expect(alerts()).toEqual([])
    expect(document.activeElement).not.toBe(document.body)
  })
})

describe('AC-WEB-04: the last 30 days', () => {
  it('has the total of the daily series, whatever the summary and the rankings say', async () => {
    fakeApi()
    show()

    expect(await sentence(/from 25 November/)).toBe('10 visits from 25 November to 24 December, in UTC.')
  })

  it('has one sentence in place of the chart and the rankings without visits', async () => {
    const api = fakeApi()
    api.on('summary', () => json({ totalVisits: 0 }))
    api.on('timeseries?interval=day', () => json(daily()))
    api.on('events', () => json({ items: [] }))
    show()

    await nothing()
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'Individual visits' })).toBeNull())
    expect(screen.queryByRole('group', { name: 'Group visits' })).toBeNull()
    expect(screen.queryByRole('heading', { name: 'Browsers' })).toBeNull()
  })

  it('still lists the visits that there are when the series is all zero', async () => {
    fakeApi().on('timeseries?interval=day', () => json(daily()))
    show()

    await nothing()
    await waitFor(() => expect(bodyRows()).toHaveLength(2))
    expect(screen.queryByRole('group', { name: 'Group visits' })).toBeNull()
  })

  it('lists one failure for each part that fails, and keeps the others', async () => {
    const api = fakeApi()
    api.on('timeseries?interval=day', () => problem(500, 'internal_error'))
    api.on('rankings', () => problem(503, 'query_timeout'))
    show()

    await waitFor(() => expect(alerts()).toHaveLength(2))
    expect(alerts()).toEqual([
      'Could not load the chart. Something failed on the server. Try again in a moment.',
      'Could not load the rankings. This took too long to load. Try again in a moment.',
    ])
    await sentence(/4,812 visits since/)
    expect(bodyRows()).toHaveLength(2)
    // A query over its time limit would only load the database again.
    expect(api.sent('rankings')).toHaveLength(1)
    expect(api.sent('timeseries')).toHaveLength(2)
  })

  it('has each of the four failures, and each retry', async () => {
    const api = fakeApi()
    for (const route of ['summary', 'timeseries?interval=day', 'rankings', 'events']) {
      api.on(route, () => problem(503, 'query_timeout'))
    }
    show()
    await waitFor(() => expect(alerts()).toHaveLength(4))

    api.on('events', () => json({ items: [visit(1)] }))
    await userEvent.click(screen.getAllByRole('button', { name: 'Try again' })[3])

    await waitFor(() => expect(bodyRows()).toHaveLength(1))
    expect(alerts()).toHaveLength(3)
    expect(document.activeElement).not.toBe(document.body)
  })

  it('reads each part once, the hours not at all, and none by focus or reconnection', async () => {
    const api = fakeApi()
    show()
    await chartList()
    await waitFor(() => expect(bodyRows()).toHaveLength(2))

    act(() => {
      focusManager.setFocused(false)
      focusManager.setFocused(true)
      onlineManager.setOnline(false)
      onlineManager.setOnline(true)
    })
    await act(() => new Promise((resolve) => setTimeout(resolve, 20)))

    expect(api.calls.map((call) => call.route).sort()).toEqual(['events', 'rankings', 'summary', 'timeseries'])
    expect(api.sent('timeseries?interval=hour')).toHaveLength(0)
    focusManager.setFocused(undefined)
  })

  it('tells that the link is gone', async () => {
    fakeApi().on('rankings', () => problem(404, 'not_found'))
    const { onGone } = show()

    await waitFor(() => expect(onGone).toHaveBeenCalled())
  })

  it('never shows to an account what another one read', async () => {
    const api = fakeApi()
    const { as } = show()
    await sentence(/4,812 visits since/)
    await waitFor(() => expect(bodyRows()).toHaveLength(2))

    for (const route of ['summary', 'timeseries?interval=day', 'rankings', 'events']) {
      api.on(route, held().handler)
    }
    as('bea@mail.example')

    expect(screen.queryByText(/4,812/)).toBeNull()
    expect(screen.queryByText('search.example')).toBeNull()
    expect(bodyRows()).toHaveLength(0)
    expect(screen.queryByRole('list', { name: 'Visits per day' })).toBeNull()
  })

  it.each(['sentence', 'list'])('tells that the link is gone from the %s alone', async (part) => {
    fakeApi().on(part === 'sentence' ? 'summary' : 'events', () => problem(404, 'not_found'))
    const { onGone } = show()

    await waitFor(() => expect(onGone).toHaveBeenCalled())
  })

  it('keeps nothing once the page is left', async () => {
    fakeApi()
    const { client, unmount } = show()
    await waitFor(() => expect(bodyRows()).toHaveLength(2))

    unmount()

    await waitFor(() => expect(client.getQueryCache().getAll()).toHaveLength(0))
  })
})

describe('AC-WEB-04: the chart', () => {
  it('names each day with its count, the last one so far, in UTC', async () => {
    vi.stubEnv('TZ', 'Pacific/Auckland')
    fakeApi().on('timeseries?interval=day', () => json(daily({ 0: 1, 28: 1_234_567, 29: 4 })))
    show()

    const list = await chartList()
    expect(list).toHaveLength(30)
    expect(list[0]).toBe('25 November: 1 visit')
    expect(list[1]).toBe('26 November: 0 visits')
    expect(list[28]).toBe('23 December: 1,234,567 visits')
    expect(list[29]).toBe('24 December: 4 visits so far')
    expect(document.querySelectorAll('[data-bar]')).toHaveLength(3)
  })

  it('opens by hour on the latest day, with the hours to come marked, and moves between days', async () => {
    vi.stubEnv('TZ', 'America/Sao_Paulo')
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2030-01-01T00:00:00Z'))
    const api = fakeApi()
    show()
    await chartList()

    await byHour()
    const today = await chartList('Visits per hour on 24 December')
    expect(today).toHaveLength(24)
    expect(today[0]).toBe('00:00 to 00:59: 0 visits')
    expect(today[14]).toBe('14:00 to 14:59: 4 visits so far')
    expect(today[15]).toBe('15:00 to 15:59: Not yet')
    expect(today[23]).toBe('23:00 to 23:59: Not yet')
    expect(screen.getByText('Today, 24 December')).toBeDefined()
    expect(screen.getByText('4 visits so far')).toBeDefined()
    expect(document.querySelector('[data-not-yet]')).not.toBeNull()
    expect(button('Next day').disabled).toBe(true)

    expect(api.sent('timeseries?interval=hour')).toHaveLength(1)
  })

  it('moves between the days by hour, from the first to the latest', async () => {
    const api = fakeApi()
    api.on('timeseries?interval=hour', () => json(hourly({ '29:14': 4, '28:9': 6 }, 3)))
    show()
    await chartList()
    await byHour()
    await chartList('Visits per hour on 24 December')

    await userEvent.click(button('Previous day'))
    const before = await chartList('Visits per hour on 23 December')
    expect(before[9]).toBe('09:00 to 09:59: 6 visits')
    expect(before[23]).toBe('23:00 to 23:59: 0 visits')
    expect(screen.getByText('23 December')).toBeDefined()
    expect(document.querySelector('[data-not-yet]')).toBeNull()

    await userEvent.click(button('Previous day'))
    await chartList('Visits per hour on 22 December')
    expect(screen.getByText('No visits on 22 December.')).toBeDefined()
    expect(screen.getByText('No visits')).toBeDefined()
    expect(button('Previous day').disabled).toBe(true)
    expect(document.activeElement).toBe(button('Next day'))

    // The hours were read once, and it opens on the latest day again.
    await userEvent.click(button('By day'))
    await byHour()
    await chartList('Visits per hour on 24 December')
    expect(api.sent('timeseries?interval=hour')).toHaveLength(1)
  })

  it('shows the value of a bar with the keys, and says it', async () => {
    fakeApi()
    show()
    await chartList()
    await byHour()
    await chartList('Visits per hour on 24 December')
    const plot = screen.getByRole('group', { name: /^Visits per hour on 24 December\./ })
    const value = () => document.querySelector('[data-value]')?.textContent
    const said = () => within(plot).getByRole('status').textContent

    act(() => plot.focus())
    // The last hour that has come.
    expect(value()).toBe('14:00 to 14:594 visits so far')
    expect(said()).toBe('14:00 to 14:59: 4 visits so far')
    fireEvent.keyDown(plot, { key: 'ArrowRight' })
    expect(value()).toBe('14:00 to 14:594 visits so far')
    fireEvent.keyDown(plot, { key: 'ArrowLeft' })
    expect(said()).toBe('13:00 to 13:59: 0 visits')
    fireEvent.keyDown(plot, { key: 'Home' })
    expect(said()).toBe('00:00 to 00:59: 0 visits')
    fireEvent.keyDown(plot, { key: 'End' })
    expect(said()).toBe('14:00 to 14:59: 4 visits so far')
    fireEvent.keyDown(plot, { key: 'Escape' })
    expect(value()).toBeUndefined()

    // A finger leaves the chart as soon as it is lifted: the value stays.
    fireEvent.pointerDown(plot, { clientX: 590, pointerType: 'touch' })
    fireEvent.pointerLeave(plot, { pointerType: 'touch' })
    expect(value()).toBe('23:00 to 23:59Not yet')

    // A pointer reaches the hours that have not come too.
    fireEvent.pointerMove(plot, { clientX: 590 })
    expect(value()).toBe('23:00 to 23:59Not yet')
    fireEvent.pointerLeave(plot, { pointerType: 'mouse' })
    expect(value()).toBeUndefined()
  })

  it('loads and fails by hour in its own place, and goes back to the days', async () => {
    const api = fakeApi()
    const slow = held()
    api.on('timeseries?interval=hour', slow.handler)
    show()
    await chartList()

    await byHour()
    expect(await screen.findByText('Loading the chart…')).toBeDefined()
    slow.answer(problem(503, 'query_timeout'))
    await waitFor(() => expect(alerts()).toEqual(['Could not load the chart. This took too long to load. Try again in a moment.']))
    expect(await sentence(/from 25 November/)).toBe('10 visits from 25 November to 24 December, in UTC.')

    api.on('timeseries?interval=hour', () => json(hourly()))
    await userEvent.click(button('Try again'))
    await chartList('Visits per hour on 24 December')
    await userEvent.click(button('By day'))
    expect(await chartList()).toHaveLength(30)
  })

  it('keeps the days it has when the series fails, and says the range', async () => {
    fakeApi().on('timeseries?interval=day', () => problem(503, 'query_timeout'))
    show()

    await waitFor(() => expect(alerts()).toHaveLength(1))
    expect(await screen.findByText('From 25 November to 24 December, in UTC.')).toBeDefined()
  })
})

describe('AC-WEB-04: the rankings', () => {
  it('lists each with its counts, the values without one named, and Top 10', async () => {
    const many = Array.from({ length: 10 }, (_, i) => ({ name: `site${i}.example`, visits: 20 - i }))
    fakeApi().on('rankings', () =>
      json(rankings({ referrerDomains: many, browsers: [{ visits: 8 }, { name: 'Chrome', visits: 2 }], operatingSystems: [{ visits: 1 }], devices: [{ visits: 1 }] })),
    )
    show()
    await screen.findByRole('list', { name: 'Referrer domains' })

    expect(items('Referrer domains')[0]).toBe('site0.example20')
    expect(items('Browsers')).toEqual(['Unknown browser8', 'Chrome2'])
    expect(items('Operating systems')).toEqual(['Unknown system1'])
    expect(items('Devices')).toEqual(['Unknown device1'])
    expect(screen.getAllByText('Top 10')).toHaveLength(1)
    const bars = screen.getByRole('list', { name: 'Browsers' }).querySelectorAll<HTMLElement>('[style]')
    expect(Array.from(bars, (bar) => bar.style.width)).toEqual(['100%', '25%'])
  })

  it('shows a name as text only, in its own direction', async () => {
    fakeApi().on('rankings', () =>
      json(rankings({ referrerDomains: [{ name: '<img src=x>.\u202eexample', visits: 1 }] })),
    )
    show()
    await screen.findByRole('list', { name: 'Referrer domains' })

    expect(items('Referrer domains')).toEqual(['<img src=x>.%E2%80%AEexample1'])
    expect(screen.getByRole('list', { name: 'Referrer domains' }).querySelector('img, a')).toBeNull()
    expect(screen.getByRole('list', { name: 'Referrer domains' }).querySelector('bdi')!.getAttribute('dir')).toBe('ltr')
  })

  it('is loading, and then one failure for the four', async () => {
    const api = fakeApi()
    const slow = held()
    api.on('rankings', slow.handler)
    show()
    await waitFor(() => expect(screen.getAllByText('Loading…')).toHaveLength(4))

    slow.answer(problem(503, 'query_timeout'))
    await waitFor(() => expect(alerts()).toHaveLength(1))
  })
})

describe('AC-WEB-04, AC-WEB-06: the individual visits', () => {
  const pages = () => {
    const api = fakeApi()
    api.on('events', (request) =>
      new URL(request.url).searchParams.get('cursor') === 'next'
        ? json({ items: [visit(1, { maskedIp: 'x', referrerDomain: undefined, browser: undefined, operatingSystem: undefined, device: undefined })] })
        : json({ items: [visit(3), visit(2, { maskedIp: '2001:db8:4f::x' })], nextCursor: 'next' }),
    )
    return api
  }
  const cells = () => bodyRows().map((row) => Array.from(row.children, (cell) => cell.textContent))

  it('shows the pages one after the other, and focuses the first new row', async () => {
    vi.stubEnv('TZ', 'Asia/Tokyo')
    const api = pages()
    show()
    await waitFor(() => expect(bodyRows()).toHaveLength(2))
    expect(cells()[1]).toEqual(['24 Dec, 14:32:02', '2001:db8:4f::x', 'search.example', 'Chrome', 'Android', 'Mobile'])

    await userEvent.click(button('Load more'))

    await waitFor(() => expect(bodyRows()).toHaveLength(3))
    expect(cells()[2]).toEqual(['24 Dec, 14:32:01', 'x', 'No referrer', 'Unknown', 'Unknown', 'Unknown'])
    expect(cells().map((row) => row[0])).toEqual(['24 Dec, 14:32:03', '24 Dec, 14:32:02', '24 Dec, 14:32:01'])
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull()
    await waitFor(() => expect(document.activeElement).toBe(bodyRows()[2]))
    expect(api.sent('events?cursor=next')).toHaveLength(1)
  })

  it('takes one click at a time', async () => {
    const api = fakeApi()
    const slow = held()
    api.on('events', () => json({ items: [visit(2)], nextCursor: 'next' }))
    show()
    const more = await findButton('Load more')
    api.on('events', slow.handler)

    fireEvent.click(more)
    fireEvent.click(more)
    await waitFor(() => expect(more.getAttribute('aria-busy')).toBe('true'))
    fireEvent.click(more)
    slow.answer(json({ items: [visit(1)] }))

    await waitFor(() => expect(bodyRows()).toHaveLength(2))
    expect(api.sent('events')).toHaveLength(2)
  })

  it('keeps the rows and the focus when a later page fails, and retries it', async () => {
    const api = fakeApi()
    api.on('events', () => json({ items: [visit(2)], nextCursor: 'next' }))
    show()
    const more = await findButton('Load more')
    api.on('events', () => problem(503, 'query_timeout'))

    await userEvent.click(more)

    await waitFor(() => expect(alerts()).toEqual(['Could not load more visits. This took too long to load. Try again in a moment.']))
    expect(bodyRows()).toHaveLength(1)
    expect(document.activeElement).toBe(button('Try again'))

    const slow = held()
    api.on('events', slow.handler)
    await userEvent.click(button('Try again'))
    expect(alerts()).toHaveLength(1)
    slow.answer(json({ items: [visit(1)] }))

    await waitFor(() => expect(bodyRows()).toHaveLength(2))
    expect(alerts()).toEqual([])
    await waitFor(() => expect(document.activeElement).toBe(bodyRows()[1]))
  })

  it.each([undefined, 'again'])('ends the list at an empty later page (cursor %s), keeping the rows', async (nextCursor) => {
    const api = fakeApi()
    api.on('events', () => json({ items: [visit(2)], nextCursor: 'next' }))
    show()
    const more = await findButton('Load more')
    api.on('events', () => json({ items: [], nextCursor }))

    await userEvent.click(more)

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull())
    expect(bodyRows()).toHaveLength(1)
    expect(screen.queryByText('No visits to list.')).toBeNull()
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Individual visits' })))
  })

  it('is loading, then says when there is nothing to list', async () => {
    const api = fakeApi()
    const slow = held()
    api.on('events', slow.handler)
    show()
    expect(await screen.findByText('Loading the visits…')).toBeDefined()

    slow.answer(json({ items: [] }))

    expect(await screen.findByText('No visits to list.')).toBeDefined()
  })
})

describe('AC-WEB-06: trying again on a link with no visits in the 30 days', () => {
  const quiet = (totalVisits: number) => {
    const api = fakeApi()
    api.on('summary', () => json({ totalVisits }))
    api.on('timeseries?interval=day', () => json(daily()))
    api.on('events', () => problem(503, 'query_timeout'))
    return api
  }
  const recent = () => screen.getByRole('region', { name: 'Last 30 days' })

  it.each([
    ['that never had a visit', 0],
    ['with only old visits', 7],
  ])('keeps the list, its failure and the focus on a link %s', async (_, totalVisits) => {
    const api = quiet(totalVisits)
    show()
    await nothing()
    const again = await findButton('Try again')
    const slow = held()
    api.on('events', slow.handler)

    await userEvent.click(again)

    await waitFor(() => expect(again.getAttribute('aria-busy')).toBe('true'))
    expect(screen.getByRole('heading', { name: 'Individual visits' })).toBeDefined()
    expect(alerts()).toHaveLength(1)
    expect(document.activeElement).toBe(again)

    slow.answer(problem(503, 'query_timeout'))
    await waitFor(() => expect(again.getAttribute('aria-busy')).not.toBe('true'))
    expect(button('Try again')).toBe(again)
    expect(document.activeElement).toBe(again)
  })

  it('moves the focus to the last 30 days when the list comes empty', async () => {
    const api = quiet(0)
    show()
    await nothing()
    const again = await findButton('Try again')
    api.on('events', () => json({ items: [] }))

    await userEvent.click(again)

    await waitFor(() => expect(screen.queryByRole('heading', { name: 'Individual visits' })).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(recent()))
  })

  it('moves the focus to the last 30 days when the series comes all zero', async () => {
    const api = fakeApi()
    api.on('timeseries?interval=day', () => problem(503, 'query_timeout'))
    show()
    const again = await findButton('Try again')
    api.on('timeseries?interval=day', () => json(daily()))

    await userEvent.click(again)

    await nothing()
    expect(screen.queryByRole('group', { name: 'Group visits' })).toBeNull()
    await waitFor(() => expect(document.activeElement).toBe(recent()))
  })
})
