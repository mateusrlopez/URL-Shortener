import { useState } from 'react'
import { api } from '../../../api/client'
import { errorMessage } from '../../../api/messages'
import { Button, Field, Notice, PasswordField } from '../../../components/ui'
import { useAction } from '../../../hooks/useAction'
import { FooterLink, SoloCard } from '../components/SoloCard'
import { useForm } from '../../../hooks/useForm'
import { confirmation, email, firstName, lastName, newPassword } from '../utils/fields'
import { resentWithoutSession } from '../utils/words'

export function SignupPage() {
  const [address, setAddress] = useState<string>()
  const form = useForm(
    { firstName, lastName, email, password: newPassword, confirmPassword: confirmation('password') },
    async (values) => {
      await api.POST('/auth/signup', { body: values })
      setAddress(values.email.trim())
    },
  )

  if (address !== undefined) {
    return <CheckEmail address={address} />
  }

  return (
    <SoloCard title="Sign up" footer={<FooterLink to="/login">Already have an account? Log in</FooterLink>}>
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        <Field label="First name" name="firstName" autoComplete="given-name" error={form.errors.firstName} />
        <Field label="Last name" name="lastName" autoComplete="family-name" error={form.errors.lastName} />
        <Field label="Email" name="email" type="email" autoComplete="username" error={form.errors.email} />
        <PasswordField
          label="Password"
          name="password"
          autoComplete="new-password"
          hint="12 to 128 characters."
          error={form.errors.password}
        />
        <PasswordField
          label="Confirm password"
          name="confirmPassword"
          autoComplete="new-password"
          error={form.errors.confirmPassword}
        />
        <Button type="submit" pending={form.pending}>
          Create account
        </Button>
      </form>
    </SoloCard>
  )
}

// True whether the address was new, unverified or already in use (AC-AUT-03).
function CheckEmail({ address }: { address: string }) {
  const resend = useAction()
  const [resent, setResent] = useState(false)

  return (
    <SoloCard title="Check your email" focusTitle footer={<FooterLink to="/login">Back to log in</FooterLink>}>
      <p>We sent an email to {address} with what to do next.</p>
      <p className="text-muted">Not there? Look in the spam folder, or send it again.</p>
      {resent && <Notice variant="success">{resentWithoutSession}</Notice>}
      {resend.error !== null && <Notice variant="error">{errorMessage(resend.error)}</Notice>}
      <Button
        variant="secondary"
        pending={resend.pending}
        onClick={() =>
          void resend.run(async () => {
            setResent(false)
            await api.POST('/auth/resend-verification', { body: { email: address } })
            setResent(true)
          })
        }
      >
        Resend email
      </Button>
    </SoloCard>
  )
}
