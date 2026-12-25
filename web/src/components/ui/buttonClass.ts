import { cx } from '../../utils/cx'

const variants = {
  primary: 'border-transparent bg-accent text-on-accent not-disabled:hover:brightness-110',
  secondary: 'border-field text-text not-disabled:hover:border-text',
  // For what confirms a permanent action, and for nothing else.
  danger: 'border-transparent bg-danger text-background not-disabled:hover:brightness-110',
  // Only for an icon button: no visible fill or border, and the color of the
  // text around it.
  plain: 'border-transparent',
}

export type ButtonVariant = keyof typeof variants

// The look of a button, which a link that leads somewhere else may also have.
export function buttonClass({
  variant = 'primary',
  iconOnly = false,
  className,
}: { variant?: ButtonVariant; iconOnly?: boolean; className?: string } = {}): string {
  return cx(
    'relative inline-flex min-h-10 items-center justify-center rounded-control border font-semibold no-underline',
    iconOnly ? 'size-10.5 shrink-0 p-0' : 'px-4 py-2',
    'cursor-pointer disabled:cursor-default disabled:opacity-60 aria-disabled:cursor-progress',
    variants[variant],
    className,
  )
}
