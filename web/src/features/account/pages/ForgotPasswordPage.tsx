import { useState } from 'react'
import { api } from '../../../api/client'
import { Button, Field, Notice } from '../../../components/ui'
import { FooterLink, SoloCard } from '../components/SoloCard'
import { useForm } from '../../../hooks/useForm'
import { email } from '../utils/fields'

export function ForgotPasswordPage() {
  const [sent, setSent] = useState(false)
  const form = useForm({ email }, async (values) => {
    await api.POST('/auth/password-recovery', { body: values })
    setSent(true)
  })
  const back = <FooterLink to="/login">Back to log in</FooterLink>

  if (sent) {
    return (
      <SoloCard key="sent" title="Check your email" focusTitle footer={back}>
        {/* The same for every address (AC-AUT-03). */}
        <p>If this address has an account, we sent it a password reset email. It is valid for 30 minutes.</p>
      </SoloCard>
    )
  }

  return (
    <SoloCard title="Reset your password" footer={back}>
      <p className="text-muted">Enter your email to get a password reset email.</p>
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        <Field label="Email" name="email" type="email" autoComplete="email" error={form.errors.email} />
        <Button type="submit" pending={form.pending}>
          Send reset email
        </Button>
      </form>
    </SoloCard>
  )
}
