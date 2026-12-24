import { useQueryClient } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { api } from '../../api/client'
import { ApiError } from '../../api/errors'
import { errorMessage } from '../../api/messages'
import { Button, Notice, PasswordField } from '../../ui'
import { AccountCard } from './AccountCard'
import { confirmation, newPassword } from './fields'
import { endSession } from './session'
import { TextLink } from './TextLink'
import { useEmailToken } from './useEmailToken'
import { useForm } from './useForm'

const title = 'Choose a new password'

export function ResetPasswordPage() {
  const token = useEmailToken()

  if (!token) {
    return (
      <DeadEnd>
        <Notice>Open the link in the email again, or ask for a new one.</Notice>
      </DeadEnd>
    )
  }
  return <Reset key={token} token={token} />
}

function Reset({ token }: { token: string }) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const form = useForm({ password: newPassword, confirmPassword: confirmation('password') }, async ({ password }) => {
    await api.POST('/auth/password-reset', { body: { token, password } })
    // Every session ended, and the cookies of this browser with it.
    await endSession(client, 'password-changed')
    navigate('/login', { replace: true })
  })

  if (form.error instanceof ApiError && form.error.code === 'invalid_token') {
    return (
      <DeadEnd focusTitle>
        <Notice variant="error">{errorMessage(form.error)} Ask for a new one.</Notice>
      </DeadEnd>
    )
  }

  return (
    <AccountCard title={title}>
      <p className="text-muted">Every session of the account ends when the password changes.</p>
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        <PasswordField
          label="New password"
          name="password"
          autoComplete="new-password"
          hint="12 to 128 characters."
          error={form.errors.password}
        />
        <PasswordField
          label="Confirm new password"
          name="confirmPassword"
          autoComplete="new-password"
          error={form.errors.confirmPassword}
        />
        <Button type="submit" pending={form.pending}>
          Change password
        </Button>
      </form>
    </AccountCard>
  )
}

function DeadEnd({ children, focusTitle }: { children: ReactNode; focusTitle?: boolean }) {
  return (
    <AccountCard title={title} focusTitle={focusTitle}>
      {children}
      <TextLink to="/forgot-password">Ask for a new link</TextLink>
      <TextLink to="/login">Go to the login</TextLink>
    </AccountCard>
  )
}
