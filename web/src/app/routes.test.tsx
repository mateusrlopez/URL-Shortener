import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import { App } from './App'
import type { Feature } from './feature'
import { createRoutes } from './routes'

function openApp(path: string) {
  window.history.pushState(null, '', path)
  render(<App />)
}

const heading = () => screen.getByRole('heading', { level: 1 }).textContent

describe('AC-WEB-05: opening a page by its address', () => {
  beforeEach(() => window.history.pushState(null, '', '/'))

  it.each([
    ['/', 'URL Shortener', 'URL Shortener'],
    ['/help/reloading', 'Reloading pages', 'Reloading pages · URL Shortener'],
  ])('renders %s inside the layout', (path, title, documentTitle) => {
    openApp(path)

    expect(heading()).toBe(title)
    expect(document.title).toBe(documentTitle)
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeDefined()
    expect(screen.getByRole('main')).toBeDefined()
  })

  it('moves between pages without a new load', async () => {
    openApp('/')

    await userEvent.click(screen.getByRole('link', { name: 'About reloading pages' }))

    expect(heading()).toBe('Reloading pages')
    expect(window.location.pathname).toBe('/help/reloading')
  })

  it.each(['/nothing', '/help/nothing'])('shows the not-found page inside the app for %s', (path) => {
    openApp(path)

    expect(heading()).toBe('Page not found')
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeDefined()
  })
})

describe('features', () => {
  const feature = (throwing: unknown): Feature => ({
    navigation: [{ to: '/broken', label: 'Broken' }],
    routes: [
      {
        path: 'broken',
        Component: () => {
          throw throwing
        },
      },
    ],
  })

  it.each([
    ['a render error', new Error('boom'), 'Something unexpected happened.'],
    ['an API error', new ApiError('network'), 'The server could not be reached.'],
  ])('keeps the layout and shows a message after %s', (_, thrown, message) => {
    // React and the router report the caught error on the console.
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const router = createMemoryRouter(createRoutes([feature(thrown)]), { initialEntries: ['/broken'] })

    render(<RouterProvider router={router} />)

    expect(screen.getByRole('alert').textContent).toContain(message)
    expect(screen.getByRole('link', { name: 'Broken' })).toBeDefined()
    expect(screen.getByRole('main')).toBeDefined()
    vi.restoreAllMocks()
  })
})
