import { useState } from 'react'
import { api } from '../api/client'
import { errorMessage } from '../api/messages'
import { useAction } from '../hooks/useAction'
import { Button, Notice } from './ui'

// For an account that is not verified yet. It goes in a card, below what says so.
export function ResendVerification({ email }: { email: string }) {
  const resend = useAction()
  const [sent, setSent] = useState(false)

  return (
    <>
      <p className="text-muted">Open the verification email we sent you. It is valid for 24 hours after it was sent.</p>
      {sent && <Notice variant="success">Verification email sent again.</Notice>}
      {resend.error !== null && <Notice variant="error">{errorMessage(resend.error)}</Notice>}
      <Button
        variant="secondary"
        className="sm:self-start"
        pending={resend.pending}
        onClick={() =>
          void resend.run(async () => {
            setSent(false)
            await api.POST('/auth/resend-verification', { body: { email } })
            setSent(true)
          })
        }
      >
        Resend email
      </Button>
    </>
  )
}
