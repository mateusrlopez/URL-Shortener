import type { ReactNode } from 'react'
import { cx } from './cx'
import { Icon, type IconName } from './Icon'
import { useFilled } from './useFilled'

const variants: Record<'info' | 'success' | 'error', { border: string; icon: string; name: IconName }> = {
  info: { border: 'border-field', icon: 'text-muted', name: 'info' },
  success: { border: 'border-accent-strong', icon: 'text-accent-strong', name: 'check' },
  error: { border: 'border-danger', icon: 'text-danger', name: 'warning' },
}

export interface NoticeProps {
  variant?: keyof typeof variants
  children: ReactNode
  // Stays outside of what is announced.
  action?: ReactNode
  // A control of the box itself, beside the message.
  aside?: ReactNode
}

export function Notice({ variant = 'info', children, action, aside }: NoticeProps) {
  // An alert is announced even when it appears with its text; a status is not.
  const urgent = variant === 'error'
  const filled = useFilled()

  const { border, icon, name } = variants[variant]

  return (
    <div className={cx('flex items-center gap-3 rounded-box border bg-surface p-4', border)}>
      {/* The icon is centered against the message, however many lines it has. */}
      <div className="grid min-w-0 flex-1 grid-cols-[auto_minmax(0,1fr)] items-center gap-3">
        <Icon name={name} className={icon} />
        <div role={urgent ? 'alert' : 'status'} className="min-h-6 wrap-anywhere">
          {(urgent || filled) && children}
        </div>
        {action && <div className="col-start-2 justify-self-start">{action}</div>}
      </div>
      {aside}
    </div>
  )
}
