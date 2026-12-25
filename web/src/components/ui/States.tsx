import type { ReactNode } from 'react'
import { cx } from '../../utils/cx'
import { useFilled } from '../../hooks/useFilled'
import { Button } from './Button'
import { PageMessage, PageState } from './PageState'
import { Spinner } from './Spinner'

// The three states of what shows data. With `page`, each fills the page.

export function Loading({ label = 'Loading…', page = false }: { label?: string; page?: boolean }) {
  const filled = useFilled()
  const content = filled && (
    <>
      <Spinner large={page} className={page ? 'text-text' : undefined} />
      {label}
    </>
  )

  if (page) {
    return (
      <PageState>
        {/* The height of both lines is taken before they arrive. */}
        <p role="status" className="flex min-h-22 flex-col items-center gap-4 text-lg text-muted">
          {content}
        </p>
      </PageState>
    )
  }
  // The height of one line and its padding is taken before the text arrives, so
  // that nothing below moves.
  return (
    <p role="status" className="flex min-h-22 items-center justify-center gap-3 py-8 text-muted">
      {content}
    </p>
  )
}

export interface EmptyStateProps {
  title: string
  // What to do next.
  children: ReactNode
  action?: ReactNode
  page?: boolean
}

export function EmptyState({ title, children, action, page = false }: EmptyStateProps) {
  if (page) {
    return (
      <PageState>
        <h1 className="mb-0">{title}</h1>
        <p className="max-w-card text-lg text-balance">{children}</p>
        {action}
      </PageState>
    )
  }
  return (
    <div className="flex flex-col items-center gap-2 py-8 text-center wrap-anywhere">
      <p className="font-semibold">{title}</p>
      <p className="text-muted">{children}</p>
      {action}
    </div>
  )
}

export type ErrorStateProps = {
  message: string
  onRetry: () => void
  // The retry is running.
  pending?: boolean
} & (
  // within: inside the card of what failed. after: below what was already read.
  | { page?: false; title?: never; attempt?: never; place?: 'within' | 'after' }
  // attempt changes with each failure, so that the same one is announced again.
  | { page: true; title: string; attempt?: number; place?: never }
)

export function ErrorState({ message, onRetry, pending, page, title, attempt, place }: ErrorStateProps) {
  const retry = (
    <Button variant="secondary" pending={pending} onClick={onRetry}>
      Try again
    </Button>
  )

  if (page) {
    return (
      <PageState>
        <div key={attempt} role="alert" className="flex flex-col items-center gap-4">
          <PageMessage title={title}>{message}</PageMessage>
        </div>
        {retry}
      </PageState>
    )
  }
  return (
    <div
      className={cx(
        'flex flex-col items-center text-center wrap-anywhere',
        place ? 'gap-2 px-4' : 'gap-3',
        place !== 'after' && 'py-8',
      )}
    >
      <p role="alert" className="text-danger">
        {message}
      </p>
      {retry}
    </div>
  )
}
