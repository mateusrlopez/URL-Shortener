import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { api } from '../../api/client'
import { ApiError } from '../../api/errors'
import { errorMessage } from '../../api/messages'
import { Button, Loading, Notice } from '../../ui'
import { AccountCard } from './AccountCard'
import { ResendForm } from './ResendForm'
import { accountVerified, useSession } from './session'
import { TextLink } from './TextLink'
import { useEmailToken } from './useEmailToken'

const title = 'Verify your email'

export function VerifyEmailPage() {
  const token = useEmailToken()

  if (!token) {
    return (
      <NewLink>
        <Notice>Open the link in the email again, or ask for a new one.</Notice>
      </NewLink>
    )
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
  const [retrying, setRetrying] = useState(false)
  const [result, setResult] = useState<Result>()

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
        setRetrying(false)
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

  function retry() {
    if (!retrying) {
      request.current = null
      setRetrying(true)
      setAttempt((count) => count + 1)
    }
  }

  if (!result) {
    return (
      <AccountCard title={title}>
        <Loading label="Verifying your email…" />
      </AccountCard>
    )
  }
  // After a retry the button is gone, and the focus with it.
  const retried = attempt > 0
  if (result.error === undefined) {
    return <Verified focusTitle={retried} />
  }
  const { error } = result
  if (error instanceof ApiError && (error.code === 'invalid_token' || error.code === 'invalid_request')) {
    return (
      <NewLink focusTitle={retried}>
        <Notice variant="error">
          {errorMessage(error)} If your email is not verified yet, ask for a new link.
        </Notice>
      </NewLink>
    )
  }
  // The link was not used up: the same one can be sent again.
  return (
    <AccountCard title={title}>
      {/* Leaves while retrying, so that the same failure is announced again. */}
      {!retrying && <Notice variant="error">{errorMessage(error)}</Notice>}
      <Button pending={retrying} onClick={retry}>
        Try again
      </Button>
    </AccountCard>
  )
}

function Verified({ focusTitle }: { focusTitle: boolean }) {
  const session = useSession().data

  return (
    <AccountCard title={title} focusTitle={focusTitle}>
      <Notice variant="success">Your email is verified.</Notice>
      {session?.account ? (
        <TextLink to="/account">Go to your account</TextLink>
      ) : (
        <TextLink to="/login">Log in</TextLink>
      )}
    </AccountCard>
  )
}

function NewLink({ children, focusTitle }: { children: React.ReactNode; focusTitle?: boolean }) {
  return (
    <AccountCard title={title} focusTitle={focusTitle}>
      {children}
      <ResendForm />
      <TextLink to="/login">Go to the login</TextLink>
    </AccountCard>
  )
}
