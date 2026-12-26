import { useEffect, useRef } from 'react'
import { Button, Card, Field, Notice, TextButton } from '../../../components/ui'
import { cx } from '../../../utils/cx'
import type { CreateForm as State } from '../hooks/useCreateForm'
import { addressParts, trimDestination } from '../utils/destination'
import { localInstant, zoneName } from '../utils/expiration'
import { longDate } from '../../../utils/dates'

const marked = 'font-semibold text-text'

export function CreateForm({ state }: { state: State }) {
  const { form, values, change, open, showOptions } = state
  const opened = useRef(false)

  // The button that opened them is gone: the focus goes to what it showed.
  useEffect(() => {
    if (opened.current && open) {
      opened.current = false
      form.props.ref.current?.querySelector<HTMLElement>('[name="alias"]')?.focus()
    }
  }, [open, form.props.ref])

  const submit = (
    <Button type="submit" className={open ? 'sm:self-start' : 'sm:mt-6'} pending={form.pending}>
      Create link
    </Button>
  )

  return (
    <Card className="flex flex-col gap-4">
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        {/* Closed, the field and the button share a row from sm up. */}
        <div className={cx('flex flex-col gap-4', !open && 'sm:flex-row sm:items-start sm:gap-3')}>
          <Field
            className={cx(!open && 'sm:flex-1')}
            label="Destination"
            name="destination"
            // Not type="url", which would change what was typed and refuse what
            // the server accepts.
            inputMode="url"
            autoComplete="off"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            // What was sent stays readable, and is not typed over, until the
            // answer empties the form.
            readOnly={form.pending}
            value={values.destination}
            onChange={(event) => change('destination', event.target.value)}
            hint={<DestinationHint value={values.destination} />}
            error={form.errors.destination}
          />
          {!open && submit}
        </div>
        {open ? (
          <>
            <div className="grid grid-cols-1 items-start gap-4 sm:grid-cols-2">
              <Field
                label="Alias"
                name="alias"
                autoComplete="off"
                autoCapitalize="none"
                autoCorrect="off"
                spellCheck={false}
                readOnly={form.pending}
                value={values.alias}
                onChange={(event) => change('alias', event.target.value)}
                hint={<AliasHint value={values.alias} />}
                error={form.errors.alias}
              />
              <Field
                label="Expiration"
                name="expiresAt"
                type="datetime-local"
                readOnly={form.pending}
                value={values.expiresAt}
                onChange={(event) => change('expiresAt', event.target.value)}
                hint={<ExpirationHint value={values.expiresAt} />}
                error={form.errors.expiresAt}
              />
            </div>
            {submit}
          </>
        ) : (
          <TextButton
            // The margins take back part of the gap, which the area to touch
            // already gives.
            className="-my-2 self-start"
            aria-expanded={false}
            onClick={() => {
              opened.current = true
              showOptions()
            }}
          >
            Add alias or expiration
          </TextButton>
        )}
      </form>
    </Card>
  )
}

// The whole destination, as text and never as a link, with its domain in bold.
function DestinationHint({ value }: { value: string }) {
  const parts = addressParts(trimDestination(value))
  if (!parts) {
    return 'Check it well: the destination cannot be changed later.'
  }
  return (
    <>
      Goes to{' '}
      <span className="text-text">
        <Isolated text={parts.before} />
        <b className="font-semibold">
          <Isolated text={parts.domain} />
        </b>
        <Isolated text={parts.after} />
      </span>
      . It cannot be changed later.
    </>
  )
}

// Letters written from right to left must not move what is around them, the
// domain above all. Only text outside ASCII can have them, and isolating the
// rest would only add places to break the line. Each part is left to right: one
// that starts with such a letter would otherwise turn around against the domain.
function Isolated({ text }: { text: string }) {
  // eslint-disable-next-line no-control-regex
  return /[^\x00-\x7f]/.test(text) ? <bdi dir="ltr">{text}</bdi> : text
}

function AliasHint({ value }: { value: string }) {
  if (!value) {
    return 'Optional. 3 to 32 letters, digits or hyphens. It cannot be changed later.'
  }
  return (
    <>
      Your address will end in <b className={marked}>/a/{value.toLowerCase()}</b>. It cannot be changed later.
    </>
  )
}

function ExpirationHint({ value }: { value: string }) {
  const instant = localInstant(value)
  if (!instant) {
    return `Optional, in your local time (${zoneName(new Date())}). Without it, the link never expires.`
  }
  return (
    <>
      In your local time ({zoneName(instant)}). That is <b className={marked}>{longDate(instant.toISOString())}</b>.
    </>
  )
}
