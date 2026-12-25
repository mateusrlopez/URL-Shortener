import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError, type FieldErrorCode } from '../api/errors'
import { errorMessage, fieldErrorMessage } from '../api/messages'
import type { Rule } from '../utils/rule'
import { useAction } from './useAction'

type Errors<Name extends string> = Partial<Record<Name, string>>

// A form whose fields are named as the properties of the request body. It keeps
// what was typed, shows each error next to its field, and sends once at a time.
export function useForm<Name extends string>(
  rules: Record<Name, Rule>,
  submit: (values: Record<Name, string>) => Promise<void>,
  // For an answer of the server that is about a field without naming it.
  fieldOfError?: (error: unknown) => Errors<Name>,
) {
  const form = useRef<HTMLFormElement>(null)
  const [errors, setErrors] = useState<Errors<Name>>({})
  const action = useAction()
  const names = Object.keys(rules) as Name[]
  // Set with the errors of a submission, not when a correction clears one.
  const focusInvalid = useRef(false)

  // Takes the person to the first field to fix, which also reads its error.
  useEffect(() => {
    if (focusInvalid.current) {
      focusInvalid.current = false
      form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    }
  }, [errors])

  function showErrors(found: Errors<Name>) {
    focusInvalid.current = true
    setErrors(found)
  }

  function read(element: HTMLFormElement) {
    const data = new FormData(element)
    return Object.fromEntries(names.map((name) => [name, String(data.get(name) ?? '')])) as Record<Name, string>
  }

  // A difference between the two passwords goes away as soon as it is fixed.
  function onInput(event: FormEvent<HTMLFormElement>) {
    const values = read(event.currentTarget)
    for (const name of names) {
      const { repeats, messages, check } = rules[name]
      if (repeats && errors[name] === messages.mismatch && !check(values[name], values)) {
        setErrors((current) => ({ ...current, [name]: undefined }))
      }
    }
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (action.pending) {
      return
    }
    const values = read(event.currentTarget)
    const found: Errors<Name> = {}
    for (const name of names) {
      const { repeats, check } = rules[name]
      // An error of the first password comes before the difference. When both
      // are empty, each one says that it is missing.
      if (repeats && found[repeats as Name] && (values[name] || values[repeats as Name])) {
        continue
      }
      const input = event.currentTarget.elements.namedItem(name)
      const code = check(values[name], values, input instanceof HTMLInputElement && input.validity.badInput)
      if (code) {
        found[name] = rules[name].messages[code] ?? fieldErrorMessage(code as FieldErrorCode)
      }
    }
    showErrors(found)
    if (Object.keys(found).length === 0) {
      const sent = { ...values }
      for (const name of names) {
        if (rules[name].repeats) {
          delete sent[name]
        }
      }
      void action.run(async () => {
        try {
          await submit(sent)
        } catch (error) {
          const answered = fieldsOf(error)
          if (Object.keys(answered).length > 0) {
            showErrors(answered)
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
    return { ...found, ...fieldOfError?.(error) }
  }

  const fieldsSayIt = Object.keys(fieldsOf(action.error)).length > 0

  return {
    props: { ref: form, onSubmit, onInput, noValidate: true },
    errors,
    pending: action.pending,
    error: action.error,
    // For the failures that no field shows.
    failure: action.error && !fieldsSayIt ? errorMessage(action.error) : undefined,
  }
}
