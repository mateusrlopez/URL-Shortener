import { useEffect, useState, type ReactNode } from 'react'
import { cx } from './cx'

const variants = {
  info: { border: 'border-field', icon: 'text-muted', symbol: 'i' },
  success: { border: 'border-accent-strong', icon: 'text-accent-strong', symbol: '✓' },
  error: { border: 'border-danger', icon: 'text-danger', symbol: '!' },
}

export interface NoticeProps {
  variant?: keyof typeof variants
  children: ReactNode
  // Stays outside of what is announced.
  action?: ReactNode
}

export function Notice({ variant = 'info', children, action }: NoticeProps) {
  // Screen readers announce an alert that appears with its text, but often not
  // a status: that one has to be on the page before the text arrives.
  const urgent = variant === 'error'
  const [filled, setFilled] = useState(urgent)

  useEffect(() => {
    const timer = setTimeout(() => setFilled(true), 100)
    return () => clearTimeout(timer)
  }, [])

  const { border, icon, symbol } = variants[variant]

  return (
    <div className={cx('flex gap-3 rounded-box border bg-surface p-4', border)}>
      <span aria-hidden="true" className={cx('shrink-0 font-bold', icon)}>
        {symbol}
      </span>
      <div className="flex min-w-0 flex-1 flex-col items-start gap-3">
        <div role={urgent ? 'alert' : 'status'} className="min-h-6 wrap-anywhere">
          {(urgent || filled) && children}
        </div>
        {action}
      </div>
    </div>
  )
}
