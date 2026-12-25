import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../../../api/client'
import { ApiError } from '../../../api/errors'
import { errorMessage } from '../../../api/messages'
import { useForm } from '../../../hooks/useForm'
import { useSession } from '../../account'
import { trimDestination } from '../utils/destination'
import { localInstant } from '../utils/expiration'
import { alias, destination, expiresAt } from '../utils/fields'
import { addCreated, readListAgain, type Link } from './useLinks'

const empty = { destination: '', alias: '', expiresAt: '' }

const unconfirmed = 'Could not confirm that the link was created. Check your links before trying again.'

// No answer, a page of a proxy or a time limit: the link may have been created.
const isUnknown = (error: unknown) =>
  error instanceof ApiError && (error.kind !== 'problem' || error.code === 'query_timeout')

// The creation form. It lives above the screen that shows it, so that what was
// typed stays when the account stops being verified and becomes again.
export function useCreateForm(owner: string) {
  const client = useQueryClient()
  const session = useSession()
  const [values, setValues] = useState(empty)
  // With the alias and the expiration.
  const [open, setOpen] = useState(false)
  const [created, setCreated] = useState<Link>()

  const form = useForm(
    { destination, alias, expiresAt },
    async (sent) => {
      setCreated(undefined)
      let link: Link
      try {
        const { data } = await api.POST('/links', {
          body: {
            destination: trimDestination(sent.destination),
            alias: sent.alias || undefined,
            // What the browser cannot read is left to the server to refuse.
            expiresAt: sent.expiresAt ? (localInstant(sent.expiresAt)?.toISOString() ?? sent.expiresAt) : undefined,
          },
        })
        link = data!
      } catch (error) {
        if (error instanceof ApiError && error.code === 'email_not_verified') {
          void session.refetch()
        }
        // The link may exist, after a failure of the server too: the list will
        // tell. It is never sent again by itself.
        if (isUnknown(error) || (error instanceof ApiError && error.code === 'internal_error')) {
          readListAgain(client, owner)
        }
        throw error
      }
      setValues(empty)
      setOpen(false)
      setCreated(link)
      await addCreated(client, owner, link)
    },
    (error) =>
      error instanceof ApiError && error.code === 'alias_unavailable' ? { alias: errorMessage(error) } : {},
  )

  return {
    form: isUnknown(form.error) ? { ...form, failure: unconfirmed } : form,
    values,
    change: (name: keyof typeof empty, value: string) => setValues((current) => ({ ...current, [name]: value })),
    open,
    showOptions: () => setOpen(true),
    created,
  }
}

export type CreateForm = ReturnType<typeof useCreateForm>
