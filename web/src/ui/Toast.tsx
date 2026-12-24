import type { ReactNode } from 'react'
import { IconButton } from './IconButton'
import { Notice } from './Notice'

export interface ToastProps {
  // Why the action failed.
  children: ReactNode
  onClose: () => void
}

// The failure of an action that has no place on the page. Over the content, and
// it stays until it is closed: it does not go away by itself.
export function Toast({ children, onClose }: ToastProps) {
  return (
    <div data-toast className="fixed inset-x-4 bottom-4 z-10 sm:left-auto sm:w-full sm:max-w-card">
      <Notice
        variant="error"
        aside={<IconButton icon="close" label="Close" tooltip="Close" tooltipAbove onClick={onClose} />}
      >
        {children}
      </Notice>
    </div>
  )
}
