import { useEffect, useRef, type ReactNode } from 'react'
import { Link, Outlet, ScrollRestoration, useLocation, useNavigationType } from 'react-router'
import type { Feature } from '../../app/feature'

export interface LayoutProps {
  navigation: Feature['navigation']
  // The end of the header, for what depends on who is looking.
  account?: ReactNode
}

export function Layout({ navigation, account }: LayoutProps) {
  const main = useRef<HTMLElement>(null)
  const { pathname, state } = useLocation()
  const shownPath = useRef(pathname)
  // What had the focus last inside the content.
  const lastFocused = useRef<Element>(null)
  // Set by a redirect that replaces nothing the person has seen, as in a first
  // load. Going back or forward to that entry is a navigation like any other.
  const keepFocus = useNavigationType() === 'REPLACE' && state?.keepFocus === true

  // Moving to another page without a new load leaves the focus on a link that
  // may be gone. The first page and a jump within a page keep it where it is, and
  // so does a marked redirect, unless it removed what had the focus.
  useEffect(() => {
    if (shownPath.current !== pathname) {
      shownPath.current = pathname
      const lost = lastFocused.current?.isConnected === false && document.activeElement === document.body
      if (!keepFocus || lost) {
        // The scroll position is left to ScrollRestoration.
        main.current?.focus({ preventScroll: true })
      }
    }
  }, [pathname, keepFocus])

  return (
    <div className="flex min-h-dvh flex-col">
      <a href="#content" className="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:rounded-control focus:bg-surface focus:px-4 focus:py-2">
        Skip to content
      </a>
      <header className="border-b border-line">
        <nav aria-label="Main" className="flex min-h-14 items-center gap-x-2 px-4 py-2">
          <Link to="/" className="inline-flex min-h-10 items-center font-bold whitespace-nowrap no-underline">
            URL Shortener
          </Link>
          {navigation.map(({ to, label }) => (
            <Link key={to} to={to} className="inline-flex min-h-10 items-center">
              {label}
            </Link>
          ))}
          {/* The margin lines the drawing of the last icon up with the padding. */}
          <div className="-mr-2.5 ml-auto flex min-w-0 items-center justify-end gap-2 pl-2 sm:pl-0">{account}</div>
        </nav>
      </header>
      {/* A page state takes the whole height left, to be centered in it. */}
      <main
        ref={main}
        onFocus={(event) => (lastFocused.current = event.target)}
        id="content"
        tabIndex={-1}
        className="mx-auto w-full max-w-page flex-1 px-4 py-6 wrap-anywhere -outline-offset-2 has-data-page-state:flex has-data-page-state:flex-col sm:pt-9 sm:pb-10"
      >
        <Outlet />
      </main>
      <ScrollRestoration />
    </div>
  )
}
