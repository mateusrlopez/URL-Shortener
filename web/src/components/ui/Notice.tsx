import type { ReactNode } from 'react'
import { useFilled } from '../../hooks/useFilled'
import { cx } from '../../utils/cx'
import { Icon } from './Icon'

// Its own fill and icon, and no border, so that it never looks like a field.
const variants = {
  info: { fill: 'bg-notice-info', icon: 'info', color: 'text-muted' },
  success: { fill: 'bg-notice-success', icon: 'check', color: 'text-accent-strong' },
  error: { fill: 'bg-notice-error', icon: 'warning', color: 'text-danger' },
} as const

export interface NoticeProps {
  variant?: keyof typeof variants
  children: ReactNode
  // Stays outside of what is announced.
  action?: ReactNode
  // An icon button at the end.
  aside?: ReactNode
  // For a message that says everything by its own size, as the address just
  // created.
  noIcon?: boolean
}

export function Notice({ variant = 'info', children, action, aside, noIcon = false }: NoticeProps) {
  // An alert is announced even when it appears with its text; a status is not.
  const urgent = variant === 'error'
  const filled = useFilled()

  const { fill, icon, color } = variants[variant]

  return (
    <div
      data-notice={variant}
      className={cx('flex items-center gap-3 rounded-control', aside ? 'py-2 pr-2 pl-4' : 'p-4', fill)}
    >
      {!noIcon && <Icon name={icon} className={color} />}
      <div className={cx('flex min-w-0 flex-1 flex-col items-start', noIcon ? 'gap-2' : 'gap-3')}>
        <div role={urgent ? 'alert' : 'status'} className="min-h-6 wrap-anywhere">
          {(urgent || filled) && children}
        </div>
        {action}
      </div>
      {aside}
    </div>
  )
}
