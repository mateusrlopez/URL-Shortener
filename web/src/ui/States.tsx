import type { ReactNode } from 'react'
import { Button } from './Button'
import { Icon } from './Icon'
import { PageState } from './PageState'
import { Spinner } from './Spinner'
import { useFilled } from './useFilled'

// The three states of what shows data.

export interface LoadingProps {
  label?: string
  // It is all the page has: larger, and centered in it.
  page?: boolean
}

export function Loading({ label = 'Loading…', page = false }: LoadingProps) {
  const filled = useFilled()

  // The height of one line and its padding is taken before the text arrives, so
  // that nothing below moves.
  if (page) {
    return (
      <PageState>
        <p role="status" className="flex min-h-22 flex-col items-center gap-4 text-2xl text-muted">
          {filled && (
            <>
              <Spinner large />
              {label}
            </>
          )}
        </p>
      </PageState>
    )
  }

  return (
    <p role="status" className="flex min-h-22 items-center justify-center gap-3 py-8 text-muted">
      {filled && (
        <>
          <Spinner />
          {label}
        </>
      )}
    </p>
  )
}

export interface EmptyStateProps {
  title: string
  // What to do next.
  children: ReactNode
  action?: ReactNode
}

export function EmptyState({ title, children, action }: EmptyStateProps) {
  return (
    <div className="flex flex-col items-center gap-2 py-8 text-center wrap-anywhere">
      <p className="font-semibold">{title}</p>
      <p className="text-muted">{children}</p>
      {action}
    </div>
  )
}

export interface ErrorStateProps {
  message: string
  onRetry: () => void
  // The retry is running.
  pending?: boolean
  // It is all the page has: larger, with an icon, and centered in it.
  page?: boolean
}

export function ErrorState({ message, onRetry, pending, page = false }: ErrorStateProps) {
  const retry = (
    <Button variant="secondary" pending={pending} onClick={onRetry}>
      Try again
    </Button>
  )
  if (page) {
    return (
      <PageState>
        <Icon name="warning" large className="text-danger" />
        <p role="alert" className="text-2xl text-danger">
          {message}
        </p>
        {retry}
      </PageState>
    )
  }

  return (
    <div className="flex flex-col items-center gap-3 py-8 text-center wrap-anywhere">
      <p role="alert" className="text-danger">
        {message}
      </p>
      {retry}
    </div>
  )
}
