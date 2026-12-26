import { cx } from '../../utils/cx'

export interface ToggleProps<Value extends string> {
  // What the options group, as the accessible name.
  label: string
  options: { value: Value; label: string }[]
  value: Value
  onChange: (value: Value) => void
  className?: string
}

// Options side by side, of which one is chosen. The chosen one is filled.
export function Toggle<Value extends string>({ label, options, value, onChange, className }: ToggleProps<Value>) {
  return (
    <div role="group" aria-label={label} className={cx('flex rounded-control border border-field', className)}>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
          className="min-h-10 cursor-pointer px-3 py-2 font-semibold whitespace-nowrap first:rounded-l-[calc(var(--radius-control)-1px)] last:rounded-r-[calc(var(--radius-control)-1px)] aria-pressed:bg-text aria-pressed:text-background sm:px-4"
        >
          {option.label}
        </button>
      ))}
    </div>
  )
}
