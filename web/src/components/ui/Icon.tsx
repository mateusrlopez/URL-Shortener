import type { ReactNode } from 'react'
import { cx } from '../../utils/cx'

// Drawn for this app on a grid of 24, with a stroke of 2 and round ends. Each is
// balanced on the center of the grid, so that the center of its box is the
// center of the drawing.
const eye = (
  <>
    <path d="M3 12c2.2-4 5.2-6 9-6s6.8 2 9 6c-2.2 4-5.2 6-9 6s-6.8-2-9-6Z" />
    <circle cx="12" cy="12" r="3" />
  </>
)

const icons = {
  'log-in': (
    <>
      <path d="M14 4h5a1 1 0 0 1 1 1v14a1 1 0 0 1-1 1h-5" />
      <path d="M4 12h11M11 8l4 4-4 4" />
    </>
  ),
  'log-out': (
    <>
      <path d="M10 4H5a1 1 0 0 0-1 1v14a1 1 0 0 0 1 1h5" />
      <path d="M9 12h11M16 8l4 4-4 4" />
    </>
  ),
  show: eye,
  hide: (
    <>
      {eye}
      <path d="M4 4l16 16" />
    </>
  ),
  copy: (
    <>
      <rect x="9" y="9" width="11" height="11" rx="2" />
      <path d="M5 15H4V5a1 1 0 0 1 1-1h10v1" />
    </>
  ),
  back: <path d="M15.5 5l-7 7 7 7" />,
  previous: <path d="M15 6l-6 6 6 6" />,
  next: <path d="M9 6l6 6-6 6" />,
  close: <path d="M6 6l12 12M18 6L6 18" />,
  info: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 11v6M12 7.5v.01" />
    </>
  ),
  check: <path d="M4 12l5 5L20 7" />,
  warning: (
    <>
      <path d="M12 3.5 21.5 20.5h-19Z" />
      <path d="M12 10v4.5M12 17.5v.01" />
    </>
  ),
} satisfies Record<string, ReactNode>

export type IconName = keyof typeof icons

export interface IconProps {
  name: IconName
  // For a state that fills a page.
  large?: boolean
  className?: string
}

// Decoration: what it means is said by the text or the name beside it.
export function Icon({ name, large = false, className }: IconProps) {
  return (
    <svg
      aria-hidden="true"
      focusable="false"
      data-icon={name}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={cx('block shrink-0', large ? 'size-12' : 'size-5', className)}
    >
      {icons[name]}
    </svg>
  )
}
