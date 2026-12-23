import { useEffect, useRef } from 'react'
import { Link, Outlet, ScrollRestoration, useLocation } from 'react-router'
import type { Feature } from './feature'

export function Layout({ navigation }: { navigation: Feature['navigation'] }) {
  const main = useRef<HTMLElement>(null)
  const { pathname } = useLocation()
  const shownPath = useRef(pathname)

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
    <div className="min-h-screen text-slate-900">
      <a href="#content" className="sr-only focus:not-sr-only focus:absolute focus:bg-white focus:p-2">
        Skip to content
      </a>
      <header className="border-b border-slate-200">
        <nav aria-label="Main" className="mx-auto flex max-w-3xl flex-wrap items-center gap-4 p-4">
          <Link to="/" className="font-semibold">
            URL Shortener
          </Link>
          {navigation.map(({ to, label }) => (
            <Link key={to} to={to}>
              {label}
            </Link>
          ))}
        </nav>
      </header>
      <main ref={main} id="content" tabIndex={-1} className="mx-auto max-w-3xl p-4 break-words">
        <Outlet />
      </main>
      <ScrollRestoration />
    </div>
  )
}
