import { useId, type ComponentProps, type ReactNode } from 'react'
import { cx } from '../../utils/cx'
import { Icon } from './Icon'

export interface FieldProps extends Omit<ComponentProps<'input'>, 'type'> {
  label: string
  // Password managers and the form submission go by the name.
  name: string
  type?: 'text' | 'email' | 'password' | 'datetime-local'
  // May mark a part of it.
  hint?: ReactNode
  // Says how to fix it. Takes the place of the hint.
  error?: string
  // An icon button inside the input, at its end.
  action?: ReactNode
}

export function Field({ label, type = 'text', hint, error, action, id, className, ...props }: FieldProps) {
  const generated = useId()
  const inputId = id ?? generated
  const descriptionId = error || hint ? `${inputId}-${error ? 'error' : 'hint'}` : undefined

  return (
    <div className={cx('flex min-w-0 flex-col gap-1', className)}>
      <label htmlFor={inputId} className="text-sm text-muted">
        {label}
      </label>
      <div className="relative flex">
        <input
          {...props}
          id={inputId}
          type={type}
          aria-invalid={error ? true : undefined}
          aria-describedby={descriptionId}
          className={cx(
            'block min-h-10 w-full min-w-0 rounded-control border bg-surface px-3 py-2 text-text disabled:opacity-60',
            // What is typed never runs under the button.
            action !== undefined && 'pr-12',
            error ? 'border-danger' : 'border-field',
          )}
        />
        {action !== undefined && <div className="absolute top-0 right-0 flex text-muted">{action}</div>}
      </div>
      {error ? (
        <p id={descriptionId} className="mt-1 flex items-start gap-2 text-sm text-danger">
          <Icon name="warning" />
          <span>{error}</span>
        </p>
      ) : (
        hint && (
          <p id={descriptionId} className="mt-1 text-sm text-muted">
            {hint}
          </p>
        )
      )}
    </div>
  )
}
