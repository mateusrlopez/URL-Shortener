import { useQueryClient } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import { api } from '../../../api/client'
import { ApiError } from '../../../api/errors'
import { Button, buttonClass, Notice, PasswordField } from '../../../components/ui'
import { FooterLink, SoloCard } from '../components/SoloCard'
import { useEmailToken } from '../hooks/useEmailToken'
import { useForm } from '../../../hooks/useForm'
import { confirmation, newPassword } from '../utils/fields'
import { endSession } from '../utils/session'

const title = 'Choose a new password'

export function ResetPasswordPage() {
  const token = useEmailToken()

  if (!token) {
    return (
      <DeadEnd>
        <Notice>Open the password reset email again, or ask for a new one.</Notice>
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
        <Notice variant="error">This password reset email is no longer valid. It has expired or was already used.</Notice>
      </DeadEnd>
    )
  }

  return (
    <SoloCard title={title}>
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
    </SoloCard>
  )
}

function DeadEnd({ children, focusTitle }: { children: ReactNode; focusTitle?: boolean }) {
  return (
    <SoloCard title={title} focusTitle={focusTitle} footer={<FooterLink to="/login">Back to log in</FooterLink>}>
      {children}
      <Link to="/forgot-password" className={buttonClass()}>
        Ask for a new email
      </Link>
    </SoloCard>
  )
}
