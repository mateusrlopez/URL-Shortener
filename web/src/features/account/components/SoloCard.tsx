import { useEffect, useRef, type ReactNode } from 'react'
import { Link, type LinkProps } from 'react-router'
import { Card } from '../../../components/ui'
import { usePageTitle } from '../../../hooks/usePageTitle'

export interface SoloCardProps {
  title: string
  children: ReactNode
  // The ways out of the screen, below a divider.
  footer?: ReactNode
  // The content replaced a form or a button that had the focus, which would be
  // lost.
  focusTitle?: boolean
}

// The one centered card of the screens that need no session, at the top of the
// page, so that it does not move when a notice or an error appears.
export function SoloCard({ title, children, footer, focusTitle = false }: SoloCardProps) {
  const heading = useRef<HTMLHeadingElement>(null)
  usePageTitle(title)

  useEffect(() => {
    if (focusTitle) {
      heading.current?.focus()
    }
  }, [focusTitle])

  return (
    <Card className="mx-auto flex w-full max-w-card flex-col gap-4">
      <h1 ref={heading} tabIndex={-1} className="mb-0">
        {title}
      </h1>
      {children}
      {footer && <div className="-mb-1 flex flex-col items-center border-t border-line pt-2 sm:-mb-2">{footer}</div>}
    </Card>
  )
}

// A link of the footer, on its own line and tall enough to touch.
export function FooterLink(props: LinkProps) {
  return <Link {...props} className="inline-flex min-h-10 items-center text-center" />
}
