import { useEffect, useId, useRef, type KeyboardEvent, type ReactNode, type SyntheticEvent } from 'react'
import { Button } from './Button'

export interface DialogProps {
  open: boolean
  title: string
  // What will happen, and the error of the action if it fails.
  children: ReactNode
  // Names the permanent action.
  confirmLabel: string
  cancelLabel?: string
  pending?: boolean
  onConfirm: () => void
  // The person gave up: the screen sets open to false.
  onCancel: () => void
}

// The confirmation of a permanent action.
export function Dialog({
  open,
  title,
  children,
  confirmLabel,
  cancelLabel = 'Cancel',
  pending = false,
  onConfirm,
  onCancel,
}: DialogProps) {
  const dialog = useRef<HTMLDialogElement>(null)
  const safe = useRef<HTMLButtonElement>(null)
  const titleId = useId()
  const bodyId = useId()

  useEffect(() => {
    const element = dialog.current
    if (!open || !element) {
      return
    }
    const opener = document.activeElement
    element.showModal()
    safe.current?.focus()

    // Centered as it opens, and then held by its lower edge: what is added, as
    // a failure, makes it grow upwards, and the buttons stay where they were.
    // With no room above, it scrolls inside.
    function hold(dialog: HTMLDialogElement) {
      dialog.style.marginBottom = ''
      dialog.style.maxHeight = ''
      const below = window.innerHeight - dialog.getBoundingClientRect().bottom
      dialog.style.marginBottom = `${below}px`
      dialog.style.maxHeight = `calc(100dvh - ${below}px - 1rem)`
    }
    const holdAgain = () => hold(element)
    hold(element)
    window.addEventListener('resize', holdAgain)

    return () => {
      window.removeEventListener('resize', holdAgain)
      element.close()
      if (opener instanceof HTMLElement) {
        opener.focus()
      }
    }
  }, [open])

  // While the action runs there is nothing left to cancel: it was already sent,
  // and closing would suggest that it was not. Esc does nothing.
  function cancel() {
    if (!pending) {
      onCancel()
    }
  }

  function handleKeyDown(event: KeyboardEvent) {
    if (event.key === 'Escape') {
      event.preventDefault()
      cancel()
    }
  }

  // A request to close that is not a key, such as the back gesture of a phone.
  function handleCancel(event: SyntheticEvent) {
    event.preventDefault()
    cancel()
  }

  // The browser may close it anyway, when asked twice in a row. The event comes
  // later, so it is checked against what the dialog is now.
  function handleClose() {
    const element = dialog.current
    if (!open || !element || element.open) {
      return
    }
    if (pending) {
      element.showModal()
      safe.current?.focus()
    } else {
      onCancel()
    }
  }

  return (
    <dialog
      ref={dialog}
      aria-labelledby={titleId}
      aria-describedby={bodyId}
      onKeyDown={handleKeyDown}
      onCancel={handleCancel}
      onClose={handleClose}
      className="m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-card flex-col overflow-y-auto rounded-box border border-line bg-surface p-4 text-text backdrop:bg-background/80 open:flex sm:p-6"
    >
      {open && (
        <>
          {/* Only the text scrolls when it is long, so that the focus on the
              safe option, below it, does not scroll the title out of sight. */}
          <h2 id={titleId} className="mb-2 shrink-0 wrap-anywhere">
            {title}
          </h2>
          <div id={bodyId} className="flex min-h-24 flex-col gap-3 overflow-y-auto wrap-anywhere">
            {children}
          </div>
          <div className="mt-6 flex shrink-0 flex-col gap-3 sm:flex-row sm:justify-end">
            <Button ref={safe} variant="secondary" disabled={pending} onClick={cancel}>
              {cancelLabel}
            </Button>
            <Button variant="danger" pending={pending} onClick={onConfirm}>
              {confirmLabel}
            </Button>
          </div>
        </>
      )}
    </dialog>
  )
}
