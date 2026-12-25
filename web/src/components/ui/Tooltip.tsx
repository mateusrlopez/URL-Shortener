import { useEffect, useRef, useState, type ReactNode } from 'react'
import { cx } from '../../utils/cx'

export interface TooltipProps {
  // The short name of what it is on. The accessible name is the child's own.
  text: string
  // Above where what is below has to stay readable.
  placement?: 'above' | 'below'
  // The button or link.
  children: ReactNode
}

// Shows on hover and on keyboard focus, which the title attribute does not. Esc
// puts it away, so that it does not stay over what is next to it.
export function Tooltip({ text, placement = 'below', children }: TooltipProps) {
  const wrapper = useRef<HTMLSpanElement>(null)
  const [hovered, setHovered] = useState(false)
  const [focused, setFocused] = useState(false)
  const [dismissed, setDismissed] = useState(false)
  const listening = (hovered || focused) && !dismissed

  // On the document: with the pointer over it, the focus is somewhere else.
  useEffect(() => {
    if (!listening) {
      return
    }
    function handleKeyDown(event: KeyboardEvent) {
      if (event.key !== 'Escape') {
        return
      }
      setDismissed(true)
      // In a dialog, the Esc that puts away what is seen does not close the
      // dialog too. Anywhere else the key goes on as it was.
      const element = wrapper.current!
      if (element.closest('dialog') && (hovered || element.querySelector(':focus-visible'))) {
        event.preventDefault()
        event.stopPropagation()
      }
    }
    // Before the handlers of the page.
    document.addEventListener('keydown', handleKeyDown, true)
    return () => document.removeEventListener('keydown', handleKeyDown, true)
  }, [listening, hovered])

  return (
    <span
      ref={wrapper}
      className="group relative inline-flex shrink-0"
      // A finger has no hover, and nothing is shown for it.
      onPointerEnter={(event) => setHovered(event.pointerType !== 'touch')}
      onPointerLeave={() => {
        setHovered(false)
        setDismissed(false)
      }}
      onFocus={() => setFocused(true)}
      onBlur={() => {
        setFocused(false)
        setDismissed(false)
      }}
    >
      {children}
      {/* Aligned to the right, so that it never leaves the window there. The
          padding, not a margin, lets the pointer move onto it. */}
      <span
        aria-hidden="true"
        data-tooltip
        className={cx(
          'absolute right-0 z-20 hidden whitespace-nowrap',
          placement === 'above' ? 'bottom-full pb-1' : 'top-full pt-1',
          !dismissed && 'group-hover:block group-has-[:focus-visible]:block',
        )}
      >
        <span className="block rounded-control border border-field bg-surface px-2 py-1 text-sm font-normal text-text">
          {text}
        </span>
      </span>
    </span>
  )
}
