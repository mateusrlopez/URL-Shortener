import type { ReactNode } from 'react'
import { Button } from './Button'
import { Spinner } from './Spinner'

// The three states of what shows data.

export function Loading({ label = 'Loading…' }: { label?: string }) {
  return (
    <p role="status" className="flex items-center justify-center gap-3 py-8 text-muted">
      <Spinner />
      {label}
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
}

export function ErrorState({ message, onRetry, pending }: ErrorStateProps) {
  return (
    <div className="flex flex-col items-center gap-3 py-8 text-center wrap-anywhere">
      <p role="alert" className="text-danger">
        {message}
      </p>
      <Button variant="secondary" pending={pending} onClick={onRetry}>
        Try again
      </Button>
    </div>
  )
}
