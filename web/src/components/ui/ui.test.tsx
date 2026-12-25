import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type FormEvent } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  Button,
  Card,
  CopyButton,
  Dialog,
  EmptyState,
  ErrorState,
  Field,
  IconButton,
  Loading,
  Notice,
  PasswordField,
  Status,
  Toast,
} from '.'

const button = (name: string) => screen.getByRole('button', { name })

afterEach(() => vi.useRealTimers())

describe('AC-WEB-06 (partial): Button', () => {
  it('works with Enter and with Space', async () => {
    const onClick = vi.fn()
    render(<Button onClick={onClick}>Create link</Button>)

    await userEvent.tab()
    await userEvent.keyboard('{Enter}')
    await userEvent.keyboard(' ')

    expect(onClick).toHaveBeenCalledTimes(2)
  })

  it('in progress keeps its name and the focus, and ignores a second click', async () => {
    const onClick = vi.fn()
    function Saving() {
      const [pending, setPending] = useState(false)
      return (
        <Button
          pending={pending}
          onClick={() => {
            onClick()
            setPending(true)
          }}
        >
          Save
        </Button>
      )
    }
    render(<Saving />)

    await userEvent.dblClick(button('Save'))
    await userEvent.keyboard('{Enter}')

    expect(onClick).toHaveBeenCalledTimes(1)
    expect(button('Save').getAttribute('aria-disabled')).toBe('true')
    expect(button('Save').getAttribute('aria-busy')).toBe('true')
    expect(document.activeElement).toBe(button('Save'))
  })

  it('in progress does not submit its form, by click or by Enter in a field', async () => {
    const onSubmit = vi.fn((event: FormEvent) => event.preventDefault())
    render(
      <form onSubmit={onSubmit}>
        <Field label="Destination" name="destination" />
        <Button type="submit" pending>
          Create link
        </Button>
      </form>,
    )

    await userEvent.click(button('Create link'))
    await userEvent.type(screen.getByRole('textbox', { name: 'Destination' }), 'a{Enter}')

    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('uses the danger color only in the danger variant', () => {
    render(
      <>
        <Button>Main</Button>
        <Button variant="secondary">Secondary</Button>
        <Button variant="danger">Deactivate</Button>
      </>,
    )

    expect(button('Main').className).not.toContain('danger')
    expect(button('Secondary').className).not.toContain('danger')
    expect(button('Deactivate').className).toContain('bg-danger')
  })
})

describe('AC-WEB-06 (partial): Field', () => {
  it('links the label and the hint to the input', () => {
    render(<Field label="Alias" name="alias" hint="Letters and digits." />)

    expect(screen.getByRole('textbox', { name: 'Alias', description: 'Letters and digits.' })).toBeDefined()
  })

  it('puts the error, with a warning icon, in the place of the hint', () => {
    const { container } = render(
      <Field label="Alias" name="alias" hint="Letters and digits." error="Choose another alias." />,
    )

    const input = screen.getByRole('textbox', { name: 'Alias', description: 'Choose another alias.' })
    expect(input.getAttribute('aria-invalid')).toBe('true')
    expect(screen.queryByText('Letters and digits.')).toBeNull()
    expect(container.querySelector('[data-icon="warning"]')).not.toBeNull()
  })

  it('has no description and is not invalid without them', () => {
    render(<Field label="Alias" name="alias" />)

    const input = screen.getByRole('textbox', { name: 'Alias' })
    expect(input.getAttribute('aria-describedby')).toBeNull()
    expect(input.getAttribute('aria-invalid')).toBeNull()
  })

  it.each([
    ['text', 'off'],
    ['email', 'username'],
    ['password', 'current-password'],
    ['datetime-local', 'off'],
  ] as const)('keeps the type %s and what password managers need', (type, autoComplete) => {
    const { container } = render(
      <Field label="Value" name="value" id="value" type={type} autoComplete={autoComplete} required />,
    )

    const input = container.querySelector('input')!
    expect([input.type, input.name, input.id, input.autocomplete, input.required]).toEqual([
      type,
      'value',
      'value',
      autoComplete,
      true,
    ])
    expect(input.labels?.[0].textContent).toBe('Value')
  })

  it('gives each field its own id, so that each label names its input', () => {
    render(
      <>
        <Field label="Destination" name="destination" />
        <Field label="Alias" name="alias" />
      </>,
    )

    const destination = screen.getByRole('textbox', { name: 'Destination' })
    const alias = screen.getByRole('textbox', { name: 'Alias' })
    expect(destination.id).not.toBe(alias.id)
  })

  it('is reached and filled by keyboard', async () => {
    render(<Field label="Email" name="email" type="email" />)

    await userEvent.tab()
    await userEvent.keyboard('ana@mail.example')

    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Email' }).value).toBe('ana@mail.example')
  })
})

describe('Card and Status', () => {
  it('groups what it receives', () => {
    render(
      <Card role="group" aria-label="Form">
        inside
      </Card>,
    )

    expect(screen.getByRole('group', { name: 'Form' }).textContent).toBe('inside')
  })

  it.each([
    ['active', 'Active'],
    ['expired', 'Expired'],
    ['deactivated', 'Deactivated'],
  ] as const)('shows the status %s with its own shape and its name', (status, name) => {
    const { container } = render(<Status status={status} />)

    expect(screen.getByText(name)).toBeDefined()
    expect(container.querySelector(`[data-shape="${status}"]`)?.getAttribute('aria-hidden')).toBe('true')
  })

  it('gives no two statuses the same shape, whatever their color', () => {
    const { container } = render(
      <>
        <Status status="active" />
        <Status status="expired" />
        <Status status="deactivated" />
      </>,
    )

    // Without the color names, which leaves a fill, a border or the size.
    const shapes = [...container.querySelectorAll('[data-shape]')].map((shape) =>
      shape.className.replace(/-(accent-strong|muted)\b/g, ''),
    )
    expect(new Set(shapes).size).toBe(3)
  })
})

describe('AC-WEB-06 (partial): Notice', () => {
  it('announces an error as soon as it appears', () => {
    render(<Notice variant="error">The link was not created.</Notice>)

    expect(screen.getByRole('alert').textContent).toBe('The link was not created.')
  })

  it.each(['info', 'success'] as const)('announces %s by filling a status that is already there', (variant) => {
    vi.useFakeTimers()
    render(
      <Notice variant={variant} action={<Button>Resend email</Button>}>
        Verify your email.
      </Notice>,
    )

    expect(screen.getByRole('status').textContent).toBe('')

    act(() => void vi.runAllTimers())

    expect(screen.getByRole('status').textContent).toBe('Verify your email.')
    expect(button('Resend email')).toBeDefined()
  })
})

describe('AC-WEB-06 (partial): Dialog', () => {
  // jsdom has the element, but not what showModal and close do. What a real
  // browser adds (focus trap, top layer) is checked in one.
  beforeEach(() => {
    HTMLDialogElement.prototype.showModal = function () {
      this.open = true
    }
    HTMLDialogElement.prototype.close = function () {
      this.open = false
      this.dispatchEvent(new Event('close'))
    }
  })

  const onConfirm = vi.fn()
  afterEach(() => onConfirm.mockReset())

  function Deactivate({ pending = false }: { pending?: boolean }) {
    const [open, setOpen] = useState(false)
    return (
      <>
        <Button onClick={() => setOpen(true)}>Deactivate</Button>
        <Dialog
          open={open}
          title="Deactivate this link?"
          confirmLabel="Deactivate link"
          cancelLabel="Keep link"
          pending={pending}
          onConfirm={onConfirm}
          onCancel={() => setOpen(false)}
        >
          This is permanent.
        </Dialog>
      </>
    )
  }

  const dialog = () => screen.queryByRole('dialog', { name: 'Deactivate this link?' })

  async function open() {
    await userEvent.tab()
    await userEvent.keyboard('{Enter}')
  }

  it('opens with the focus on the safe option', async () => {
    render(<Deactivate />)

    await open()

    expect(dialog()).not.toBeNull()
    expect(document.activeElement).toBe(button('Keep link'))
    expect(onConfirm).not.toHaveBeenCalled()
  })

  it.each([
    ['Esc', '{Escape}'],
    ['the safe option', '{Enter}'],
  ])('cancels with %s and returns the focus', async (_, key) => {
    render(<Deactivate />)
    await open()

    await userEvent.keyboard(key)

    expect(dialog()).toBeNull()
    expect(document.activeElement).toBe(button('Deactivate'))
    expect(onConfirm).not.toHaveBeenCalled()
  })

  it('confirms only by its own button', async () => {
    render(<Deactivate />)
    await open()

    await userEvent.tab()
    await userEvent.keyboard('{Enter}')

    expect(onConfirm).toHaveBeenCalledTimes(1)
  })

  it('cancels when the browser asks to close it without a key', async () => {
    render(<Deactivate />)
    await open()

    fireEvent(dialog()!, new Event('cancel', { cancelable: true }))

    expect(dialog()).toBeNull()
  })

  it('stays open while the action runs, whatever asks to close it', async () => {
    const { rerender } = render(<Deactivate />)
    await open()
    rerender(<Deactivate pending />)

    await userEvent.keyboard('{Escape}')
    fireEvent(dialog()!, new Event('cancel', { cancelable: true }))
    // A browser that closes it anyway.
    act(() => document.querySelector('dialog')!.close())
    await userEvent.click(button('Deactivate link'))

    expect(dialog()).not.toBeNull()
    expect(button('Keep link').hasAttribute('disabled')).toBe(true)
    expect(onConfirm).not.toHaveBeenCalled()
  })
})

describe('AC-WEB-06 (partial): CopyButton', () => {
  const address = 'http://s.localhost/a/winter-menu'

  // After userEvent.setup, which brings a clipboard of its own.
  function setup(clipboard: unknown) {
    const user = userEvent.setup()
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: clipboard })
    render(<CopyButton value={address} label="Copy address" />)
    return user
  }

  it('copies by keyboard and confirms on itself and to screen readers', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    const user = setup({ writeText })

    await user.tab()
    await user.keyboard('{Enter}')

    expect(writeText).toHaveBeenCalledWith(address)
    expect(button('Copied')).toBeDefined()
    expect(screen.getByRole('status').textContent).toBe('Copied to the clipboard.')
  })

  it('goes back to its label after a moment', async () => {
    vi.useFakeTimers()
    setup({ writeText: vi.fn().mockResolvedValue(undefined) })

    await act(async () => void fireEvent.click(button('Copy address')))
    act(() => void vi.advanceTimersByTime(2000))

    expect(button('Copy address')).toBeDefined()
    expect(screen.getByRole('status').textContent).toBe('')
  })

  it('says "Copied" for the whole time again after a second click', async () => {
    vi.useFakeTimers()
    setup({ writeText: vi.fn().mockResolvedValue(undefined) })

    await act(async () => void fireEvent.click(button('Copy address')))
    act(() => void vi.advanceTimersByTime(1500))
    await act(async () => void fireEvent.click(button('Copied')))
    act(() => void vi.advanceTimersByTime(1500))

    expect(button('Copied')).toBeDefined()
    act(() => void vi.advanceTimersByTime(500))
    expect(button('Copy address')).toBeDefined()
  })

  it('leaves no timer behind when it goes away', async () => {
    vi.useFakeTimers()
    const clipboard = { writeText: vi.fn().mockResolvedValue(undefined) }
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: clipboard })
    const { unmount } = render(<CopyButton value={address} />)

    await act(async () => void fireEvent.click(button('Copy')))
    unmount()

    expect(vi.getTimerCount()).toBe(0)
  })

  it.each([
    ['copying fails', { writeText: vi.fn().mockRejectedValue(new Error('denied')) }],
    ['there is no clipboard', undefined],
  ])('says so when %s', async (_, clipboard) => {
    const user = setup(clipboard)

    await user.click(button('Copy address'))

    expect(button('Not copied')).toBeDefined()
    expect(screen.getByRole('status').textContent).toBe('Copying failed. Select the address and copy it by hand.')
  })
})

describe('AC-WEB-06 (partial): the states of what shows data', () => {
  it('announces that it is loading by filling a status that is already there', () => {
    vi.useFakeTimers()
    render(<Loading label="Loading links…" />)

    expect(screen.getByRole('status').textContent).toBe('')

    act(() => void vi.runAllTimers())

    expect(screen.getByRole('status').textContent).toBe('Loading links…')
  })

  it('says what to do next when empty', () => {
    render(<EmptyState title="No links yet">Create one above.</EmptyState>)

    expect(screen.getByText('Create one above.')).toBeDefined()
  })

  it('offers a retry by keyboard, and only one while it runs', async () => {
    const onRetry = vi.fn()
    const { rerender } = render(<ErrorState message="The server could not be reached." onRetry={onRetry} />)

    expect(screen.getByRole('alert').textContent).toBe('The server could not be reached.')
    await userEvent.tab()
    await userEvent.keyboard('{Enter}')
    rerender(<ErrorState message="The server could not be reached." onRetry={onRetry} pending />)
    await userEvent.keyboard('{Enter}')

    expect(onRetry).toHaveBeenCalledTimes(1)
  })
})

describe('AC-WEB-06 (partial): icon buttons, notices and the toast', () => {
  const tooltip = (name: string) => button(name).parentElement!.querySelector('[data-tooltip]')!

  it('names the button by its label, with the short name in a tooltip', async () => {
    const onClick = vi.fn()
    render(<IconButton icon="show" label="Show new password" tooltip="Show" onClick={onClick} />)

    await userEvent.tab()
    await userEvent.keyboard('{Enter}')

    expect(onClick).toHaveBeenCalledTimes(1)
    expect(button('Show new password').querySelector('svg')?.getAttribute('aria-hidden')).toBe('true')
    expect(tooltip('Show new password').textContent).toBe('Show')
    expect(tooltip('Show new password').getAttribute('aria-hidden')).toBe('true')
    // jsdom has no layout: the classes that show it, on hover and keyboard focus.
    expect(tooltip('Show new password').className).toContain('group-hover:block')
    expect(tooltip('Show new password').className).toContain('group-has-[:focus-visible]:block')
  })

  it('puts the tooltip away with Esc, until the focus leaves', async () => {
    render(<IconButton icon="close" label="Close" />)
    await userEvent.tab()

    await userEvent.keyboard('{Escape}')
    expect(tooltip('Close').className).not.toContain('group-hover:block')
    await userEvent.tab()

    expect(tooltip('Close').className).toContain('group-hover:block')
  })

  it.each([
    ['info', 'info'],
    ['success', 'check'],
    ['error', 'warning'],
  ] as const)('gives a %s notice its own fill and icon, and no border', (variant, icon) => {
    const { container } = render(<Notice variant={variant}>A message</Notice>)

    expect(container.querySelector(`[data-icon="${icon}"]`)).not.toBeNull()
    expect(container.firstElementChild?.className).toContain(`bg-notice-${variant}`)
    expect(container.firstElementChild?.className).not.toContain('border')
  })

  it('announces the toast as an alert, with a button to close it', async () => {
    const onClose = vi.fn()
    render(<Toast onClose={onClose}>It failed.</Toast>)

    expect(screen.getByRole('alert').textContent).toBe('It failed.')
    await userEvent.click(button('Close'))

    expect(onClose).toHaveBeenCalledTimes(1)
  })
})

describe('AC-WEB-01: the password field', () => {
  it('shows and hides what was typed, keeping the text, the focus and the cursor', async () => {
    const onSubmit = vi.fn((event: FormEvent) => event.preventDefault())
    render(
      <form onSubmit={onSubmit}>
        <PasswordField label="New password" name="password" autoComplete="new-password" />
      </form>,
    )
    const input = screen.getByLabelText<HTMLInputElement>('New password')
    await userEvent.type(input, 'typed')
    input.setSelectionRange(1, 3)

    await userEvent.click(button('Show new password'))

    expect([input.type, input.value, input.autocomplete]).toEqual(['text', 'typed', 'new-password'])
    expect([input.selectionStart, input.selectionEnd]).toEqual([1, 3])
    expect(document.activeElement).toBe(input)
    expect(screen.getByRole('status').textContent).toBe('The new password is shown.')
    await userEvent.click(button('Hide new password'))
    expect(input.type).toBe('password')
    expect(screen.getByRole('status').textContent).toBe('The new password is hidden.')
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('is hidden again when the form is sent', async () => {
    render(
      <form onSubmit={(event) => event.preventDefault()}>
        <PasswordField label="Password" name="password" />
        <Button type="submit">Send</Button>
      </form>,
    )
    await userEvent.click(button('Show password'))

    await userEvent.click(button('Send'))

    expect(screen.getByLabelText<HTMLInputElement>('Password').type).toBe('password')
  })
})

describe('AC-WEB-06 (partial): Esc and the tooltip', () => {
  const tooltip = () => document.querySelector('[data-tooltip]')!
  const dismissed = () => !tooltip().className.includes('group-hover:block')

  it('puts away a tooltip opened by hover, with the focus somewhere else', async () => {
    const elsewhere = vi.fn()
    render(
      <div onKeyDown={elsewhere}>
        <Field label="Email" name="email" />
        <IconButton icon="log-out" label="Log out" />
      </div>,
    )
    await userEvent.click(screen.getByRole('textbox', { name: 'Email' }))
    await userEvent.hover(button('Log out'))

    await userEvent.keyboard('{Escape}')

    expect(dismissed()).toBe(true)
    // Not in a dialog: the key is still for whoever else wants it.
    expect(elsewhere).toHaveBeenCalledTimes(1)
    await userEvent.unhover(button('Log out'))
    expect(dismissed()).toBe(false)
  })

  it('in a dialog, closes the dialog only with the next Esc', async () => {
    const onCancel = vi.fn()
    render(
      <Dialog open title="Deactivate" confirmLabel="Deactivate" onConfirm={() => {}} onCancel={onCancel}>
        <IconButton icon="close" label="Close details" />
      </Dialog>,
    )
    await userEvent.hover(button('Close details'))

    await userEvent.keyboard('{Escape}')

    expect(dismissed()).toBe(true)
    expect(onCancel).not.toHaveBeenCalled()
    await userEvent.keyboard('{Escape}')
    expect(onCancel).toHaveBeenCalledTimes(1)
  })

  it('leaves the dialog alone when no tooltip shows', async () => {
    const onCancel = vi.fn()
    render(
      <Dialog open title="Deactivate" confirmLabel="Deactivate" onConfirm={() => {}} onCancel={onCancel}>
        <IconButton icon="close" label="Close details" />
      </Dialog>,
    )
    await userEvent.hover(button('Close details'))
    await userEvent.unhover(button('Close details'))

    await userEvent.keyboard('{Escape}')

    expect(onCancel).toHaveBeenCalledTimes(1)
  })
})

describe('AC-WEB-01: the tooltip of show and hide', () => {
  it('opens above its button, and that of other icon buttons below', () => {
    render(
      <>
        <PasswordField label="Password" name="password" hint="12 to 128 characters." />
        <IconButton icon="log-out" label="Log out" />
      </>,
    )
    const around = (name: string) => button(name).parentElement!.querySelector('[data-tooltip]')!.className

    expect(around('Show password')).toContain('bottom-full')
    expect(around('Log out')).toContain('top-full')
  })
})
