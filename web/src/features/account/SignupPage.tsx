import { useState } from 'react'
import { api } from '../../api/client'
import { errorMessage } from '../../api/messages'
import { Button, Field, Notice, PasswordField } from '../../ui'
import { AccountCard } from './AccountCard'
import { confirmation, email, newPassword } from './fields'
import { TextLink } from './TextLink'
import { useAction } from './useAction'
import { useForm } from './useForm'

export function SignupPage() {
  const [address, setAddress] = useState<string>()
  const form = useForm({ email, password: newPassword, confirmPassword: confirmation('password') }, async (values) => {
    await api.POST('/auth/signup', { body: values })
    setAddress(values.email.trim())
  })

  if (address !== undefined) {
    return <CheckEmail address={address} />
  }

  return (
    <AccountCard title="Sign up">
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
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
      <TextLink to="/login">Already have an account? Log in</TextLink>
    </AccountCard>
  )
}

// True whether the address was new, unverified or already in use (AC-AUT-03).
function CheckEmail({ address }: { address: string }) {
  const resend = useAction()
  const [resent, setResent] = useState(false)

  return (
    <AccountCard title="Check your email" focusTitle>
      <p>We sent a message to {address} with what to do next.</p>
      {resent && (
        <Notice variant="success">
          If this address has an account waiting for verification, a new link is on its way.
        </Notice>
      )}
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
        Resend the email
      </Button>
      <TextLink to="/login">Go to the login</TextLink>
    </AccountCard>
  )
}
