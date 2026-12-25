import type { ComponentProps } from 'react'
import { cx } from '../../utils/cx'

export interface CardProps extends ComponentProps<'div'> {
  // Without padding, for a list whose rows bring their own.
  flush?: boolean
}

export function Card({ flush = false, className, ...props }: CardProps) {
  return (
    <div
      {...props}
      className={cx('min-w-0 rounded-box border border-line bg-surface', !flush && 'p-4 sm:p-6', className)}
    />
  )
}
