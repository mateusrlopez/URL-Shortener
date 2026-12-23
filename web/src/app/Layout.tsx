import { Link, Outlet } from 'react-router'
import type { Feature } from './feature'

export function Layout({ navigation }: { navigation: Feature['navigation'] }) {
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
      <main id="content" tabIndex={-1} className="mx-auto max-w-3xl p-4 break-words">
        <Outlet />
      </main>
    </div>
  )
}
