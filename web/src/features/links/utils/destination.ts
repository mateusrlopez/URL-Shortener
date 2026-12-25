// What the browser knows about a destination. It never decides: the server does.

// The spaces that the server refuses at the ends, which are those of Go and of
// Unicode. String.trim would also take away what the server accepts.
const endSpaces = /^\p{White_Space}+|\p{White_Space}+$/gu

export const trimDestination = (value: string) => value.replace(endSpaces, '')

export interface AddressParts {
  // What comes before the domain: the scheme, and a user with its password.
  before: string
  // Where a browser goes: without user, password or port.
  domain: string
  after: string
}

// Characters that change the order in which text is shown, and so could put
// another name where the domain is. Shown encoded, as a browser shows them.
export const visible = (text: string) => text.replace(/\p{Bidi_Control}/gu, (c) => encodeURIComponent(c))

// The domain of a destination as it was typed, never converted: an international
// name stays in its letters, and an IPv6 address keeps its brackets. A
// backslash ends the authority, as it does in a browser.
export function addressParts(value: string): AddressParts | undefined {
  const match = /^(https?:\/\/)([^/?#\\]*)(.*)$/is.exec(value)
  if (!match) {
    return undefined
  }
  const [, scheme, authority, rest] = match
  // Everything up to the last "@" is the user: "bank.example@evil.example" goes
  // to evil.example.
  const at = authority.lastIndexOf('@') + 1
  const host = /^(\[[^\]]*\]?|[^:]*)(.*)$/s.exec(authority.slice(at))!
  const [, domain, port] = host
  if (!domain) {
    return undefined
  }
  return {
    before: visible(scheme + authority.slice(0, at)),
    domain: visible(domain),
    after: visible(port + rest),
  }
}
