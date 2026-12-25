import { useId, type ComponentProps } from 'react'
import { cx } from '../../utils/cx'

export interface FieldProps extends Omit<ComponentProps<'input'>, 'type'> {
  label: string
  // Password managers and the form submission go by the name.
  name: string
  type?: 'text' | 'email' | 'password' | 'datetime-local'
  hint?: string
  // Says how to fix it.
  error?: string
}

export function Field({ label, type = 'text', hint, error, id, className, ...props }: FieldProps) {
  const generated = useId()
  const inputId = id ?? generated
  const hintId = hint ? `${inputId}-hint` : undefined
  const errorId = error ? `${inputId}-error` : undefined

  return (
    <div className={cx('flex min-w-0 flex-col gap-1', className)}>
      <label htmlFor={inputId} className="text-sm text-muted">
        {label}
      </label>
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
  )
}
