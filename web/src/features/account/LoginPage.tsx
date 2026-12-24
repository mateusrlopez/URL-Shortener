import { useQueryClient } from '@tanstack/react-query'
import { Navigate, useLocation, useNavigate } from 'react-router'
import { Button, Field, Notice } from '../../ui'
import { AccountCard } from './AccountCard'
import { email, existingPassword } from './fields'
import { returnPath } from './returnTo'
import { logIn, useSession, type SessionEnd } from './session'
import { TextLink } from './TextLink'
import { useForm } from './useForm'

const notices: Partial<Record<SessionEnd, string>> = {
  'password-changed': 'Your password was changed and every session has ended. Log in with the new password.',
  ended: 'Your session has ended. Log in again.',
}

export function LoginPage() {
  const client = useQueryClient()
  const navigate = useNavigate()
  const target = returnPath(useLocation().search)
  const session = useSession().data
  const form = useForm({ email, password: existingPassword('Enter your password.') }, async (values) => {
    await logIn(client, values.email, values.password)
    navigate(target, { replace: true })
  })

  // Already logged in, here or in another tab.
  if (session?.account) {
    return <Navigate to={target} replace />
  }
  const notice = session?.reason && notices[session.reason]

  return (
    <AccountCard title="Log in">
      {notice && <Notice>{notice}</Notice>}
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        <Field label="Email" name="email" type="email" autoComplete="username" error={form.errors.email} />
        <Field
          label="Password"
          name="password"
          type="password"
          autoComplete="current-password"
          error={form.errors.password}
        />
        <Button type="submit" pending={form.pending}>
          Log in
        </Button>
      </form>
      <div className="flex flex-col">
        <TextLink to="/forgot-password">Forgot your password?</TextLink>
        <TextLink to="/signup">Create an account</TextLink>
      </div>
    </AccountCard>
  )
}
