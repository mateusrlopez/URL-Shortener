import type { ReactNode } from 'react'
import { IconButton } from './IconButton'
import { Notice } from './Notice'

export interface ToastProps {
  // Why the action failed.
  children: ReactNode
  onClose: () => void
}

// The failure of an action that has no place on the page. At the top of the
// window, over the header and the content, and it stays until it is closed.
export function Toast({ children, onClose }: ToastProps) {
  return (
    <div data-toast className="fixed inset-x-2 top-2 z-30 sm:mx-auto sm:max-w-card">
      <Notice variant="error" aside={<IconButton icon="close" label="Close" onClick={onClose} />}>
        {children}
      </Notice>
    </div>
  )
}
