import { useId, type ComponentProps, type ReactNode } from 'react'
import { cx } from './cx'

export interface FieldProps extends Omit<ComponentProps<'input'>, 'type'> {
  label: string
  // Password managers and the form submission go by the name.
  name: string
  type?: 'text' | 'email' | 'password' | 'datetime-local'
  hint?: string
  // Says how to fix it.
  error?: string
  // A button of the field, beside the input, so that it never covers the text.
  action?: ReactNode
}

export function Field({ label, type = 'text', hint, error, action, id, className, ...props }: FieldProps) {
  const generated = useId()
  const inputId = id ?? generated
  const hintId = hint ? `${inputId}-hint` : undefined
  const errorId = error ? `${inputId}-error` : undefined

  const input = (
    <input
      {...props}
      id={inputId}
      type={type}
      aria-invalid={error ? true : undefined}
      aria-describedby={cx(hintId, errorId) || undefined}
      className={cx(
        'block min-h-10 w-full min-w-0 rounded-box border bg-surface px-3 py-2 text-text disabled:opacity-60',
        error ? 'border-danger' : 'border-field',
      )}
    />
  )

  return (
    <div className={cx('flex min-w-0 flex-col gap-1', className)}>
      <label htmlFor={inputId} className="text-sm text-muted">
        {label}
      </label>
      {action ? (
        <div className="flex gap-2">
          {input}
          {action}
        </div>
      ) : (
        input
      )}
      {/* Set apart from the input a little more than the label is. */}
      {(hint || error) && (
        <div className="mt-1 flex flex-col gap-1">
          {hint && (
            <p id={hintId} className="text-sm text-muted">
              {hint}
            </p>
          )}
          {error && (
            <p id={errorId} className="text-sm text-danger">
              {error}
            </p>
          )}
        </div>
      )}
    </div>
  )
}
