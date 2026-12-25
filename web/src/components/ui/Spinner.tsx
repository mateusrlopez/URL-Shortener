import { cx } from '../../utils/cx'

// A ring with a gap, which still reads as "in progress" when it does not turn.
export function Spinner({ large = false, className }: { large?: boolean; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cx(
        'inline-block shrink-0 animate-spin rounded-full border-current border-r-transparent motion-reduce:animate-none',
        large ? 'size-12 border-4' : 'size-4 border-2',
        className,
      )}
    />
  )
}
