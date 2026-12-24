import type { ComponentProps } from 'react'
import { cx } from './cx'

// What fills a page alone, centered in the space below the header. The layout
// makes room for it by this attribute.
export function PageState({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      {...props}
      data-page-state
      className={cx('flex flex-1 flex-col items-center justify-center gap-4 text-center wrap-anywhere', className)}
    />
  )
}
