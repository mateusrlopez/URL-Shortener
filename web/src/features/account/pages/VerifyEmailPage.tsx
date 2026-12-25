import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { api } from '../../../api/client'
import { ApiError } from '../../../api/errors'
import { errorMessage } from '../../../api/messages'
import { Button, buttonClass, Field, Loading, Notice } from '../../../components/ui'
import { FooterLink, SoloCard } from '../components/SoloCard'
import { useEmailToken } from '../hooks/useEmailToken'
import { useForm } from '../hooks/useForm'
import { useSession } from '../hooks/useSession'
import { email } from '../utils/fields'
import { accountVerified } from '../utils/session'
import { resentWithoutSession } from '../utils/words'

const title = 'Verify your email'

export function VerifyEmailPage() {
  const token = useEmailToken()

  if (!token) {
    return <NewEmail notice={<Notice>Open the verification email again, or ask for a new one.</Notice>} />
  }
  return <Verification key={token} token={token} />
}

interface Result {
  // Absent when it worked.
  error?: unknown
}

function Verification({ token }: { token: string }) {
  const client = useQueryClient()
  const request = useRef<Promise<unknown>>(null)
  const [attempt, setAttempt] = useState(0)
  const [result, setResult] = useState<Result>()
  const retryButton = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    let listening = true
    // Kept across the second run of the effect in strict mode, so that the
    // token, which works once, is sent once.
    request.current ??= api
      .POST('/auth/verify-email', { body: { token } })
      .then(() => accountVerified(client))
    function settle(next: Result) {
      if (listening) {
        setResult(next)
      }
    }
    request.current.then(
      () => settle({}),
      (error: unknown) => settle({ error }),
    )
    return () => {
      listening = false
    }
  }, [token, attempt, client])

  // After a retry that failed again, the focus goes back to where it was.
  useEffect(() => {
    if (attempt > 0 && result) {
      retryButton.current?.focus()
    }
  }, [attempt, result])

  function retry() {
    request.current = null
    setResult(undefined)
    setAttempt((count) => count + 1)
  }

  // After a retry the button is gone, and the focus with it.
  const retried = attempt > 0
  if (!result) {
    return (
      <SoloCard title={title} focusTitle={retried}>
        <Loading label="Verifying your email…" />
      </SoloCard>
    )
  }
  if (result.error === undefined) {
    return <Verified focusTitle={retried} />
  }
  const { error } = result
  if (error instanceof ApiError && (error.code === 'invalid_token' || error.code === 'invalid_request')) {
    return (
      <NewEmail
        focusTitle={retried}
        notice={<UsedEmail />}
        lead="If your email is not verified yet, send a new one."
        linksOut
      />
    )
  }
  // The token was not used up: the same one can be sent again.
  return (
    <SoloCard title={title}>
      {/* New after each attempt, so that the same failure is announced again. */}
      <Notice variant="error">{errorMessage(error)}</Notice>
      <Button ref={retryButton} onClick={retry}>
        Try again
      </Button>
    </SoloCard>
  )
}

function Verified({ focusTitle }: { focusTitle: boolean }) {
  const loggedIn = !!useSession().data?.account

  return (
    <SoloCard title={title} focusTitle={focusTitle}>
      <Notice variant="success">Your email is verified.</Notice>
      <Link to={loggedIn ? '/account' : '/login'} className={buttonClass()}>
        {loggedIn ? 'Go to your account' : 'Log in'}
      </Link>
    </SoloCard>
  )
}

// The server answers the same for an email that expired and one already used, so
// nothing here says that the account is verified.
function UsedEmail() {
  const loggedIn = !!useSession().data?.account

  return (
    <Notice>
      <p className="flex flex-wrap items-center gap-x-1">
        Already verified?{' '}
        <Link to={loggedIn ? '/account' : '/login'} className="inline-flex min-h-10 items-center">
          {loggedIn ? 'Go to your account' : 'Log in'}
        </Link>
      </p>
      <p>This verification email has expired or was already used.</p>
    </Notice>
  )
}

// Asks for another verification email. What it says takes the place of the
// notice that brought the person here, so that two never pile up.
function NewEmail({
  notice,
  lead,
  focusTitle,
  linksOut = false,
}: {
  notice: ReactNode
  lead?: string
  focusTitle?: boolean
  // The notice has its own way out, so the footer is not needed while it shows.
  linksOut?: boolean
}) {
  const [sent, setSent] = useState(false)
  const form = useForm({ email }, async (values) => {
    setSent(false)
    await api.POST('/auth/resend-verification', { body: values })
    setSent(true)
  })
  const replaced = sent || !!form.failure

  return (
    <SoloCard
      title={title}
      focusTitle={focusTitle}
      footer={(!linksOut || replaced) && <FooterLink to="/login">Back to log in</FooterLink>}
    >
      {sent ? (
        <Notice variant="success">{resentWithoutSession}</Notice>
      ) : form.failure ? (
        <Notice variant="error">{form.failure}</Notice>
      ) : (
        notice
      )}
      {!sent && lead && <p className="text-muted">{lead}</p>}
      <form {...form.props} className="flex flex-col gap-4">
        <Field label="Email" name="email" type="email" autoComplete="email" error={form.errors.email} />
        <Button type="submit" pending={form.pending}>
          Resend email
        </Button>
      </form>
    </SoloCard>
  )
}
