import { useState, type KeyboardEvent, type ReactNode } from 'react'
import { cx } from '../../utils/cx'

export interface TooltipProps {
  // The short name of what it is on. The accessible name is the child's own.
  text: string
  // The button or link.
  children: ReactNode
}

// Shows on hover and on keyboard focus, which the title attribute does not. Esc
// puts it away, so that it does not stay over what is below.
export function Tooltip({ text, children }: TooltipProps) {
  const [dismissed, setDismissed] = useState(false)
  const restore = () => setDismissed(false)

  function handleKeyDown(event: KeyboardEvent) {
    if (event.key === 'Escape') {
      setDismissed(true)
    }
  }

  return (
    <span className="group relative inline-flex shrink-0" onKeyDown={handleKeyDown} onMouseLeave={restore} onBlur={restore}>
      {children}
      {/* Aligned to the right, so that it never leaves the window there. The
          padding, not a margin, lets the pointer move onto it. */}
      <span
        aria-hidden="true"
        data-tooltip
        className={cx(
          'absolute top-full right-0 z-20 hidden pt-1 whitespace-nowrap',
          !dismissed && 'group-hover:block group-has-[:focus-visible]:block',
        )}
      >
        <span className="block rounded-control border border-field bg-surface px-2 py-1 text-sm font-normal text-text">
          {text}
        </span>
      </span>
    </span>
  )
}
