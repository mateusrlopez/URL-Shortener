import type { ComponentProps, MouseEvent } from 'react'
import { cx } from '../../utils/cx'
import { Spinner } from './Spinner'

const variants = {
  primary: 'border-transparent bg-accent text-on-accent enabled:hover:brightness-110',
  secondary: 'border-field text-text enabled:hover:border-text',
  // For what confirms a permanent action, and for nothing else.
  danger: 'border-transparent bg-danger text-background enabled:hover:brightness-110',
}

export interface ButtonProps extends ComponentProps<'button'> {
  variant?: keyof typeof variants
  // Its action is running.
  pending?: boolean
}

export function Button({ variant = 'primary', pending = false, className, children, onClick, ...props }: ButtonProps) {
  // Not the disabled attribute, which would move the focus away. Preventing the
  // click also stops the form from being submitted, by the Enter key too.
  function handleClick(event: MouseEvent<HTMLButtonElement>) {
    if (pending) {
      event.preventDefault()
      return
    }
    onClick?.(event)
  }

  return (
    <button
      type="button"
      {...props}
      aria-disabled={pending || undefined}
      aria-busy={pending || undefined}
      onClick={handleClick}
      className={cx(
        'relative inline-flex min-h-10 items-center justify-center rounded-box border px-4 py-2 font-semibold',
        'cursor-pointer disabled:cursor-default disabled:opacity-60 aria-disabled:cursor-progress',
        variants[variant],
        className,
      )}
    >
      {/* Hidden by opacity, so that it still sizes and names the button. */}
      <span className={cx(pending && 'opacity-0')}>{children}</span>
      {pending && <Spinner className="absolute" />}
    </button>
  )
}
