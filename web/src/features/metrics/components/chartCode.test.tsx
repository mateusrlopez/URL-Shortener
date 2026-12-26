import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { alerts, button, fakeApi, show } from '../utils/testApp'

// The code of the chart does not arrive.
vi.mock('./Plot', () => {
  throw new TypeError('Failed to fetch dynamically imported module')
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('AC-WEB-06: the code of the chart', () => {
  it('says that the chart did not load, keeps the rest, and loads the page again', async () => {
    // React reports what the boundary catches.
    vi.spyOn(console, 'error').mockImplementation(() => {})
    fakeApi()
    show()

    await waitFor(() => expect(alerts()).toEqual([expect.stringMatching(/^Could not load the chart\./)]))
    expect(await screen.findByRole('list', { name: 'Browsers' })).toBeDefined()

    const reload = vi.fn()
    vi.stubGlobal('location', { reload })
    await userEvent.click(button('Try again'))
    expect(reload).toHaveBeenCalledOnce()
  })
})
