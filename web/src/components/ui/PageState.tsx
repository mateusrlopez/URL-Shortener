import type { ReactNode } from 'react'
import { Icon } from './Icon'

// A state that fills a page: larger, and centered in the height that is left.
export function PageState({ children }: { children: ReactNode }) {
  return (
    <div data-page-state className="flex flex-1 flex-col items-center justify-center gap-4 px-4 py-6 text-center wrap-anywhere">
      {children}
    </div>
  )
}

// The warning, the title and what happened.
export function PageMessage({ title, children }: { title: string; children: ReactNode }) {
  return (
    <>
      <Icon name="warning" large className="text-danger" />
      <h1 className="mb-0">{title}</h1>
      <p className="max-w-card text-lg text-balance">{children}</p>
    </>
  )
}
