import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { StrictMode, type ReactNode } from 'react'
import { createMemoryRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/errors'
import { App } from './App'
import type { Feature } from './feature'
import { createRoutes } from './routes'

function openApp(path: string) {
  window.history.pushState(null, '', path)
  render(<App />)
}

// The header asks for the session, which these tests leave unanswered.
beforeEach(() => vi.stubGlobal('fetch', () => new Promise<Response>(() => {})))

const withQueries = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>
)

const heading = () => screen.getByRole('heading', { level: 1 }).textContent

describe('AC-WEB-05: opening a page by its address', () => {
  beforeEach(() => window.history.pushState(null, '', '/'))

  it.each([
    ['/help/reloading', 'Reloading pages', 'Reloading pages · URL Shortener'],
  ])('renders %s inside the layout', (path, title, documentTitle) => {
    openApp(path)

    expect(heading()).toBe(title)
    expect(document.title).toBe(documentTitle)
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeDefined()
    expect(screen.getByRole('main')).toBeDefined()
  })

  // The home page needs a session, which these tests leave unanswered.
  it('renders / inside the layout', () => {
    openApp('/')

    expect(screen.getByRole('status')).toBeDefined()
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeDefined()
    expect(screen.getByRole('main')).toBeDefined()
  })

  it('moves between pages without a new load', async () => {
    openApp('/help/reloading')

    await userEvent.click(screen.getByRole('link', { name: 'URL Shortener' }))

    expect(window.location.pathname).toBe('/')
    expect(screen.queryByRole('heading', { name: 'Reloading pages' })).toBeNull()
  })

  it.each(['/nothing', '/help/nothing'])('shows the not-found page inside the app for %s', (path) => {
    openApp(path)

    expect(heading()).toBe('Page not found')
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeDefined()
  })
})

describe('moving between pages', () => {
  beforeEach(() => {
    window.history.pushState(null, '', '/nothing')
    vi.spyOn(window, 'scrollTo')
  })
  afterEach(() => vi.restoreAllMocks())

  // StrictMode, as in main.tsx, runs effects twice.
  const open = () => render(<App />, { wrapper: StrictMode })

  it('leaves the focus alone on the first load', () => {
    open()

    expect(document.activeElement).toBe(document.body)
  })

  it('focuses the main content and scrolls to the top', async () => {
    open()
    vi.mocked(window.scrollTo).mockClear()

    await userEvent.click(screen.getByRole('link', { name: 'Go to the home page' }))

    expect(document.activeElement).toBe(screen.getByRole('main'))
    expect(window.scrollTo).toHaveBeenCalledWith(0, 0)
  })

  it('keeps the skip link pointing at the main content, without leaving the page', async () => {
    open()
    const skip = screen.getByRole('link', { name: 'Skip to content' })

    await userEvent.click(skip)

    expect(window.location.hash).toBe('#content')
    expect(window.location.pathname).toBe('/nothing')
    expect(document.getElementById('content')).toBe(screen.getByRole('main'))
    expect(screen.getByRole('main').tabIndex).toBe(-1)
  })
})

describe('the layout', () => {
  it('shows a message when it fails itself', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const broken = {
      to: '/',
      get label(): string {
        throw new Error('boom')
      },
    }
    const router = createMemoryRouter(createRoutes([{ routes: [], navigation: [broken] }]))

    render(<RouterProvider router={router} />, { wrapper: withQueries })

    expect(screen.getByRole('alert').textContent).toContain('Something unexpected happened.')
    expect(screen.getByRole('main')).toBeDefined()
    vi.restoreAllMocks()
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

    render(<RouterProvider router={router} />, { wrapper: withQueries })

    expect(screen.getByRole('alert').textContent).toContain(message)
    expect(screen.getByRole('link', { name: 'Broken' })).toBeDefined()
    expect(screen.getByRole('main')).toBeDefined()
    vi.restoreAllMocks()
  })
})
