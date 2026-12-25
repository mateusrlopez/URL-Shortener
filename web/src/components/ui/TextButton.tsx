import type { ComponentProps } from 'react'
import { cx } from '../../utils/cx'

// An action that looks like text, for one that is less than the button beside it.
export function TextButton({ className, ...props }: ComponentProps<'button'>) {
  return (
    <button
      type="button"
      {...props}
      className={cx(
        'inline-flex min-h-10 cursor-pointer items-center rounded-control underline underline-offset-[0.2em]',
        className,
      )}
    />
  )
}
