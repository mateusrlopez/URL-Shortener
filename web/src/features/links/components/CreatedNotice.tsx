import { useEffect, useRef } from 'react'
import { CopyButton, Notice } from '../../../components/ui'
import type { Link } from '../hooks/useLinks'
import { ShortAddress } from './ShortAddress'

// The address just created, the largest text of the screen.
export function CreatedNotice({ link }: { link: Link }) {
  const copy = useRef<HTMLButtonElement>(null)

  useEffect(() => copy.current?.focus(), [])

  return (
    <Notice variant="success" noIcon action={<CopyButton ref={copy} variant="primary" value={link.shortUrl} label="Copy address" />}>
      Your link is ready.
      <span className="mt-1 block text-address font-semibold -tracking-[0.01em] text-accent-strong sm:text-address-wide">
        <ShortAddress url={link.shortUrl} />
      </span>
    </Notice>
  )
}
