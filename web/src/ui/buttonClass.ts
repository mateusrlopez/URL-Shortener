import { cx } from './cx'

const variants = {
  primary: 'border-transparent bg-accent text-on-accent not-disabled:hover:brightness-110',
  secondary: 'border-field text-text not-disabled:hover:border-text',
  // For what confirms a permanent action, and for nothing else.
  danger: 'border-transparent bg-danger text-background not-disabled:hover:brightness-110',
}

export type ButtonVariant = keyof typeof variants

// The look of a button, also for a link that acts as one.
export function buttonClass({ variant = 'primary', iconOnly = false }: { variant?: ButtonVariant; iconOnly?: boolean } = {}) {
  return cx(
    'relative inline-flex items-center justify-center rounded-box border font-semibold no-underline',
    iconOnly ? 'size-10 shrink-0' : 'min-h-10 px-4 py-2',
    'cursor-pointer disabled:cursor-default disabled:opacity-60 aria-disabled:cursor-progress',
    variants[variant],
  )
}
