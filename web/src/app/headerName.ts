// The name of the account in the header, as docs/design.md says.

// Above these many characters, spaces included, the last name is shortened to
// its initial: on the narrow screen, and on any.
const narrowLimit = 18
const wideLimit = 24

export interface HeaderName {
  full: string
  // What each width shows.
  narrow: string
  wide: string
}

export function headerName(firstName: string, lastName: string): HeaderName {
  const full = `${firstName} ${lastName}`
  // The first letter, with the combining accents that go with it.
  const initial = /\p{L}\p{M}*/u.exec(lastName)?.[0].toUpperCase()
  // A stored name has a letter. Without one there is nothing to shorten it to.
  const short = initial ? `${firstName} ${initial}.` : full
  const length = [...full].length
  return { full, narrow: length > narrowLimit ? short : full, wide: length > wideLimit ? short : full }
}
