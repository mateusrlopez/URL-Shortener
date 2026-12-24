import { useEffect, useRef, useState, type MouseEvent } from 'react'
import { Button } from './Button'
import { Field, type FieldProps } from './Field'

export type PasswordFieldProps = Omit<FieldProps, 'type' | 'action' | 'ref'>

// A Field with a button that shows or hides what was typed, hidden at first.
export function PasswordField({ label, ...props }: PasswordFieldProps) {
  const input = useRef<HTMLInputElement>(null)
  const [shown, setShown] = useState(false)
  // Nothing is announced until the button is used.
  const [announced, setAnnounced] = useState(false)
  const name = label.toLowerCase()

  // Hidden again when the form is sent, so that the browser does not keep it as
  // ordinary text.
  useEffect(() => {
    const form = input.current?.form
    const hide = () => setShown(false)
    form?.addEventListener('submit', hide)
    return () => form?.removeEventListener('submit', hide)
  }, [])

  // A click would take the focus, and the cursor with it, away from the field.
  function keepFocus(event: MouseEvent) {
    event.preventDefault()
  }

  return (
    <Field
      {...props}
      ref={input}
      label={label}
      type={shown ? 'text' : 'password'}
      // Shown, it is ordinary text to the browser: nothing may check or change it.
      spellCheck={false}
      autoCapitalize="none"
      autoCorrect="off"
      action={
        <>
          <Button
            variant="secondary"
            className="shrink-0"
            aria-label={`${shown ? 'Hide' : 'Show'} ${name}`}
            onMouseDown={keepFocus}
            onClick={() => {
              setShown(!shown)
              setAnnounced(true)
            }}
          >
            {shown ? 'Hide' : 'Show'}
          </Button>
          <span role="status" className="sr-only">
            {announced && `The ${name} is ${shown ? 'shown' : 'hidden'}.`}
          </span>
        </>
      }
    />
  )
}
