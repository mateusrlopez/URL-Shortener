import type { ComponentProps, MouseEvent } from 'react'
import { cx } from '../../utils/cx'
import { buttonClass, type ButtonVariant } from './buttonClass'
import { Spinner } from './Spinner'

export interface ButtonProps extends ComponentProps<'button'> {
  variant?: ButtonVariant
  // Square, for an icon alone.
  iconOnly?: boolean
  // Its action is running.
  pending?: boolean
}

export function Button({
  variant = 'primary',
  iconOnly = false,
  pending = false,
  className,
  children,
  onClick,
  ...props
}: ButtonProps) {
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
      className={buttonClass({ variant, iconOnly, className })}
    >
      {/* Hidden by opacity, so that it still sizes and names the button. */}
      <span className={cx(pending && 'opacity-0')}>{children}</span>
      {pending && <Spinner className="absolute" />}
    </button>
  )
}
