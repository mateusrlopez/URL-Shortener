import { useEffect, useLayoutEffect, useRef, useState, type MouseEvent } from 'react'
import { Field, type FieldProps } from './Field'
import { IconButton } from './IconButton'

export type PasswordFieldProps = Omit<FieldProps, 'type' | 'action' | 'ref'>

// A Field with a button that shows or hides what was typed, hidden at first.
export function PasswordField({ label, ...props }: PasswordFieldProps) {
  const input = useRef<HTMLInputElement>(null)
  const [shown, setShown] = useState(false)
  // Nothing is announced until the button is used.
  const [announced, setAnnounced] = useState(false)
  const selection = useRef<[number | null, number | null]>(null)
  const name = label.toLowerCase()

  // Hidden again when the form is sent, so that the browser does not keep it as
  // ordinary text.
  useEffect(() => {
    const form = input.current?.form
    const hide = () => setShown(false)
    form?.addEventListener('submit', hide)
    return () => form?.removeEventListener('submit', hide)
  }, [])

  // A browser may move the cursor when the type of a field changes.
  useLayoutEffect(() => {
    if (selection.current) {
      input.current?.setSelectionRange(...selection.current)
      selection.current = null
    }
  }, [shown])

  // A click would take the focus, and the cursor with it, away from the field.
  function keepFocus(event: MouseEvent) {
    event.preventDefault()
  }

  function toggle() {
    const element = input.current!
    selection.current = [element.selectionStart, element.selectionEnd]
    setShown(!shown)
    setAnnounced(true)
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
          <IconButton
            icon={shown ? 'hide' : 'show'}
            label={`${shown ? 'Hide' : 'Show'} ${name}`}
            tooltip={shown ? 'Hide' : 'Show'}
            tooltipPlacement="above"
            onMouseDown={keepFocus}
            onClick={toggle}
          />
          <span role="status" className="sr-only">
            {announced && `The ${name} is ${shown ? 'shown' : 'hidden'}.`}
          </span>
        </>
      }
    />
  )
}
