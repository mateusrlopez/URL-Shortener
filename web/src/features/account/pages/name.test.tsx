import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { button, empty, fakeApi, field, heading, held, invalid, offline, openApp, problem } from '../utils/testApp'
import { firstName, lastName } from '../utils/fields'
import { sessionKey } from '../utils/session'

const long = 'Wolfeschlegelsteinhausenbergerdorffvoralternwareng'

describe('AC-AUT-16: the rules of a name in the form, as in the server', () => {
  it.each([
    ['a', undefined],
    ['a'.repeat(50), undefined],
    ['李'.repeat(50), undefined],
    ['𠀀'.repeat(50), undefined],
    ['a'.repeat(51), 'too_long'],
    // Each combining accent is a code point of its own.
    ['e\u0301'.repeat(25), undefined],
    [`${'e\u0301'.repeat(25)}e`, 'too_long'],
    ['José', undefined],
    ['Jose\u0301', undefined],
    ['प्रिया', undefined],
    ["D'Ávila", undefined],
    ['D\u2019Ávila', undefined],
    ['Ana-Maria de Sá', undefined],
    [` ${'a'.repeat(50)} `, undefined],
    ['', 'required'],
    ['   ', 'required'],
    ['---', 'no_letter'],
    ["'\u2019", 'no_letter'],
    ['Ana M.', 'invalid_format'],
    ['Ana2', 'invalid_format'],
    ['123', 'invalid_format'],
    ['Ana 🙂', 'invalid_format'],
    ['Ana_Maria', 'invalid_format'],
    ['D\u2018Avila', 'invalid_format'],
    ['Ana\tMaria', 'invalid_format'],
    ['Ana\n', 'invalid_format'],
    ['Ana\u00a0Maria', 'invalid_format'],
    ['Ana\x00', 'invalid_format'],
    ['Ana\u202eairaM', 'invalid_format'],
    ['Ana\u200e', 'invalid_format'],
    ['\u2067Ana', 'invalid_format'],
    ['An\u200da', 'invalid_format'],
    ['\u0301Ana', 'invalid_format'],
    ['Ana \u0301', 'invalid_format'],
    ['1'.repeat(51), 'too_long'],
    ['-1-', 'invalid_format'],
  ])('%j', (value, code) => {
    expect(firstName.check(value, {})).toBe(code)
    expect(lastName.check(value, {})).toBe(code)
  })
})

const errorOf = (label: string) => document.getElementById(field(label).getAttribute('aria-describedby')!)?.textContent

const errors: [string, string, string, string][] = [
  ['', '', 'Enter your first name.', 'Enter your last name.'],
  ['---', "'", 'Use at least one letter.', 'Use at least one letter.'],
  [`${long}e`, `${long}e`, 'Use at most 50 characters.', 'Use at most 50 characters.'],
  ['Ana2', 'Lima (2)', 'Use only letters, spaces, hyphens and apostrophes.', 'Use only letters, spaces, hyphens and apostrophes.'],
]

async function replace(label: string, value: string) {
  await userEvent.clear(field(label))
  if (value) {
    await userEvent.type(field(label), value)
  }
}

describe('AC-AUT-01, AC-AUT-16: the names at sign-up', () => {
  it.each(errors)('refuses %j and %j next to each field, sending nothing', async (first, last, firstError, lastError) => {
    const api = fakeApi()
    openApp('/signup')
    await heading('Sign up')
    await replace('First name', first)
    await replace('Last name', last)

    await userEvent.click(button('Create account'))

    expect(errorOf('First name')).toBe(firstError)
    expect(errorOf('Last name')).toBe(lastError)
    expect(document.activeElement).toBe(field('First name'))
    expect(api.sent('POST /auth/signup')).toEqual([])
  })

  it.each([
    ['firstName', 'First name', 'no_letter', 'Use at least one letter.'],
    ['lastName', 'Last name', 'invalid_format', 'Use only letters, spaces, hyphens and apostrophes.'],
  ])('shows what the server says of %s', async (name, label, code, message) => {
    const api = fakeApi()
    api.on('POST /auth/signup', () => invalid(name, code))
    openApp('/signup')
    await heading('Sign up')
    for (const [other, value] of [
      ['First name', 'Ana'],
      ['Last name', 'Lima'],
      ['Email', 'ana@mail.example'],
      ['Password', 'a-password-of-12'],
      ['Confirm password', 'a-password-of-12'],
    ]) {
      await userEvent.type(field(other), value)
    }

    await userEvent.click(button('Create account'))

    await waitFor(() => expect(document.activeElement).toBe(field(label)))
    expect(errorOf(label)).toBe(message)
  })
})

async function openAccount(initial: { firstName?: string; lastName?: string; verified?: boolean } = {}) {
  const api = fakeApi({ session: 'valid', firstName: 'Mariana', lastName: 'Costa', ...initial })
  api.on('PUT /account/name', async (request) => {
    const body = (await request.json()) as { firstName: string; lastName: string }
    api.state.firstName = body.firstName.trim()
    api.state.lastName = body.lastName.trim()
    return Response.json({
      firstName: api.state.firstName,
      lastName: api.state.lastName,
      email: api.state.email,
      emailVerified: api.state.verified,
    })
  })
  const app = openApp('/account')
  await heading('Account')
  return { api, ...app }
}

// The link of the header that opens the account.
const header = (name: string) => within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name })

describe('AC-WEB-01, AC-AUT-17: the change of name', () => {
  it('shows the stored name in the fields', async () => {
    await openAccount({ firstName: 'Unnamed', lastName: 'Account', verified: false })

    expect(field('First name').value).toBe('Unnamed')
    expect(field('Last name').value).toBe('Account')
    expect(field('First name').autocomplete).toBe('given-name')
    expect(field('Last name').autocomplete).toBe('family-name')
  })

  it.each(errors)('refuses %j and %j next to each field, sending nothing', async (first, last, firstError, lastError) => {
    const { api } = await openAccount()
    await replace('First name', first)
    await replace('Last name', last)

    await userEvent.click(button('Save name'))

    expect(errorOf('First name')).toBe(firstError)
    expect(errorOf('Last name')).toBe(lastError)
    expect(api.sent('PUT /account/name')).toEqual([])
    header('Mariana Costa')
  })

  it('is in progress while it waits, and sends once', async () => {
    const { api } = await openAccount()
    const slow = held()
    api.on('PUT /account/name', slow.handler)

    await userEvent.click(button('Save name'))
    await userEvent.click(button('Save name'))
    await userEvent.type(field('First name'), '{Enter}')

    expect(button('Save name').getAttribute('aria-busy')).toBe('true')
    expect(api.sent('PUT /account/name')).toHaveLength(1)
    expect(screen.queryByText('Name saved.')).toBeNull()
    slow.answer(problem(500, 'internal_error'))
    await screen.findByRole('alert')
    expect(button('Save name').getAttribute('aria-busy')).toBeNull()
  })

  it('says it was saved, and shows the name the server answered in the header and the fields', async () => {
    const { api } = await openAccount()
    await replace('First name', '  Ana ')
    await replace('Last name', 'Lima')
    const reads = api.sent('GET /account').length

    await userEvent.click(button('Save name'))

    expect(await screen.findByText('Name saved.')).toBeDefined()
    header('Ana Lima')
    expect(field('First name').value).toBe('Ana')
    expect(api.sent('PUT /account/name')[0].body).toEqual({ firstName: '  Ana ', lastName: 'Lima' })
    // Nothing is read again, and the session goes on.
    expect(api.sent('GET /account')).toHaveLength(reads)
  })

  const saved = () =>
    Response.json({ firstName: 'Mariana', lastName: 'Costa', email: 'ana@mail.example', emailVerified: true })

  it('saves twice, keeping the notice while the second is on its way', async () => {
    const { api } = await openAccount()
    await userEvent.click(button('Save name'))
    await screen.findByText('Name saved.')

    const slow = held()
    api.on('PUT /account/name', slow.handler)
    await userEvent.click(button('Save name'))
    expect(button('Save name').getAttribute('aria-busy')).toBe('true')
    screen.getByText('Name saved.')
    slow.answer(saved())
    await waitFor(() => expect(button('Save name').getAttribute('aria-busy')).toBeNull())
    screen.getByText('Name saved.')
    expect(api.sent('PUT /account/name')).toHaveLength(2)
  })

  it('keeps the notice while the fields are edited', async () => {
    await openAccount()
    await userEvent.click(button('Save name'))
    await screen.findByText('Name saved.')

    await replace('Last name', 'Lima')

    screen.getByText('Name saved.')
  })

  it('puts the failure of a later save in the place of the notice', async () => {
    const { api } = await openAccount()
    await userEvent.click(button('Save name'))
    await screen.findByText('Name saved.')
    api.on('PUT /account/name', () => problem(500, 'internal_error'))

    await userEvent.click(button('Save name'))

    await screen.findByRole('alert')
    expect(screen.queryByText('Name saved.')).toBeNull()
    // It does not come back with the next try.
    const slow = held()
    api.on('PUT /account/name', slow.handler)
    await userEvent.click(button('Save name'))
    expect(screen.queryByText('Name saved.')).toBeNull()
    slow.answer(saved())
    await screen.findByText('Name saved.')
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it.each([
    ['the form', 'Lima2', undefined],
    ['the server', 'Lima', () => invalid('lastName', 'invalid_format')],
  ])('drops the notice when %s refuses a field', async (_, value, handler) => {
    const { api } = await openAccount()
    await userEvent.click(button('Save name'))
    await screen.findByText('Name saved.')
    if (handler) {
      api.on('PUT /account/name', handler)
    }
    await replace('Last name', value)

    await userEvent.click(button('Save name'))

    await waitFor(() => expect(errorOf('Last name')).toBeDefined())
    expect(screen.queryByText('Name saved.')).toBeNull()
  })

  it('keeps what is typed while the save is on its way', async () => {
    const { api } = await openAccount()
    const slow = held()
    api.on('PUT /account/name', slow.handler)
    await replace('First name', ' Ana ')
    await userEvent.click(button('Save name'))
    await replace('Last name', 'Lima')

    slow.answer(
      Response.json({ firstName: 'Ana', lastName: 'Costa', email: 'ana@mail.example', emailVerified: true }),
    )

    await screen.findByText('Name saved.')
    expect(field('First name').value).toBe('Ana')
    expect(field('Last name').value).toBe('Lima')
  })

  // A read of the session, after a change in another tab or device.
  async function changedElsewhere(
    { api, client }: Awaited<ReturnType<typeof openAccount>>,
    firstName: string,
    lastName: string,
  ) {
    Object.assign(api.state, { firstName, lastName })
    await client.invalidateQueries({ queryKey: sessionKey })
    await waitFor(() => header(`${firstName} ${lastName}`))
  }

  it('brings a change made elsewhere to the fields nobody edited, so that saving keeps it', async () => {
    const app = await openAccount()
    // Typed and undone.
    await replace('Last name', 'Lima')
    await replace('Last name', 'Costa')

    await changedElsewhere(app, 'Bia', 'Nunes')

    expect(field('First name').value).toBe('Bia')
    expect(field('Last name').value).toBe('Nunes')
    await userEvent.click(button('Save name'))
    await screen.findByText('Name saved.')
    expect(app.api.sent('PUT /account/name')[0].body).toEqual({ firstName: 'Bia', lastName: 'Nunes' })
  })

  it('leaves a field with something else typed, at each change made elsewhere', async () => {
    const app = await openAccount()
    await replace('First name', 'Typed')

    await changedElsewhere(app, 'Bia', 'Nunes')
    await changedElsewhere(app, 'Carla', 'Prado')

    expect(field('First name').value).toBe('Typed')
    expect(field('Last name').value).toBe('Prado')
  })

  it.each([
    ['lack of network', offline, 'The server could not be reached.'],
    ['403 of origin', () => problem(403, 'origin_not_allowed'), 'it came from another site'],
    ['500', () => problem(500, 'internal_error'), 'Something failed on the server.'],
  ])('says what happened after a %s, and keeps the header and what was typed', async (_, handler, message) => {
    const { api } = await openAccount()
    api.on('PUT /account/name', handler)
    await replace('Last name', 'Lima')

    await userEvent.click(button('Save name'))

    expect((await screen.findByRole('alert')).textContent).toContain(message)
    expect(screen.queryByText('Name saved.')).toBeNull()
    expect(field('Last name').value).toBe('Lima')
    header('Mariana Costa')
  })

  it('shows what the server says of a field', async () => {
    const { api } = await openAccount()
    api.on('PUT /account/name', () => invalid('lastName', 'invalid_format'))

    await userEvent.click(button('Save name'))

    await waitFor(() => expect(document.activeElement).toBe(field('Last name')))
    expect(errorOf('Last name')).toBe('Use only letters, spaces, hyphens and apostrophes.')
  })

  it('does not bring the session back after a logout while it waits', async () => {
    const { api } = await openAccount()
    const slow = held()
    api.on('PUT /account/name', slow.handler)
    api.on('POST /auth/logout', () => empty())
    await userEvent.click(button('Save name'))
    await userEvent.click(button('Log out'))
    await heading('Log in')

    slow.answer(
      Response.json({ firstName: 'Ana', lastName: 'Lima', email: 'ana@mail.example', emailVerified: true }),
    )

    await new Promise((resolve) => setTimeout(resolve))
    expect(screen.queryByRole('link', { name: 'Ana Lima' })).toBeNull()
  })
})

// What each width shows is a matter of CSS: here, what each span says.
describe('AC-WEB-07: the name in the header', () => {
  it.each([
    // Characters of the full name, spaces included.
    [18, 'Mariana', 'Montenegro', 'Mariana Montenegro', 'Mariana Montenegro'],
    [19, 'Fernanda', 'Nascimento', 'Fernanda N.', 'Fernanda Nascimento'],
    [24, 'Ana Carolina', 'Vasconcelos', 'Ana Carolina V.', 'Ana Carolina Vasconcelos'],
    [25, 'Maria Fernanda', 'Cavalcanti', 'Maria Fernanda C.', 'Maria Fernanda C.'],
    [29, 'Maria Fernanda', 'de Albuquerque', 'Maria Fernanda D.', 'Maria Fernanda D.'],
    [30, 'Αλεξάνδρα', 'παπαδοπούλουξ', 'Αλεξάνδρα Π.', 'Αλεξάνδρα παπαδοπούλουξ'],
    [21, 'Maria Eduarda', "'Ávila'", 'Maria Eduarda Á.', "Maria Eduarda 'Ávila'"],
    [20, 'Maria Eduarda', 'émile', 'Maria Eduarda É.', 'Maria Eduarda émile'],
    [56, long, 'Silva', `${long} S.`, `${long} S.`],
    // The initial takes the accent that is a code point of its own.
    [20, 'Maria Eduarda', 'e\u0301mile', 'Maria Eduarda E\u0301.', 'Maria Eduarda e\u0301mile'],
    // Code points, not UTF-16 units.
    [18, 'Mariana', '𠀀'.repeat(10), `Mariana ${'𠀀'.repeat(10)}`, `Mariana ${'𠀀'.repeat(10)}`],
    [19, 'Mariana', '𠀀'.repeat(11), 'Mariana 𠀀.', `Mariana ${'𠀀'.repeat(11)}`],
  ])('of %i characters: %s %s', async (length, first, last, narrow, wide) => {
    const full = `${first} ${last}`
    if (first !== 'Αλεξάνδρα' && first !== 'Maria Eduarda') {
      expect([...full]).toHaveLength(length)
    }
    await openAccount({ firstName: first, lastName: last })

    // Screen readers get the full name, once, and there is no tooltip.
    const link = header(full)
    expect(link.getAttribute('aria-label')).toBe(full)
    expect(link.getAttribute('title')).toBeNull()
    const shown = link.querySelector('[dir="auto"]')!
    if (narrow === wide) {
      expect(shown.textContent).toBe(wide)
      expect(shown.querySelector('span')).toBeNull()
    } else {
      expect(shown.querySelector('.sm\\:hidden')?.textContent).toBe(narrow)
      expect(shown.querySelector('.hidden.sm\\:inline')?.textContent).toBe(wide)
    }
  })

  // The order on the screen is checked in a browser: here, what has its own
  // direction.
  it.each([
    ['محمد', 'Smith Jones Brown', ['S.', 'Smith Jones Brown']],
    ['Mohammed Abdullah', 'عبد الرحمن', ['ع.']],
  ])('isolates what follows %s, and not the first name', async (first, last, isolated) => {
    await openAccount({ firstName: first, lastName: last })

    const link = header(`${first} ${last}`)
    // The first name stays outside, where it gives the direction of the whole.
    expect([...link.querySelectorAll('bdi')].map((bdi) => bdi.textContent)).toEqual(isolated)
    expect([...link.querySelectorAll('bdi')].every((bdi) => bdi.previousSibling?.textContent === ' ')).toBe(true)
    expect(link.querySelector('[dir="auto"]')?.textContent?.startsWith(first)).toBe(true)
  })
})
