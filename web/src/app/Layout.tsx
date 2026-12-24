import { useEffect, useRef } from 'react'
import { Link, Outlet, ScrollRestoration, useLocation } from 'react-router'
import { useSessionSync } from '../features/account/session'
import type { Feature } from './feature'
import { SessionNav } from './SessionNav'

export function Layout({ navigation }: { navigation: Feature['navigation'] }) {
  const main = useRef<HTMLElement>(null)
  const { pathname } = useLocation()
  const shownPath = useRef(pathname)
  useSessionSync()

  // Moving to another page without a new load leaves the focus on a link that
  // may be gone. The first page, and a jump within a page, keep it where it is.
  useEffect(() => {
    if (shownPath.current !== pathname) {
      shownPath.current = pathname
      // The scroll position is left to ScrollRestoration.
      main.current?.focus({ preventScroll: true })
    }
  }, [pathname])

  return (
    <div className="flex min-h-dvh flex-col">
      <a href="#content" className="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:rounded-box focus:bg-surface focus:px-4 focus:py-2">
        Skip to content
      </a>
      <header className="border-b border-line">
        <nav aria-label="Main" className="flex flex-wrap items-center gap-x-5 px-4 py-2">
          <Link to="/" className="inline-flex min-h-10 items-center font-bold no-underline">
            URL Shortener
          </Link>
          {navigation.map(({ to, label }) => (
            <Link key={to} to={to} className="inline-flex min-h-10 items-center">
              {label}
            </Link>
          ))}
          <SessionNav />
        </nav>
      </header>
      {/* A page state takes the whole height left, to be centered in it. */}
      <main
        ref={main}
        id="content"
        tabIndex={-1}
        className="mx-auto w-full max-w-page flex-1 px-4 py-6 wrap-anywhere -outline-offset-2 has-data-page-state:flex has-data-page-state:flex-col sm:py-9"
      >
        <Outlet />
      </main>
      <ScrollRestoration />
    </div>
  )
}
