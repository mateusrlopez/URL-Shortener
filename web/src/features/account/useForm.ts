import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError } from '../../api/errors'
import { errorMessage, fieldErrorMessage } from '../../api/messages'
import type { Rule } from './fields'
import { useAction } from './useAction'

type Errors<Name extends string> = Partial<Record<Name, string>>

// A form whose fields are named as the properties of the request body. It keeps
// what was typed, shows each error next to its field, and sends once at a time.
export function useForm<Name extends string>(
  rules: Record<Name, Rule>,
  submit: (values: Record<Name, string>) => Promise<void>,
) {
  const form = useRef<HTMLFormElement>(null)
  const [errors, setErrors] = useState<Errors<Name>>({})
  const action = useAction()
  const names = Object.keys(rules) as Name[]

  // Takes the person to the first field to fix, which also reads its error.
  useEffect(() => {
    form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
  }, [errors])

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (action.pending) {
      return
    }
    const data = new FormData(event.currentTarget)
    const values = Object.fromEntries(names.map((name) => [name, String(data.get(name) ?? '')])) as Record<Name, string>
    const found: Errors<Name> = {}
    for (const name of names) {
      const code = rules[name].check(values[name])
      if (code) {
        found[name] = rules[name].messages[code] ?? fieldErrorMessage(code)
      }
    }
    setErrors(found)
    if (Object.keys(found).length === 0) {
      void action.run(async () => {
        try {
          await submit(values)
        } catch (error) {
          const answered = fieldsOf(error)
          if (Object.keys(answered).length > 0) {
            setErrors(answered)
          }
          throw error
        }
      })
    }
  }

  // What the server says about the fields of this form.
  function fieldsOf(error: unknown): Errors<Name> {
    const found: Errors<Name> = {}
    if (!(error instanceof ApiError)) {
      return found
    }
    for (const { field, code } of error.fieldErrors) {
      const name = names.find((candidate) => candidate === field)
      if (name) {
        found[name] = rules[name].messages[code] ?? fieldErrorMessage(code)
      }
    }
    const current = names.find((name) => name === 'currentPassword')
    if (error.code === 'current_password_incorrect' && current) {
      found[current] = errorMessage(error)
    }
    return found
  }

  const fieldsSayIt = Object.keys(fieldsOf(action.error)).length > 0

  return {
    props: { ref: form, onSubmit, noValidate: true },
    errors,
    pending: action.pending,
    error: action.error,
    // For the failures that no field shows.
    failure: action.error && !fieldsSayIt ? errorMessage(action.error) : undefined,
  }
}
