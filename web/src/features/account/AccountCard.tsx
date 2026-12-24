import { useEffect, useRef, type ReactNode } from 'react'
import { usePageTitle } from '../../app/usePageTitle'
import { Card } from '../../ui'

export interface AccountCardProps {
  title: string
  children: ReactNode
  // The content replaced a form that had the focus, which would be lost.
  focusTitle?: boolean
}

// The one centered card of the screens that need no session.
export function AccountCard({ title, children, focusTitle = false }: AccountCardProps) {
  const heading = useRef<HTMLHeadingElement>(null)
  usePageTitle(title)

  useEffect(() => {
    if (focusTitle) {
      heading.current?.focus()
    }
  }, [focusTitle])

  return (
    <Card className="mx-auto flex max-w-card flex-col gap-4">
      <h1 ref={heading} tabIndex={-1} className="mb-0!">
        {title}
      </h1>
      {children}
    </Card>
  )
}
