// The name of the account in the header, as docs/design.md says.

// Above these many characters, spaces included, the last name is shortened to
// its initial: on the narrow screen, and on any.
const narrowLimit = 18
const wideLimit = 24

export interface HeaderName {
  full: string
  first: string
  // What each width shows after the first name: the last name or its initial.
  narrow: string
  wide: string
}

export function headerName(firstName: string, lastName: string): HeaderName {
  const full = `${firstName} ${lastName}`
  // The first letter, with the combining accents that go with it.
  const initial = /\p{L}\p{M}*/u.exec(lastName)?.[0].toUpperCase()
  // A stored name has a letter. Without one there is nothing to shorten it to.
  const short = initial ? `${initial}.` : lastName
  const length = [...full].length
  return {
    full,
    first: firstName,
    narrow: length > narrowLimit ? short : lastName,
    wide: length > wideLimit ? short : lastName,
  }
}
