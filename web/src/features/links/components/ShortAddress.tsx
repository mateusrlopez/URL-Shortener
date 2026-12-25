import { shownAddress } from '../utils/address'

// Each part moves to the next line whole, and breaks inside only when it does
// not fit in one. The underline of a link has to be asked for inside them.
const part = 'inline-block max-w-full wrap-anywhere [text-decoration:inherit]'

// Breaks first before the alias or the key, and is never cut. Nothing is added
// to what is selected and copied by hand. A browser reads a space between the
// two parts: a link or a heading gives the whole address as its name.
export function ShortAddress({ url }: { url: string }) {
  const address = shownAddress(url)
  const name = address.lastIndexOf('/') + 1
  return (
    <>
      <span className={part}>{address.slice(0, name)}</span>
      <span className={part}>{address.slice(name)}</span>
    </>
  )
}
