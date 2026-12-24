import { useState } from 'react'
import { api } from '../../api/client'
import { Button, Field, Notice } from '../../ui'
import { email } from './fields'
import { useForm } from './useForm'

// The answer is the same whether or not the address has an account (AC-AUT-03),
// and so is what is said about it.
export function ResendForm() {
  const [sent, setSent] = useState(false)
  const form = useForm({ email }, async (values) => {
    setSent(false)
    await api.POST('/auth/resend-verification', { body: values })
    setSent(true)
  })

  return (
    <>
      {sent && (
        <Notice variant="success">
          If this address has an account waiting for verification, a new link is on its way.
        </Notice>
      )}
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        <Field label="Email" name="email" type="email" autoComplete="email" error={form.errors.email} />
        <Button type="submit" variant="secondary" pending={form.pending}>
          Send a new link
        </Button>
      </form>
    </>
  )
}
