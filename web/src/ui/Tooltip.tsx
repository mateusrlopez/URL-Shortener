import type { ReactNode } from 'react'
import { cx } from './cx'

export interface TooltipProps {
  // The short name of what it is on. The accessible name is the child's own.
  text: string
  // Above, for what is at the bottom of the window.
  above?: boolean
  // The button or link.
  children: ReactNode
}

// Shows on hover and on keyboard focus, which the title attribute does not.
export function Tooltip({ text, above = false, children }: TooltipProps) {
  return (
    <span className="group relative inline-flex shrink-0">
      {children}
      {/* Aligned to the right, so that it never leaves the window there. The
          padding, not a margin, lets the pointer move onto it. */}
      <span
        aria-hidden="true"
        data-tooltip
        className={cx(
          'absolute right-0 z-20 hidden whitespace-nowrap group-hover:block group-has-[:focus-visible]:block',
          above ? 'bottom-full pb-1' : 'top-full pt-1',
        )}
      >
        <span className="block rounded-box border border-field bg-surface px-2 py-1 text-sm text-text">{text}</span>
      </span>
    </span>
  )
}
