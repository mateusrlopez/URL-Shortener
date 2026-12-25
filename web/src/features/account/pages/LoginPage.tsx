import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, Navigate, useLocation, useNavigate } from 'react-router'
import { Button, Field, Notice } from '../../../components/ui'
import { FooterLink, SoloCard } from '../components/SoloCard'
import { useForm } from '../../../hooks/useForm'
import { useSession } from '../hooks/useSession'
import { email, existingPassword } from '../utils/fields'
import { returnPath } from '../utils/returnTo'
import { logIn, type SessionEnd } from '../utils/session'

const notices: Partial<Record<SessionEnd, { variant: 'success' | 'info'; text: string }>> = {
  'password-changed': {
    variant: 'success',
    text: 'Your password was changed and every session has ended. Log in with the new password.',
  },
  ended: { variant: 'info', text: 'Your session has ended. Log in again.' },
}

export function LoginPage() {
  const client = useQueryClient()
  const navigate = useNavigate()
  const target = returnPath(useLocation().search)
  const session = useSession().data
  // Used as a login: answered that there is no session, or sent before any
  // answer.
  const [used, setUsed] = useState(false)
  if (session && !session.account && !used) {
    setUsed(true)
  }
  const form = useForm({ email, password: existingPassword('Enter your password.') }, async (values) => {
    setUsed(true)
    await logIn(client, values.email, values.password)
    navigate(target, { replace: true })
  })

  // Already logged in, here or in another tab.
  if (session?.account) {
    // Found logged in before that, the focus stays where it is, as in
    // RequireSession.
    return <Navigate to={target} replace state={{ keepFocus: !used }} />
  }
  const notice = session?.reason && notices[session.reason]

  return (
    <SoloCard
      title="Log in"
      footer={<FooterLink to="/signup">Create an account</FooterLink>}
    >
      {notice && !form.failure && <Notice variant={notice.variant}>{notice.text}</Notice>}
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        <Field label="Email" name="email" type="email" autoComplete="username" error={form.errors.email} />
        <div className="flex flex-col">
          <Field
            label="Password"
            name="password"
            type="password"
            autoComplete="current-password"
            error={form.errors.password}
          />
          {/* The margin takes back part of the gap, which the area to touch
              already gives. */}
          <Link to="/forgot-password" className="-mb-3 inline-flex min-h-10 items-center self-start">
            Forgot your password?
          </Link>
        </div>
        <Button type="submit" pending={form.pending}>
          Log in
        </Button>
      </form>
    </SoloCard>
  )
}
