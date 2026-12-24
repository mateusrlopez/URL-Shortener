import { useState } from 'react'
import { api } from '../../api/client'
import { Button, Field, Notice } from '../../ui'
import { AccountCard } from './AccountCard'
import { email } from './fields'
import { TextLink } from './TextLink'
import { useForm } from './useForm'

export function ForgotPasswordPage() {
  const [sent, setSent] = useState(false)
  const form = useForm({ email }, async (values) => {
    await api.POST('/auth/password-recovery', { body: values })
    setSent(true)
  })

  if (sent) {
    return (
      <AccountCard title="Check your email" focusTitle>
        {/* The same for every address (AC-AUT-03). */}
        <p>If this address has an account, we sent it a link to choose a new password. It works for 30 minutes.</p>
        <TextLink to="/login">Back to the login</TextLink>
      </AccountCard>
    )
  }

  return (
    <AccountCard title="Reset your password">
      <p className="text-muted">Enter your email to receive a link that sets a new password.</p>
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        <Field label="Email" name="email" type="email" autoComplete="email" error={form.errors.email} />
        <Button type="submit" pending={form.pending}>
          Send the link
        </Button>
      </form>
      <TextLink to="/login">Back to the login</TextLink>
    </AccountCard>
  )
}
