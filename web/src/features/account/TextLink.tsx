import { Link, type LinkProps } from 'react-router'

// A link on its own line, tall enough to touch.
export function TextLink(props: LinkProps) {
  return <Link {...props} className="inline-flex min-h-10 items-center self-start" />
}
