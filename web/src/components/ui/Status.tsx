import type { components } from '../../api/schema.gen'
import { cx } from '../../utils/cx'

type LinkStatus = components['schemas']['LinkStatus']

// Each status has its own shape and its name, so that color is never needed.
const statuses: Record<LinkStatus, { name: string; shape: string; text: string }> = {
  active: { name: 'Active', shape: 'size-2.5 rounded-full bg-accent-strong', text: 'text-text' },
  expired: { name: 'Expired', shape: 'size-2.5 rounded-full border-2 border-muted', text: 'text-muted' },
  deactivated: { name: 'Deactivated', shape: 'h-0.5 w-2.5 bg-muted', text: 'text-muted' },
}

export function Status({ status }: { status: LinkStatus }) {
  const { name, shape, text } = statuses[status]

  return (
    <span className={cx('inline-flex items-center gap-2 text-sm whitespace-nowrap', text)}>
      <span aria-hidden="true" data-shape={status} className={cx('shrink-0', shape)} />
      {name}
    </span>
  )
}
